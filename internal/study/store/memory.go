package store

import (
	"context"
	"database/sql"
	"errors"

	"harness/internal/tenant"
)

// How many memories and suggestions one account may keep.
const (
	MaxMemories    = 300
	MaxSuggestions = 50
)

// Memory is one thing the student wants the models to keep in mind, for every
// course (CourseID 0) or for one.
type Memory struct {
	ID        int64
	CourseID  int64 // 0: every course
	Kind      string
	Text      string
	Source    string
	Enabled   bool
	CreatedAt int64
	UpdatedAt int64
}

// MemorySuggestion is a memory proposed to the student. No model is given it
// before the student accepts it.
type MemorySuggestion struct {
	ID        int64
	CourseID  int64 // 0: every course
	Kind      string
	Text      string
	Source    string
	Origin    string
	CreatedAt int64
}

// courseRef is a course ID as stored: NULL for every course.
func courseRef(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

const memoryColumns = `id, COALESCE(course_id, 0), kind, text, source, enabled, created_at, updated_at`

func scanMemory(row interface{ Scan(...any) error }) (Memory, error) {
	var m Memory
	err := row.Scan(&m.ID, &m.CourseID, &m.Kind, &m.Text, &m.Source, &m.Enabled, &m.CreatedAt, &m.UpdatedAt)
	return m, err
}

func (u *UserStore) memories(ctx context.Context, query string, args ...any) ([]Memory, error) {
	rows, err := u.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Memory
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// checkCourse returns ErrNotFound unless courseID is 0 or one of the user's
// courses.
func checkCourse(ctx context.Context, db tenant.DB, courseID int64) error {
	if courseID == 0 {
		return nil
	}
	var ok bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM courses WHERE user_id = ?1 AND id = ?2)`, courseID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// Memories lists the memories for every course (courseID 0) or those of one
// of the user's courses, oldest first.
func (u *UserStore) Memories(ctx context.Context, courseID int64) ([]Memory, error) {
	if err := checkCourse(ctx, u.db, courseID); err != nil {
		return nil, err
	}
	return u.memories(ctx, `SELECT `+memoryColumns+` FROM memories WHERE user_id = ?1 AND course_id IS ?2 ORDER BY id`, courseRef(courseID))
}

// ActiveMemories lists the memories that are on and hold for a course: the
// course's own first, then those for every course; oldest first in each.
// courseID 0 gives only those for every course.
func (u *UserStore) ActiveMemories(ctx context.Context, courseID int64) ([]Memory, error) {
	return u.memories(ctx, `SELECT `+memoryColumns+` FROM memories
		WHERE user_id = ?1 AND enabled = 1 AND (course_id IS NULL OR course_id = ?2)
		ORDER BY course_id IS NULL, id`, courseID)
}

// AddMemory keeps a new memory. ErrNotFound when its course is not the
// user's, ErrLimit when the user has MaxMemories.
func (u *UserStore) AddMemory(ctx context.Context, m Memory) (Memory, error) {
	var out Memory
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var err error
		out, err = insertMemory(ctx, tx, m)
		return err
	})
	return out, err
}

func insertMemory(ctx context.Context, tx tenant.DB, m Memory) (Memory, error) {
	if err := checkCourse(ctx, tx, m.CourseID); err != nil {
		return Memory{}, err
	}
	at := now()
	out, err := scanMemory(tx.QueryRow(ctx, `INSERT INTO memories (user_id, course_id, kind, text, source, enabled, created_at, updated_at)
		SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?7 WHERE (SELECT COUNT(*) FROM memories WHERE user_id = ?1) < ?8
		RETURNING `+memoryColumns, courseRef(m.CourseID), m.Kind, m.Text, m.Source, m.Enabled, at, MaxMemories))
	if errors.Is(err, sql.ErrNoRows) {
		return Memory{}, ErrLimit
	}
	return out, err
}

// UpdateMemory changes the course, kind, text and whether a memory of the
// user is on. Its source and creation stay.
func (u *UserStore) UpdateMemory(ctx context.Context, id int64, m Memory) (Memory, error) {
	var out Memory
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := checkCourse(ctx, tx, m.CourseID); err != nil {
			return err
		}
		var err error
		out, err = scanMemory(tx.QueryRow(ctx, `UPDATE memories SET course_id = ?3, kind = ?4, text = ?5, enabled = ?6, updated_at = ?7
			WHERE user_id = ?1 AND id = ?2 RETURNING `+memoryColumns, id, courseRef(m.CourseID), m.Kind, m.Text, m.Enabled, now()))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return out, err
}

// DeleteMemory removes a memory of the user.
func (u *UserStore) DeleteMemory(ctx context.Context, id int64) error {
	res, err := u.db.Exec(ctx, `DELETE FROM memories WHERE user_id = ?1 AND id = ?2`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const suggestionColumns = `id, COALESCE(course_id, 0), kind, text, source, origin, created_at`

func scanSuggestion(row interface{ Scan(...any) error }) (MemorySuggestion, error) {
	var s MemorySuggestion
	err := row.Scan(&s.ID, &s.CourseID, &s.Kind, &s.Text, &s.Source, &s.Origin, &s.CreatedAt)
	return s, err
}

// Suggestions lists the suggestions for every course (courseID 0) or for one
// of the user's courses, oldest first.
func (u *UserStore) Suggestions(ctx context.Context, courseID int64) ([]MemorySuggestion, error) {
	if err := checkCourse(ctx, u.db, courseID); err != nil {
		return nil, err
	}
	rows, err := u.db.Query(ctx, `SELECT `+suggestionColumns+` FROM memory_suggestions WHERE user_id = ?1 AND course_id IS ?2 ORDER BY id`, courseRef(courseID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemorySuggestion
	for rows.Next() {
		s, err := scanSuggestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// AddSuggestion keeps a suggestion, unless a memory or a suggestion of the
// same course already says the same, or the user has MaxSuggestions waiting;
// added is false then. ErrNotFound when its course is not the user's.
func (u *UserStore) AddSuggestion(ctx context.Context, s MemorySuggestion) (out MemorySuggestion, added bool, err error) {
	err = u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := checkCourse(ctx, tx, s.CourseID); err != nil {
			return err
		}
		out, err = scanSuggestion(tx.QueryRow(ctx, `INSERT INTO memory_suggestions (user_id, course_id, kind, text, source, origin, created_at)
			SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7
			WHERE (SELECT COUNT(*) FROM memory_suggestions WHERE user_id = ?1) < ?8
			AND NOT EXISTS (SELECT 1 FROM memories WHERE user_id = ?1 AND course_id IS ?2 AND text = ?4)
			AND NOT EXISTS (SELECT 1 FROM memory_suggestions WHERE user_id = ?1 AND course_id IS ?2 AND text = ?4)
			RETURNING `+suggestionColumns, courseRef(s.CourseID), s.Kind, s.Text, s.Source, s.Origin, now(), MaxSuggestions))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		added = err == nil
		return err
	})
	return out, added, err
}

// AcceptSuggestion makes a suggestion of the user a memory, with the course,
// kind and text in m (the student may have changed them) and the
// suggestion's source, and deletes the suggestion.
func (u *UserStore) AcceptSuggestion(ctx context.Context, id int64, m Memory) (Memory, error) {
	var out Memory
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		s, err := scanSuggestion(tx.QueryRow(ctx, `SELECT `+suggestionColumns+` FROM memory_suggestions WHERE user_id = ?1 AND id = ?2`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		m.Source, m.Enabled = s.Source, true
		if out, err = insertMemory(ctx, tx, m); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM memory_suggestions WHERE user_id = ?1 AND id = ?2`, id)
		return err
	})
	return out, err
}

// DeleteSuggestion removes a suggestion of the user.
func (u *UserStore) DeleteSuggestion(ctx context.Context, id int64) error {
	res, err := u.db.Exec(ctx, `DELETE FROM memory_suggestions WHERE user_id = ?1 AND id = ?2`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
