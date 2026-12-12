package store

import (
	"context"
	"database/sql"
	"errors"

	"harness/internal/tenant"
)

// The pages each week of a course went through of a lecture PDF that runs
// over several weeks (migrations/018_week_pages.sql).

// ErrPages is returned when pages set for a week are not pages of the material.
var ErrPages = errors.New("store: pages outside the material")

// WeekPages is the stretch of a material one week of its course went
// through. By is "user" when the student set it by hand. Basis is what it
// was worked out from: user, transcript, lms, model, topic or even.
type WeekPages struct {
	MaterialID int64  `json:"material_id"`
	Week       int    `json:"week"`
	From       int    `json:"from"`
	To         int    `json:"to"`
	By         string `json:"by"`
	Basis      string `json:"basis"`
	Reason     string `json:"reason"`
}

// WeekHint is what a model said of where a week starts in a material.
type WeekHint struct {
	Week   int    `json:"week"`
	Page   int    `json:"page"`
	Reason string `json:"reason"`
}

// MaterialSplit is the student's word on how a material runs over weeks
// (SplitWeeks: 0 automatic, -1 whole in its week, N over its weeks up to N)
// and a model's hints of where its weeks start.
type MaterialSplit struct {
	SplitWeeks int
	Hints      []WeekHint
}

// CourseWeekPages returns the week pages of every material of the course,
// by week and material.
func (u *UserStore) CourseWeekPages(ctx context.Context, courseID int64) ([]WeekPages, error) {
	rows, err := u.db.Query(ctx, `SELECT material_id, week, page_from, page_to, set_by, basis, reason FROM week_pages
		WHERE user_id = ?1 AND course_id = ?2 ORDER BY week, material_id`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WeekPages{}
	for rows.Next() {
		var p WeekPages
		if err := rows.Scan(&p.MaterialID, &p.Week, &p.From, &p.To, &p.By, &p.Basis, &p.Reason); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CourseSplits returns the split of every material of the course that has
// a word of the student's or hints of a model.
func (u *UserStore) CourseSplits(ctx context.Context, courseID int64) (map[int64]MaterialSplit, error) {
	rows, err := u.db.Query(ctx, `SELECT id, split_weeks, week_hints FROM materials WHERE user_id = ?1 AND course_id = ?2
		AND (split_weeks != 0 OR week_hints != '[]')`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]MaterialSplit{}
	for rows.Next() {
		var id int64
		var s MaterialSplit
		var hints string
		if err := rows.Scan(&id, &s.SplitWeeks, &hints); err != nil {
			return nil, err
		}
		s.Hints = jsonList[WeekHint](hints)
		out[id] = s
	}
	return out, rows.Err()
}

// ReplaceWeekPages puts rows in place of the automatic week pages of the
// course. A row the student set by hand stays, and an automatic row for the
// same material and week is not added; a hand-set row of a week the table
// no longer has goes. A row of a material not in the course is refused with
// ErrNotFound.
func (u *UserStore) ReplaceWeekPages(ctx context.Context, courseID int64, rows []WeekPages) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := courseExists(ctx, tx, courseID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM week_pages WHERE user_id = ?1 AND course_id = ?2 AND (set_by = ''
			OR week NOT IN (SELECT week FROM course_weeks WHERE user_id = ?1 AND course_id = ?2))`, courseID); err != nil {
			return err
		}
		for _, p := range rows {
			res, err := tx.Exec(ctx, `INSERT INTO week_pages (user_id, course_id, material_id, week, page_from, page_to, set_by, basis, reason)
				SELECT ?1, ?2, id, ?4, ?5, ?6, '', ?7, ?8 FROM materials WHERE user_id = ?1 AND id = ?3 AND course_id = ?2
				ON CONFLICT (user_id, material_id, week) DO NOTHING`,
				courseID, p.MaterialID, p.Week, p.From, p.To, p.Basis, p.Reason)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				var one int
				err := tx.QueryRow(ctx, `SELECT 1 FROM materials WHERE user_id = ?1 AND id = ?2 AND course_id = ?3`, p.MaterialID, courseID).Scan(&one)
				if errors.Is(err, sql.ErrNoRows) {
					return ErrNotFound
				}
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// materialCourse returns the course of the user's material and its pages.
func materialCourse(ctx context.Context, tx tenant.DB, materialID int64) (courseID int64, pages int, err error) {
	err = tx.QueryRow(ctx, `SELECT course_id, pages FROM materials WHERE user_id = ?1 AND id = ?2`, materialID).Scan(&courseID, &pages)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	return courseID, pages, err
}

// SetWeekPages records the pages of a week of the material as the student
// set them. ErrNotFound when the material is not the user's or its course's
// table has no such week, ErrPages when the pages are not the material's.
func (u *UserStore) SetWeekPages(ctx context.Context, materialID int64, week, from, to int) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		courseID, pages, err := materialCourse(ctx, tx, materialID)
		if err != nil {
			return err
		}
		if from < 1 || to < from || to > pages {
			return ErrPages
		}
		var one int
		err = tx.QueryRow(ctx, `SELECT 1 FROM course_weeks WHERE user_id = ?1 AND course_id = ?2 AND week = ?3`, courseID, week).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO week_pages (user_id, course_id, material_id, week, page_from, page_to, set_by, basis, reason)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, 'user', 'user', '')
			ON CONFLICT (user_id, material_id, week) DO UPDATE SET page_from = excluded.page_from, page_to = excluded.page_to,
			set_by = 'user', basis = 'user', reason = ''`, courseID, materialID, week, from, to)
		if err != nil {
			return err
		}
		// A material the student set pages of runs over weeks, even one they
		// had kept whole.
		_, err = tx.Exec(ctx, `UPDATE materials SET split_weeks = 0 WHERE user_id = ?1 AND id = ?2 AND split_weeks = -1`, materialID)
		return err
	})
}

