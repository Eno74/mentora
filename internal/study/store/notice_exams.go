package store

import (
	"context"
	"database/sql"

	"harness/internal/tenant"
)

// NoticeExam is an exam, quiz, presentation or deadline an LMS notice
// announces, waiting for the student to apply it to the course's events or
// to dismiss it (migrations/019_notice_exams.sql). EventID is the event it
// changes, 0 for a new one.
type NoticeExam struct {
	ID          int64   `json:"id"`
	CourseID    int64   `json:"course_id"`
	EventID     int64   `json:"event_id"`
	NoticeTitle string  `json:"notice_title"`
	NoticeURL   string  `json:"notice_url"`
	Posted      string  `json:"posted"` // 'YYYY-MM-DD HH:MM', '' when unknown
	Kind        string  `json:"kind"`
	Title       string  `json:"title"`
	Date        string  `json:"date"`
	Time        string  `json:"time"`
	Place       string  `json:"place"`
	ScopeFrom   int     `json:"scope_from"`
	ScopeTo     int     `json:"scope_to"`
	ScopeText   string  `json:"scope_text"`
	Format      string  `json:"format"`
	Weight      float64 `json:"weight"`
	// Estimated says it was read by rules, without a model.
	Estimated bool   `json:"estimated"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
	// Course and Notice are the LMS's ids of the course and the notice.
	Course string `json:"-"`
	Notice string `json:"-"`
}

const noticeExamColumns = `id, course_id, event_id, notice_title, notice_url, posted, kind, title, date, time, place,
	scope_from, scope_to, scope_text, format, weight, estimated, status, created_at, lms_course, notice`

func scanNoticeExams(rows *sql.Rows, err error) ([]NoticeExam, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NoticeExam{}
	for rows.Next() {
		var n NoticeExam
		if err := rows.Scan(&n.ID, &n.CourseID, &n.EventID, &n.NoticeTitle, &n.NoticeURL, &n.Posted, &n.Kind, &n.Title, &n.Date, &n.Time,
			&n.Place, &n.ScopeFrom, &n.ScopeTo, &n.ScopeText, &n.Format, &n.Weight, &n.Estimated, &n.Status, &n.CreatedAt, &n.Course, &n.Notice); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ReplaceNoticeExams keeps what a notice of an LMS course announces, in
// place of what it announced before and is still waiting. One that waits for
// the same event (or, for a new one, of the same kind and title) from an
// older notice gives way to it; one from a newer notice stays, and this one
// is not kept. ErrNotFound when the course is not the user's.
func (u *UserStore) ReplaceNoticeExams(ctx context.Context, courseID int64, course, notice string, list []NoticeExam) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := courseExists(ctx, tx, courseID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM notice_exams WHERE user_id = ?1 AND course_id = ?2 AND lms_course = ?3 AND notice = ?4 AND status = 'pending'`,
			courseID, course, notice); err != nil {
			return err
		}
		waiting, err := scanNoticeExams(tx.Query(ctx, `SELECT `+noticeExamColumns+` FROM notice_exams WHERE user_id = ?1 AND course_id = ?2 AND status = 'pending'`, courseID))
		if err != nil {
			return err
		}
		for _, n := range list {
			stale := false
			for _, w := range waiting {
				same := n.EventID > 0 && w.EventID == n.EventID || n.EventID == 0 && w.EventID == 0 && matchKey(w.Kind, w.Title) == matchKey(n.Kind, n.Title)
				switch {
				case !same:
				case w.Posted <= n.Posted:
					if _, err := tx.Exec(ctx, `DELETE FROM notice_exams WHERE user_id = ?1 AND id = ?2`, w.ID); err != nil {
						return err
					}
				default:
					stale = true
				}
			}
			if stale {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO notice_exams (user_id, course_id, lms_course, notice, notice_title, notice_url, posted, kind, title,
				date, time, place, scope_from, scope_to, scope_text, format, weight, estimated, event_id, created_at)
				VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18, ?19, ?20)`,
				courseID, course, notice, n.NoticeTitle, n.NoticeURL, n.Posted, n.Kind, n.Title, n.Date, n.Time, n.Place,
				n.ScopeFrom, n.ScopeTo, n.ScopeText, n.Format, n.Weight, n.Estimated, n.EventID, now()); err != nil {
				return err
			}
		}
		return nil
	})
}

// NoticeExams are the ones waiting for the student: of a course, or with
// courseID 0 of every course. Newest notice first.
func (u *UserStore) NoticeExams(ctx context.Context, courseID int64) ([]NoticeExam, error) {
	return scanNoticeExams(u.db.Query(ctx, `SELECT `+noticeExamColumns+` FROM notice_exams WHERE user_id = ?1 AND status = 'pending'
		AND (?2 = 0 OR course_id = ?2) ORDER BY posted DESC, id DESC`, courseID))
}

// NoticeExam returns one waiting for the student, or ErrNotFound.
func (u *UserStore) NoticeExam(ctx context.Context, id int64) (NoticeExam, error) {
	list, err := scanNoticeExams(u.db.Query(ctx, `SELECT `+noticeExamColumns+` FROM notice_exams WHERE user_id = ?1 AND id = ?2 AND status = 'pending'`, id))
	if err != nil {
		return NoticeExam{}, err
	}
	if len(list) == 0 {
		return NoticeExam{}, ErrNotFound
	}
	return list[0], nil
}

// ApplyNoticeExam puts e, the values the student chose, in the event the
// notice exam changes (or a new event of its course when it has none, or
// that event is gone), names the notice as their source, and marks it
// applied. Whether the event was edited by hand stays as it was. It returns
// the event. ErrNotFound when it is not waiting.
func (u *UserStore) ApplyNoticeExam(ctx context.Context, id int64, e Event) (Event, error) {
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		list, err := scanNoticeExams(tx.Query(ctx, `SELECT `+noticeExamColumns+` FROM notice_exams WHERE user_id = ?1 AND id = ?2 AND status = 'pending'`, id))
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return ErrNotFound
		}
		n := list[0]
		e.CourseID, e.SourceURL, e.SourceTitle, e.SourceAt = n.CourseID, n.NoticeURL, n.NoticeTitle, n.Posted
		e.ID = 0
		if n.EventID > 0 {
			res, err := tx.Exec(ctx, `UPDATE course_events SET kind = ?4, title = ?5, date = ?6, time = ?7, scope_from = ?8, scope_to = ?9,
				scope_text = ?10, place = ?11, format = ?12, weight = ?13, source_url = ?14, source_title = ?15, source_at = ?16
				WHERE user_id = ?1 AND course_id = ?2 AND id = ?3`, n.CourseID, n.EventID, e.Kind, e.Title, e.Date, e.Time,
				e.ScopeFrom, e.ScopeTo, e.ScopeText, e.Place, e.Format, e.Weight, e.SourceURL, e.SourceTitle, e.SourceAt)
			if err != nil {
				return err
			}
			if changed, _ := res.RowsAffected(); changed > 0 {
				e.ID = n.EventID
			}
		}
		if e.ID == 0 {
			e.Edited = false
			if e.ID, err = insertEvent(ctx, tx, n.CourseID, e); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE notice_exams SET status = 'applied', event_id = ?3, decided_at = ?4 WHERE user_id = ?1 AND id = ?2`, id, e.ID, now())
		return err
	})
	return e, err
}

// DismissNoticeExam leaves the course as it is. ErrNotFound when it is not
// waiting.
func (u *UserStore) DismissNoticeExam(ctx context.Context, id int64) error {
	res, err := u.db.Exec(ctx, `UPDATE notice_exams SET status = 'dismissed', decided_at = ?3 WHERE user_id = ?1 AND id = ?2 AND status = 'pending'`, id, now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
