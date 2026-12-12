package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"harness/internal/tenant"
)

// A material's ⋯ menu (rename, move, week, category) and "자동 정리" of the
// materials already uploaded (migrations/014_material_meta.sql).

// ErrShared is returned when a material cannot move to another course because
// a transcript is paired with it and other PDFs of its course together.
var ErrShared = errors.New("store: transcript shared with other materials")

// Categories are what a material may be said to be.
var Categories = []string{"lecture", "transcript", "syllabus", "other"}

// MaterialPlace is where a material is: its course, the week of the course's
// table it is in (0: none), and who chose each ("user" or "").
type MaterialPlace struct {
	ID       int64  `json:"id"`
	Course   int64  `json:"course"`
	Week     int    `json:"week"`
	CourseBy string `json:"course_by"`
	WeekBy   string `json:"week_by"`
}

// weekOf is the first week of the course's table the material is in, or 0.
func weekOf(ctx context.Context, tx tenant.DB, courseID, id int64) (int, error) {
	all, err := weeks(ctx, tx, courseID)
	if err != nil {
		return 0, err
	}
	for _, w := range all {
		if slices.Contains(w.MaterialIDs, id) {
			return w.Week, nil
		}
	}
	return 0, nil
}

func placeOf(ctx context.Context, tx tenant.DB, id int64) (MaterialPlace, error) {
	p := MaterialPlace{ID: id}
	err := tx.QueryRow(ctx, `SELECT course_id, course_by, week_by FROM materials WHERE user_id = ?1 AND id = ?2`, id).Scan(&p.Course, &p.CourseBy, &p.WeekBy)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.Week, err = weekOf(ctx, tx, p.Course, id)
	return p, err
}

// unlinkWeeks takes the material out of every week of the course.
func unlinkWeeks(ctx context.Context, tx tenant.DB, courseID, id int64) error {
	all, err := weeks(ctx, tx, courseID)
	if err != nil {
		return err
	}
	for _, w := range all {
		if i := slices.Index(w.MaterialIDs, id); i >= 0 {
			w.MaterialIDs = slices.Delete(w.MaterialIDs, i, i+1)
			if err := putWeek(ctx, tx, courseID, w); err != nil {
				return err
			}
		}
	}
	return nil
}

// place puts a material where to says, with what depends on its course
// (conversations, study marks, reading places) moving along.
func place(ctx context.Context, tx tenant.DB, to MaterialPlace) error {
	from, err := placeOf(ctx, tx, to.ID)
	if err != nil {
		return err
	}
	if to.Course != from.Course {
		if err := courseExists(ctx, tx, to.Course); err != nil {
			return err
		}
		var count, shared int
		if err := tx.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM materials WHERE user_id = ?1 AND course_id = ?2),
			(SELECT COUNT(*) FROM transcript_materials a JOIN transcript_materials b ON b.user_id = a.user_id AND b.transcript_id = a.transcript_id
				AND b.material_id != a.material_id WHERE a.user_id = ?1 AND a.material_id = ?3)`, to.Course, to.ID).Scan(&count, &shared); err != nil {
			return err
		}
		if count >= MaxMaterialsPerCourse {
			return ErrLimit
		}
		if shared > 0 {
			return ErrShared
		}
		for _, table := range []string{"materials", "chat_sessions", "study_marks", "reading_places"} {
			column := "material_id"
			if table == "materials" {
				column = "id"
			}
			if _, err := tx.Exec(ctx, `UPDATE `+table+` SET course_id = ?2 WHERE user_id = ?1 AND `+column+` = ?3`, to.Course, to.ID); err != nil {
				return err
			}
		}
		if err := unlinkWeeks(ctx, tx, from.Course, to.ID); err != nil {
			return err
		}
	}
	if to.Week != from.Week || to.Course != from.Course {
		if err := unlinkWeeks(ctx, tx, to.Course, to.ID); err != nil {
			return err
		}
		if to.Week > 0 {
			if err := addToWeek(ctx, tx, to.Course, to.Week, to.ID); err != nil {
				return err
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE materials SET course_by = ?2, week_by = ?3 WHERE user_id = ?1 AND id = ?4`, to.CourseBy, to.WeekBy, to.ID)
	return err
}

// MaterialChange is what the ⋯ menu changes; nil leaves a value as it is.
// A course or week chosen here is marked as the student's own choice. A
// material moved to another course without a week has none there.
type MaterialChange struct {
	Name     *string
	Category *string
	Course   *int64
	Week     *int
}