// ClearWeekPages hands the pages of a week of the material back to the
// automatic working out. It returns the material's course.
func (u *UserStore) ClearWeekPages(ctx context.Context, materialID int64, week int) (int64, error) {
	var courseID int64
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var err error
		if courseID, _, err = materialCourse(ctx, tx, materialID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE week_pages SET set_by = '' WHERE user_id = ?1 AND material_id = ?2 AND week = ?3`, materialID, week)
		return err
	})
	return courseID, err
}

// SetMaterialSplit records the student's word on how the material runs over
// weeks: 0 automatic, -1 whole in its week (its week pages go, those set by
// hand too), N over its weeks up to week N at least. It returns the
// material's course.
func (u *UserStore) SetMaterialSplit(ctx context.Context, materialID int64, splitWeeks int) (int64, error) {
	var courseID int64
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var err error
		if courseID, _, err = materialCourse(ctx, tx, materialID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE materials SET split_weeks = ?3 WHERE user_id = ?1 AND id = ?2`, materialID, splitWeeks); err != nil {
			return err
		}
		if splitWeeks == -1 {
			_, err = tx.Exec(ctx, `DELETE FROM week_pages WHERE user_id = ?1 AND material_id = ?2`, materialID)
		}
		return err
	})
	return courseID, err
}

// SetWeekHints keeps what a model said of where the weeks of the material
// start.
func (u *UserStore) SetWeekHints(ctx context.Context, materialID int64, hints []WeekHint) error {
	if hints == nil {
		hints = []WeekHint{}
	}
	res, err := u.db.Exec(ctx, `UPDATE materials SET week_hints = ?3 WHERE user_id = ?1 AND id = ?2`, materialID, jsonText(hints))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// LMSWeekItem is a file, an online lecture or a caption track a week of the
// course's LMS lists. MaterialID is the material a file became, 0 for none.
type LMSWeekItem struct {
	Week       int
	Kind       string
	Title      string
	MaterialID int64
}

// LMSWeekItems are the items of the weeks of the LMS courses that fill the
// course, by week.
func (u *UserStore) LMSWeekItems(ctx context.Context, courseID int64) ([]LMSWeekItem, error) {
	rows, err := u.db.Query(ctx, `SELECT i.week, i.kind, i.title, i.material_id FROM lms_items i
		JOIN lms_courses c ON c.user_id = ?1 AND c.lms_id = i.lms_course
		WHERE i.user_id = ?1 AND c.course_id = ?2 AND i.week > 0 AND i.kind IN ('file', 'video', 'caption') ORDER BY i.week, i.id`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LMSWeekItem{}
	for rows.Next() {
		var it LMSWeekItem
		if err := rows.Scan(&it.Week, &it.Kind, &it.Title, &it.MaterialID); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// WaitToPlace has the user's transcripts wait for their turn to be placed by
// the provider's model, oldest first. It returns how many now wait.
func (u *UserStore) WaitToPlace(ctx context.Context, ids []int64, provider string) (int, error) {
	n := 0
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		for _, id := range ids {
			res, err := tx.Exec(ctx, `UPDATE transcripts SET place_wait = ?3 WHERE user_id = ?1 AND id = ?2 AND finished_at = 0`, id, provider)
			if err != nil {
				return err
			}
			c, _ := res.RowsAffected()
			n += int(c)
		}
		return nil
	})
	return n, err
}

// StopWaiting takes the course's transcripts out of the wait to be placed.
func (u *UserStore) StopWaiting(ctx context.Context, courseID int64) error {
	_, err := u.db.Exec(ctx, `UPDATE transcripts SET place_wait = '' WHERE user_id = ?1 AND place_wait != ''
		AND material_id IN (SELECT id FROM materials WHERE user_id = ?1 AND course_id = ?2)`, courseID)
	return err
}

// NextWaiting returns the user's transcript that has waited longest to be
// placed, with its provider; it waits until StartTranscriptJob gives it a
// job or ClearWaiting takes it out. ErrNotFound when none waits.
func (u *UserStore) NextWaiting(ctx context.Context) (Transcript, string, error) {
	t, err := scanTranscript(u.db.QueryRow(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND t.place_wait != '' ORDER BY t.id LIMIT 1`))
	return t, t.PlaceWait, err
}

// ClearWaiting takes the user's transcript out of the wait to be placed.
func (u *UserStore) ClearWaiting(ctx context.Context, id int64) error {
	_, err := u.db.Exec(ctx, `UPDATE transcripts SET place_wait = '' WHERE user_id = ?1 AND id = ?2`, id)
	return err
}

// PlacingJobs are the jobs the user's unfinished transcripts were last given.
func (u *UserStore) PlacingJobs(ctx context.Context) ([]int64, error) {
	return u.int64s(ctx, `SELECT job_id FROM transcripts WHERE user_id = ?1 AND job_id != 0 AND finished_at = 0`)
}
