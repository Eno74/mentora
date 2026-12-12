package store

import (
	"context"
	"database/sql"
	"errors"

	"harness/internal/tenant"
)

// Marks are the checks on a course's home: the materials the student has
// studied and the exams and assignments that are over.
type Marks struct {
	Materials []int64 `json:"materials"`
	Events    []int64 `json:"events"`
}

// Marks returns the checks of the user's course.
func (u *UserStore) Marks(ctx context.Context, courseID int64) (Marks, error) {
	out := Marks{Materials: []int64{}, Events: []int64{}}
	rows, err := u.db.Query(ctx, `SELECT COALESCE(material_id, 0), COALESCE(event_id, 0) FROM study_marks
		WHERE user_id = ?1 AND course_id = ?2 ORDER BY id`, courseID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var material, event int64
		if err := rows.Scan(&material, &event); err != nil {
			return out, err
		}
		if material != 0 {
			out.Materials = append(out.Materials, material)
		} else {
			out.Events = append(out.Events, event)
		}
	}
	return out, rows.Err()
}

// MarkMaterial checks the user's material as studied, or takes the check off.
// ErrNotFound when the material is not the user's.
func (u *UserStore) MarkMaterial(ctx context.Context, id int64, done bool) error {
	return u.mark(ctx, `SELECT course_id FROM materials WHERE user_id = ?1 AND id = ?2`, "material_id", id, done)
}

// MarkEvent checks the user's exam or assignment as over, or takes the check
// off. ErrNotFound when the event is not the user's.
func (u *UserStore) MarkEvent(ctx context.Context, id int64, done bool) error {
	return u.mark(ctx, `SELECT course_id FROM course_events WHERE user_id = ?1 AND id = ?2`, "event_id", id, done)
}

// mark finds the course of the item with find and checks or unchecks it in
// column. Checking twice keeps the first check.
func (u *UserStore) mark(ctx context.Context, find, column string, id int64, done bool) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		var courseID int64
		err := tx.QueryRow(ctx, find, id).Scan(&courseID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !done {
			_, err = tx.Exec(ctx, `DELETE FROM study_marks WHERE user_id = ?1 AND `+column+` = ?2`, id)
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO study_marks (user_id, course_id, `+column+`, created_at) VALUES (?1, ?2, ?3, ?4)
			ON CONFLICT DO NOTHING`, courseID, id, now())
		return err
	})
}