// UpdateMaterial changes the user's material. ErrNotFound when the material or
// the course is not the user's, ErrLimit when the course is full, ErrShared
// when a transcript holds it to its course.
func (u *UserStore) UpdateMaterial(ctx context.Context, id int64, c MaterialChange) (Material, error) {
	var out Material
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		at, err := placeOf(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.Name != nil {
			if _, err := tx.Exec(ctx, `UPDATE materials SET name = ?2 WHERE user_id = ?1 AND id = ?3`, *c.Name, id); err != nil {
				return err
			}
		}
		if c.Category != nil {
			if _, err := tx.Exec(ctx, `UPDATE materials SET category = ?2 WHERE user_id = ?1 AND id = ?3`, *c.Category, id); err != nil {
				return err
			}
		}
		if c.Course != nil || c.Week != nil {
			to := at
			if c.Course != nil {
				to.Course, to.CourseBy = *c.Course, "user"
				if to.Course != at.Course {
					to.Week, to.WeekBy = 0, ""
				}
			}
			if c.Week != nil {
				to.Week, to.WeekBy = *c.Week, "user"
			}
			if err := place(ctx, tx, to); err != nil {
				return err
			}
		}
		out, err = scanMaterial(tx.QueryRow(ctx, `SELECT `+materialColumns+` FROM materials WHERE user_id = ?1 AND id = ?2`, id))
		return err
	})
	return out, err
}

// Dependents counts what deleting a material deletes with it.
type Dependents struct {
	Notes       int `json:"notes"`
	Transcripts int `json:"transcripts"`
	Chats       int `json:"chats"`
}

// MaterialDependents counts the lecture notes, transcripts and conversations
// of the user's material.
func (u *UserStore) MaterialDependents(ctx context.Context, id int64) (Dependents, error) {
	var d Dependents
	var found int
	err := u.db.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM materials WHERE user_id = ?1 AND id = ?2),
		(SELECT COUNT(*) FROM lecture_notes WHERE user_id = ?1 AND material_id = ?2),
		(SELECT COUNT(*) FROM transcript_materials WHERE user_id = ?1 AND material_id = ?2),
		(SELECT COUNT(*) FROM chat_sessions WHERE user_id = ?1 AND material_id = ?2)`, id).Scan(&found, &d.Notes, &d.Transcripts, &d.Chats)
	if err == nil && found == 0 {
		err = ErrNotFound
	}
	return d, err
}

// MaterialPlaces returns where each of the user's materials is.
func (u *UserStore) MaterialPlaces(ctx context.Context) ([]MaterialPlace, error) {
	var out []MaterialPlace
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		rows, err := tx.Query(ctx, `SELECT id FROM materials WHERE user_id = ?1 ORDER BY id`)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			p, err := placeOf(ctx, tx, id)
			if err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

// ApplyOrganize moves materials where an automatic sorting says, each keeping
// who placed it, and keeps where they were so UndoOrganize can put them back.
// All moves succeed or none.
func (u *UserStore) ApplyOrganize(ctx context.Context, moves []MaterialPlace) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		before := make([]MaterialPlace, 0, len(moves))
		for _, m := range moves {
			at, err := placeOf(ctx, tx, m.ID)
			if err != nil {
				return err
			}
			before = append(before, at)
			m.CourseBy, m.WeekBy = at.CourseBy, at.WeekBy
			if err := place(ctx, tx, m); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(before)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO organize_undo (user_id, before, created_at) VALUES (?1, ?2, ?3)
			ON CONFLICT (user_id) DO UPDATE SET before = excluded.before, created_at = excluded.created_at`, string(raw), now())
		return err
	})
}

// OrganizeUndoAt is when the automatic sorting that can be undone ran, or 0.
func (u *UserStore) OrganizeUndoAt(ctx context.Context) (int64, error) {
	var at int64
	err := u.db.QueryRow(ctx, `SELECT created_at FROM organize_undo WHERE user_id = ?1`).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return at, err
}

// UndoOrganize puts the materials of the last automatic sorting back where
// they were, once. A material deleted since is skipped. ErrNotFound when
// there is nothing to undo.
func (u *UserStore) UndoOrganize(ctx context.Context) (int, error) {
	restored := 0
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var raw string
		err := tx.QueryRow(ctx, `SELECT before FROM organize_undo WHERE user_id = ?1`).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var before []MaterialPlace
		if err := json.Unmarshal([]byte(raw), &before); err != nil {
			return err
		}
		for _, p := range before {
			switch err := place(ctx, tx, p); {
			case errors.Is(err, ErrNotFound):
				continue
			case err != nil:
				return err
			}
			restored++
		}
		_, err = tx.Exec(ctx, `DELETE FROM organize_undo WHERE user_id = ?1`)
		return err
	})
	return restored, err
}
