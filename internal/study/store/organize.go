package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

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
// table it is in (0: none), the course's event it belongs to (0: none), and
// who chose each ("user" or "").
type MaterialPlace struct {
	ID       int64  `json:"id"`
	Course   int64  `json:"course"`
	Week     int    `json:"week"`
	Event    int64  `json:"event"`
	CourseBy string `json:"course_by"`
	WeekBy   string `json:"week_by"`
	EventBy  string `json:"event_by"`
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
	err := tx.QueryRow(ctx, `SELECT course_id, course_by, week_by, event_id, event_by FROM materials WHERE user_id = ?1 AND id = ?2`, id).
		Scan(&p.Course, &p.CourseBy, &p.WeekBy, &p.Event, &p.EventBy)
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
		// Its weeks were those of the other course.
		if _, err := tx.Exec(ctx, `DELETE FROM week_pages WHERE user_id = ?1 AND material_id = ?2`, to.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE materials SET split_weeks = 0, week_hints = '[]' WHERE user_id = ?1 AND id = ?2`, to.ID); err != nil {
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
	// The events of another course are not this one's; one deleted since is
	// no event.
	if to.Course != from.Course && to.Event == from.Event {
		to.Event = 0
	}
	if to.Event > 0 {
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM course_events WHERE user_id = ?1 AND id = ?2 AND course_id = ?3`, to.Event, to.Course).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			to.Event = 0
		} else if err != nil {
			return err
		}
	}
	if to.Event == 0 && to.EventBy != "user" {
		to.EventBy = ""
	}
	if _, err := tx.Exec(ctx, `UPDATE materials SET event_id = ?2, event_by = ?3 WHERE user_id = ?1 AND id = ?4`, to.Event, to.EventBy, to.ID); err != nil {
		return err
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
	// Event is the course's event the material belongs to, 0 none: the
	// student's choice either way.
	Event *int64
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
		if c.Course != nil || c.Week != nil || c.Event != nil {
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
			if c.Event != nil {
				if *c.Event > 0 {
					var one int
					err := tx.QueryRow(ctx, `SELECT 1 FROM course_events WHERE user_id = ?1 AND id = ?2 AND course_id = ?3`, *c.Event, to.Course).Scan(&one)
					if errors.Is(err, sql.ErrNoRows) {
						return ErrNotFound
					}
					if err != nil {
						return err
					}
				}
				to.Event, to.EventBy = *c.Event, "user"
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

// Placement is where a paragraph of a transcript is placed, without its text.
type Placement struct {
	Seq     int    `json:"seq"`
	Page    int    `json:"page"`
	Kind    string `json:"kind"`
	Decided string `json:"decided"`
	From    int    `json:"from"`
	To      int    `json:"to"`
	Failed  bool   `json:"failed"` // pending, and a model could not place it
}

// TranscriptLink is what a transcript covers: its PDFs in order, who chose
// them, its job and where each of its paragraphs is placed on those PDFs.
type TranscriptLink struct {
	ID          int64       `json:"id"`
	Materials   []int64     `json:"materials"`
	MaterialsBy string      `json:"materials_by"`
	JobID       int64       `json:"job_id"`
	FinishedAt  int64       `json:"finished_at"`
	Placements  []Placement `json:"placements"`
}

// organizeBefore is what an automatic sorting changed, as it was.
type organizeBefore struct {
	Materials   []MaterialPlace  `json:"materials"`
	Transcripts []TranscriptLink `json:"transcripts"`
}

// linkOf reads what the transcript covers now.
func linkOf(ctx context.Context, tx tenant.DB, id int64) (TranscriptLink, error) {
	l := TranscriptLink{ID: id, Materials: []int64{}, Placements: []Placement{}}
	err := tx.QueryRow(ctx, `SELECT materials_by, job_id, finished_at FROM transcripts WHERE user_id = ?1 AND id = ?2`, id).Scan(&l.MaterialsBy, &l.JobID, &l.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return l, ErrNotFound
	}
	if err != nil {
		return l, err
	}
	rows, err := tx.Query(ctx, `SELECT material_id FROM transcript_materials WHERE user_id = ?1 AND transcript_id = ?2 ORDER BY position`, id)
	if err != nil {
		return l, err
	}
	for rows.Next() {
		var m int64
		if err := rows.Scan(&m); err != nil {
			rows.Close()
			return l, err
		}
		l.Materials = append(l.Materials, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return l, err
	}
	rows, err = tx.Query(ctx, `SELECT seq, page, kind, decided, page_from, page_to, failed FROM transcript_paragraphs WHERE user_id = ?1 AND transcript_id = ?2 ORDER BY seq`, id)
	if err != nil {
		return l, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Placement
		if err := rows.Scan(&p.Seq, &p.Page, &p.Kind, &p.Decided, &p.From, &p.To, &p.Failed); err != nil {
			return l, err
		}
		l.Placements = append(l.Placements, p)
	}
	return l, rows.Err()
}

// relink makes a transcript cover l's PDFs with its paragraphs placed as l
// says. ErrNotFound when the transcript or a PDF is gone or another course's,
// ErrConflict when busy says the transcript's job still runs, ErrLimit when
// a PDF has MaxTranscriptsPerMaterial others already.
func relink(ctx context.Context, tx tenant.DB, l TranscriptLink, busy func(tx tenant.DB, jobID int64) (bool, error)) error {
	var course, jobID int64
	var finished int64
	err := tx.QueryRow(ctx, `SELECT m.course_id, t.job_id, t.finished_at FROM transcripts t JOIN materials m ON m.user_id = t.user_id AND m.id = t.material_id
		WHERE t.user_id = ?1 AND t.id = ?2`, l.ID).Scan(&course, &jobID, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if jobID != 0 && finished == 0 {
		running, err := busy(tx, jobID)
		if err != nil {
			return err
		}
		if running {
			return ErrConflict
		}
	}
	if len(l.Materials) == 0 {
		return ErrNotFound
	}
	pages := make([]int, len(l.Materials))
	for i, id := range l.Materials {
		var kind string
		var count int
		err := tx.QueryRow(ctx, `SELECT m.kind, m.pages, (SELECT COUNT(*) FROM transcript_materials l WHERE l.user_id = m.user_id AND l.material_id = m.id AND l.transcript_id != ?4)
			FROM materials m WHERE m.user_id = ?1 AND m.id = ?2 AND m.course_id = ?3`, id, course, l.ID).Scan(&kind, &pages[i], &count)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != "pdf") {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if count >= MaxTranscriptsPerMaterial {
			return ErrLimit
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM transcript_materials WHERE user_id = ?1 AND transcript_id = ?2`, l.ID); err != nil {
		return err
	}
	if err := linkMaterials(ctx, tx, l.ID, l.Materials, pages); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE transcripts SET material_id = ?3, materials_by = ?4, job_id = ?5, finished_at = ?6 WHERE user_id = ?1 AND id = ?2`,
		l.ID, l.Materials[0], l.MaterialsBy, l.JobID, l.FinishedAt); err != nil {
		return err
	}
	for _, p := range l.Placements {
		if _, err := tx.Exec(ctx, `UPDATE transcript_paragraphs SET page = ?4, kind = ?5, decided = ?6, page_from = ?7, page_to = ?8, failed = ?9
			WHERE user_id = ?1 AND transcript_id = ?2 AND seq = ?3`, l.ID, p.Seq, p.Page, p.Kind, p.Decided, p.From, p.To, p.Failed); err != nil {
			return err
		}
	}
	return nil
}

// ApplyOrganize moves materials where an automatic sorting says (a move's
// Event -1 keeps the event the material goes with), each keeping who placed
// it, and makes transcripts cover the PDFs links say, and keeps
// how it all was so UndoOrganize can put it back. All changes succeed or
// none; busy tells whether a transcript's job still runs (ErrConflict).
func (u *UserStore) ApplyOrganize(ctx context.Context, moves []MaterialPlace, links []TranscriptLink, busy func(tx tenant.DB, jobID int64) (bool, error)) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		before := organizeBefore{Materials: make([]MaterialPlace, 0, len(moves)), Transcripts: make([]TranscriptLink, 0, len(links))}
		for _, m := range moves {
			at, err := placeOf(ctx, tx, m.ID)
			if err != nil {
				return err
			}
			before.Materials = append(before.Materials, at)
			m.CourseBy, m.WeekBy, m.EventBy = at.CourseBy, at.WeekBy, at.EventBy
			if m.Event < 0 {
				m.Event = at.Event // the move does not say
			}
			if err := place(ctx, tx, m); err != nil {
				return err
			}
		}
		for _, l := range links {
			was, err := linkOf(ctx, tx, l.ID)
			if err != nil {
				return err
			}
			before.Transcripts = append(before.Transcripts, was)
			if err := relink(ctx, tx, l, busy); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO organize_undo (user_id, before, created_at) VALUES (?1, ?2, ?3)
			ON CONFLICT (user_id) DO UPDATE SET before = excluded.before, created_at = excluded.created_at`, jsonText(before), now())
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

// UndoOrganize puts the materials and transcripts of the last automatic
// sorting back as they were, once. One deleted since is skipped. ErrNotFound
// when there is nothing to undo, ErrConflict when busy says the job of a
// transcript to put back runs.
func (u *UserStore) UndoOrganize(ctx context.Context, busy func(tx tenant.DB, jobID int64) (bool, error)) (int, error) {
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
		var before organizeBefore
		if strings.HasPrefix(raw, "[") {
			// Kept before transcripts were sorted too: materials only.
			err = json.Unmarshal([]byte(raw), &before.Materials)
		} else {
			err = json.Unmarshal([]byte(raw), &before)
		}
		if err != nil {
			return err
		}
		for _, p := range before.Materials {
			switch err := place(ctx, tx, p); {
			case errors.Is(err, ErrNotFound):
				continue
			case err != nil:
				return err
			}
			restored++
		}
		for _, l := range before.Transcripts {
			switch err := relink(ctx, tx, l, busy); {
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
