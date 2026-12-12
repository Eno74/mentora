package store

import (
	"context"
	"database/sql"
	"errors"

	"harness/internal/tenant"
)

// The school LMS connection of a user and what was found in the LMS
// (migrations/008_lms.sql). The service seals the secrets; this file only
// keeps the bytes.

// ErrExists: the user has a connection already.
var ErrExists = errors.New("store: exists already")

// LMSConnection is a user's row of lms_connections.
type LMSConnection struct {
	Name, URL, Kind, Recipe string
	// DataKey is the connection's data key sealed under the master key;
	// Session and Account are sealed under the data key (nil: none).
	DataKey, Session, Account []byte
	Schedule                  LMSSchedule
	SyncedAt                  int64
	LearnState                string
	Done, Total               int
	Problem, Learned          string
	CreatedAt                 int64
}

// LMSSchedule is when a connection syncs by itself: every day (Weekday -1)
// or on one weekday (0 Sunday .. 6 Saturday), at Minute minutes after
// midnight in the time zone Zone (an IANA name).
type LMSSchedule struct {
	Weekday int
	Minute  int
	Zone    string
}

// LMSConnection returns the user's connection, or ErrNotFound.
func (u *UserStore) LMSConnection(ctx context.Context) (LMSConnection, error) {
	var c LMSConnection
	err := u.db.QueryRow(ctx, `SELECT name, url, kind, recipe, data_key, session, account, sync_weekday, sync_minute, time_zone, synced_at,
		learn_state, done, total, problem, learned, created_at FROM lms_connections WHERE user_id = ?1`).
		Scan(&c.Name, &c.URL, &c.Kind, &c.Recipe, &c.DataKey, &c.Session, &c.Account, &c.Schedule.Weekday, &c.Schedule.Minute,
			&c.Schedule.Zone, &c.SyncedAt, &c.LearnState, &c.Done, &c.Total, &c.Problem, &c.Learned, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// CreateLMSConnection adds the user's connection; ErrExists when there is one.
func (u *UserStore) CreateLMSConnection(ctx context.Context, c LMSConnection) error {
	res, err := u.db.Exec(ctx, `INSERT INTO lms_connections (user_id, name, url, kind, recipe, data_key, session, account,
		sync_weekday, sync_minute, time_zone, created_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12) ON CONFLICT (user_id) DO NOTHING`,
		c.Name, c.URL, c.Kind, c.Recipe, c.DataKey, c.Session, c.Account, c.Schedule.Weekday, c.Schedule.Minute, c.Schedule.Zone, now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrExists
	}
	return nil
}

// lmsColumns are the columns of a connection that change one at a time.
var lmsColumns = map[string]bool{
	"session": true, "account": true, "synced_at": true, "learn_state": true, "problem": true, "learned": true,
}

// SetLMSSchedule sets when the connection syncs by itself; ErrNotFound
// without one.
func (u *UserStore) SetLMSSchedule(ctx context.Context, sc LMSSchedule) error {
	res, err := u.db.Exec(ctx, `UPDATE lms_connections SET sync_weekday = ?2, sync_minute = ?3, time_zone = ?4 WHERE user_id = ?1`,
		sc.Weekday, sc.Minute, sc.Zone)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetLMS sets one column of the user's connection (see lmsColumns);
// ErrNotFound without one.
func (u *UserStore) SetLMS(ctx context.Context, column string, value any) error {
	if !lmsColumns[column] {
		return errors.New("store: not a column of the LMS connection: " + column)
	}
	res, err := u.db.Exec(ctx, `UPDATE lms_connections SET `+column+` = ?2 WHERE user_id = ?1`, value)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetLMSProgress keeps how far the running job got.
func (u *UserStore) SetLMSProgress(ctx context.Context, done, total int) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_connections SET done = ?2, total = ?3 WHERE user_id = ?1`, done, total)
	return err
}

// SetLMSRecipe keeps a learned recipe; the connection reads by it from now.
func (u *UserStore) SetLMSRecipe(ctx context.Context, recipe string) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_connections SET recipe = ?2, kind = 'recipe', learn_state = '' WHERE user_id = ?1`, recipe)
	return err
}

// DeleteLMSConnection deletes the connection (its sealed secrets and data
// key with it) and what was waiting for the student:
// deadlines not taken, notices, captions. The courses and the files taken
// stay, so connecting again takes nothing twice.
func (u *UserStore) DeleteLMSConnection(ctx context.Context) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		for _, q := range []string{
			`DELETE FROM lms_connections WHERE user_id = ?1`,
			`DELETE FROM lms_items WHERE user_id = ?1 AND (kind IN ('notice', 'caption') OR kind = 'deadline' AND status != 'accepted')`,
			`UPDATE lms_courses SET listed = 0 WHERE user_id = ?1`,
		} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
}

// LMSScheduled is a connection that syncs by itself: signed in, readable,
// with at least one course chosen.
type LMSScheduled struct {
	UserID              int64
	Schedule            LMSSchedule
	SyncedAt, CreatedAt int64
}

// ScheduledLMS returns every connection that syncs by itself, for the
// scheduler to tell which are due. It reads every user's rows: only the
// scheduler calls it, and queues each user's sync under that user.
func (s *Store) ScheduledLMS(ctx context.Context) ([]LMSScheduled, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.user_id, c.sync_weekday, c.sync_minute, c.time_zone, c.synced_at, c.created_at
		FROM lms_connections c
		WHERE c.session IS NOT NULL AND (c.kind != 'recipe' OR c.recipe != '')
		AND EXISTS (SELECT 1 FROM lms_courses k WHERE k.user_id = c.user_id AND k.selected = 1 AND k.listed = 1)
		ORDER BY c.synced_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LMSScheduled
	for rows.Next() {
		var c LMSScheduled
		if err := rows.Scan(&c.UserID, &c.Schedule.Weekday, &c.Schedule.Minute, &c.Schedule.Zone, &c.SyncedAt, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// HasLMSCourseChosen says whether a course of the LMS's list is chosen for
// syncing.
func (u *UserStore) HasLMSCourseChosen(ctx context.Context) (bool, error) {
	var n int
	err := u.db.QueryRow(ctx, `SELECT COUNT(*) FROM lms_courses WHERE user_id = ?1 AND selected = 1 AND listed = 1`).Scan(&n)
	return n > 0, err
}

// LMSCourse is a course of the LMS.
type LMSCourse struct {
	ID, Name, Code, Professor string
	Selected                  bool
	// CourseID is the Mentora course: -1 a new one, 0 matched at the next
	// sync.
	CourseID int64
	// Problem is why the course's last read failed, a code; "" when it went
	// through.
	Problem string
}

// LMSCourses returns the courses of the LMS's latest list in its order;
// selected only those chosen for syncing.
func (u *UserStore) LMSCourses(ctx context.Context, selected bool) ([]LMSCourse, error) {
	rows, err := u.db.Query(ctx, `SELECT lms_id, name, code, professor, selected, course_id, problem FROM lms_courses
		WHERE user_id = ?1 AND listed = 1 AND (?2 = 0 OR selected = 1) ORDER BY position, lms_id`, selected)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LMSCourse
	for rows.Next() {
		var c LMSCourse
		if err := rows.Scan(&c.ID, &c.Name, &c.Code, &c.Professor, &c.Selected, &c.CourseID, &c.Problem); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListLMSCourses replaces the LMS's list: the courses in it, in this order,
// are listed; choices made before stay with each.
func (u *UserStore) ListLMSCourses(ctx context.Context, list []LMSCourse) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		if _, err := tx.Exec(ctx, `UPDATE lms_courses SET listed = 0 WHERE user_id = ?1`); err != nil {
			return err
		}
		for i, c := range list {
			if _, err := tx.Exec(ctx, `INSERT INTO lms_courses (user_id, lms_id, name, code, professor, position) VALUES (?1, ?2, ?3, ?4, ?5, ?6)
				ON CONFLICT (user_id, lms_id) DO UPDATE SET name = excluded.name, code = excluded.code, professor = excluded.professor,
				position = excluded.position, listed = 1 WHERE user_id = ?1`, c.ID, c.Name, c.Code, c.Professor, i); err != nil {
				return err
			}
		}
		return nil
	})
}

// ChooseLMSCourses saves which courses are synced and into which Mentora
// course; the caller checked the courses are the user's.
func (u *UserStore) ChooseLMSCourses(ctx context.Context, choices []LMSCourse) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		for _, c := range choices {
			if _, err := tx.Exec(ctx, `UPDATE lms_courses SET selected = ?3, course_id = ?4 WHERE user_id = ?1 AND lms_id = ?2`,
				c.ID, c.Selected, c.CourseID); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetLMSCourseProblem keeps why the course's read failed ("" it went through).
func (u *UserStore) SetLMSCourseProblem(ctx context.Context, lmsID, code string) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_courses SET problem = ?3 WHERE user_id = ?1 AND lms_id = ?2`, lmsID, code)
	return err
}

// LinkLMSCourse sets the Mentora course an LMS course fills.
func (u *UserStore) LinkLMSCourse(ctx context.Context, lmsID string, courseID int64) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_courses SET course_id = ?3 WHERE user_id = ?1 AND lms_id = ?2`, lmsID, courseID)
	return err
}

// LinkedCourseIDs are the Mentora courses an LMS course fills.
func (u *UserStore) LinkedCourseIDs(ctx context.Context) ([]int64, error) {
	return u.int64s(ctx, `SELECT course_id FROM lms_courses WHERE user_id = ?1 AND course_id > 0`)
}

func (u *UserStore) int64s(ctx context.Context, q string, args ...any) ([]int64, error) {
	rows, err := u.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LMSFileCounts are the files of an LMS course found and taken.
func (u *UserStore) LMSFileCounts(ctx context.Context, course string) (files, imported int, err error) {
	err = u.db.QueryRow(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE status = 'imported') FROM lms_items
		WHERE user_id = ?1 AND lms_course = ?2 AND kind = 'file' AND status != 'duplicate'`, course).Scan(&files, &imported)
	return files, imported, err
}

// LMSReadKeys are the containers of a course whose files were all listed.
func (u *UserStore) LMSReadKeys(ctx context.Context, course string) (map[string]bool, error) {
	rows, err := u.db.Query(ctx, `SELECT lms_id FROM lms_items WHERE user_id = ?1 AND lms_course = ?2 AND kind = 'read'`, course)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	read := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		read[k] = true
	}
	return read, rows.Err()
}

// LMSItem is a row of lms_items. CourseID is the Mentora course of its LMS
// course, where a query joins it.
type LMSItem struct {
	ID                                                       int64
	Course, Kind, LMSID, Title, URL, ViewURL, Status, Reason string
	At, DeadlineKind, SHA256, Body, Screened, State          string
	Week                                                     int
	MaterialID, EventID, CourseID                            int64
	Data                                                     []byte
}

// AddLMSFile records a file found; one known already only gets its new
// addresses while it is still to be taken.
func (u *UserStore) AddLMSFile(ctx context.Context, course string, it LMSItem) error {
	_, err := u.db.Exec(ctx, `INSERT INTO lms_items (user_id, lms_course, kind, lms_id, title, url, view_url, week, status, created_at)
		VALUES (?1, ?2, 'file', ?3, ?4, ?5, ?6, ?7, 'new', ?8)
		ON CONFLICT (user_id, lms_course, kind, lms_id) DO UPDATE SET url = excluded.url, view_url = excluded.view_url
		WHERE lms_items.user_id = ?1 AND lms_items.status IN ('new', 'failed')`, course, it.LMSID, it.Title, it.URL, it.ViewURL, it.Week, now())
	return err
}

// AddLMSRead records a container whose files were all listed.
func (u *UserStore) AddLMSRead(ctx context.Context, course, key string) error {
	_, err := u.db.Exec(ctx, `INSERT INTO lms_items (user_id, lms_course, kind, lms_id, status, created_at) VALUES (?1, ?2, 'read', ?3, 'done', ?4)
		ON CONFLICT DO NOTHING`, course, key, now())
	return err
}

// PendingLMSFiles are the files of a course still to be taken.
func (u *UserStore) PendingLMSFiles(ctx context.Context, course string) ([]LMSItem, error) {
	rows, err := u.db.Query(ctx, `SELECT id, title, url, week FROM lms_items WHERE user_id = ?1 AND lms_course = ?2 AND kind = 'file'
		AND status IN ('new', 'failed') ORDER BY id`, course)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LMSItem
	for rows.Next() {
		it := LMSItem{Course: course, Kind: "file"}
		if err := rows.Scan(&it.ID, &it.Title, &it.URL, &it.Week); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// SetLMSFile records what became of a file.
func (u *UserStore) SetLMSFile(ctx context.Context, id int64, status, reason, sum string, material int64) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_items SET status = ?3, reason = ?4, sha256 = ?5, material_id = ?6 WHERE user_id = ?1 AND id = ?2`,
		id, status, reason, sum, material)
	return err
}

// LMSMaterialByHash returns the material a file of these bytes became in the
// Mentora course, or ErrNotFound.
func (u *UserStore) LMSMaterialByHash(ctx context.Context, sum string, courseID int64) (int64, error) {
	var id int64
	err := u.db.QueryRow(ctx, `SELECT i.material_id FROM lms_items i JOIN lms_courses c ON c.user_id = ?1 AND c.lms_id = i.lms_course
		WHERE i.user_id = ?1 AND i.kind = 'file' AND i.status = 'imported' AND i.sha256 = ?2 AND c.course_id = ?3 LIMIT 1`, sum, courseID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// LMSDeadline returns a deadline of a course by the LMS's id, or ErrNotFound.
func (u *UserStore) LMSDeadline(ctx context.Context, course, lmsID string) (LMSItem, error) {
	it := LMSItem{Course: course, Kind: "deadline", LMSID: lmsID}
	err := u.db.QueryRow(ctx, `SELECT id, status, at, event_id FROM lms_items WHERE user_id = ?1 AND lms_course = ?2 AND kind = 'deadline' AND lms_id = ?3`,
		course, lmsID).Scan(&it.ID, &it.Status, &it.At, &it.EventID)
	if errors.Is(err, sql.ErrNoRows) {
		return it, ErrNotFound
	}
	return it, err
}

// AddLMSDeadline records a new deadline for the student to decide on.
func (u *UserStore) AddLMSDeadline(ctx context.Context, course string, it LMSItem) error {
	_, err := u.db.Exec(ctx, `INSERT INTO lms_items (user_id, lms_course, kind, lms_id, title, view_url, at, deadline_kind, state, status, created_at)
		VALUES (?1, ?2, 'deadline', ?3, ?4, ?5, ?6, ?7, ?8, 'pending', ?9)`, course, it.LMSID, it.Title, it.ViewURL, it.At, it.DeadlineKind, it.State, now())
	return err
}

// SetLMSDeadlineState records what the LMS shows of a deadline's submission.
func (u *UserStore) SetLMSDeadlineState(ctx context.Context, course, lmsID, state string) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_items SET state = ?4 WHERE user_id = ?1 AND lms_course = ?2 AND kind = 'deadline' AND lms_id = ?3`,
		course, lmsID, state)
	return err
}

// TaskLMS is what the school's LMS says of an event of the course that came
// from one of its deadlines: the submission's state and where it is opened.
type TaskLMS struct {
	EventID int64  `json:"event_id"`
	State   string `json:"state"`
	URL     string `json:"url"`
}

// TaskLMS lists it for the course's events that came from LMS deadlines.
func (u *UserStore) TaskLMS(ctx context.Context, courseID int64) ([]TaskLMS, error) {
	rows, err := u.db.Query(ctx, `SELECT i.event_id, i.state, i.view_url FROM lms_items i
		JOIN lms_courses c ON c.user_id = ?1 AND c.lms_id = i.lms_course
		WHERE i.user_id = ?1 AND c.course_id = ?2 AND i.kind = 'deadline' AND i.status = 'accepted' AND i.event_id > 0 ORDER BY i.id`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TaskLMS{}
	for rows.Next() {
		var t TaskLMS
		if err := rows.Scan(&t.EventID, &t.State, &t.URL); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TaskFile is a material the LMS posted with one of the course's events:
// an attachment of an assignment whose deadline became the event, or of a
// notice whose exam was applied to it.
type TaskFile struct {
	MaterialID, EventID int64
}

// TaskFiles lists them for the course: one event per material, the first.
func (u *UserStore) TaskFiles(ctx context.Context, courseID int64) ([]TaskFile, error) {
	rows, err := u.db.Query(ctx, `SELECT f.material_id, MIN(e.id) FROM lms_items f
		JOIN lms_courses c ON c.user_id = ?1 AND c.lms_id = f.lms_course
		JOIN materials m ON m.user_id = ?1 AND m.id = f.material_id AND m.course_id = ?2
		JOIN course_events e ON e.user_id = ?1 AND e.course_id = ?2 AND e.id IN (
			SELECT d.event_id FROM lms_items d WHERE d.user_id = ?1 AND d.lms_course = f.lms_course AND d.kind = 'deadline'
				AND d.status = 'accepted' AND substr(f.lms_id, 1, length(d.lms_id) + 1) = d.lms_id || ':'
			UNION
			SELECT n.event_id FROM notice_exams n WHERE n.user_id = ?1 AND n.lms_course = f.lms_course AND n.status = 'applied'
				AND substr(f.lms_id, 1, length(n.notice) + 8) = 'notice:' || n.notice || ':')
		WHERE f.user_id = ?1 AND c.course_id = ?2 AND f.kind = 'file' AND f.status IN ('imported', 'duplicate') AND f.material_id > 0
		GROUP BY f.material_id ORDER BY f.material_id`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TaskFile
	for rows.Next() {
		var t TaskFile
		if err := rows.Scan(&t.MaterialID, &t.EventID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AttachTaskFiles puts each material with its event, unless the student
// said where it goes (its event, or its week) or it goes with one already.
// It returns how many it put.
func (u *UserStore) AttachTaskFiles(ctx context.Context, files []TaskFile) (int, error) {
	n := 0
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		for _, f := range files {
			res, err := tx.Exec(ctx, `UPDATE materials SET event_id = ?3 WHERE user_id = ?1 AND id = ?2 AND event_id = 0 AND event_by = '' AND week_by = ''
				AND EXISTS (SELECT 1 FROM course_events e WHERE e.user_id = ?1 AND e.id = ?3 AND e.course_id = materials.course_id)`, f.MaterialID, f.EventID)
			if err != nil {
				return err
			}
			changed, _ := res.RowsAffected()
			n += int(changed)
		}
		return nil
	})
	return n, err
}

// SetLMSDeadline sets a deadline's date, title (when not ""), status and event.
func (u *UserStore) SetLMSDeadline(ctx context.Context, id int64, at, title, status string, event int64) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_items SET at = ?3, title = CASE WHEN ?4 = '' THEN title ELSE ?4 END, status = ?5, event_id = ?6
		WHERE user_id = ?1 AND id = ?2 AND kind = 'deadline'`, id, at, title, status, event)
	return err
}

// PendingLMSDeadline returns a deadline waiting for the student, with the
// Mentora course of its LMS course; ErrNotFound for any other.
func (u *UserStore) PendingLMSDeadline(ctx context.Context, id int64) (LMSItem, error) {
	it := LMSItem{ID: id, Kind: "deadline"}
	err := u.db.QueryRow(ctx, `SELECT i.lms_course, i.title, i.at, i.deadline_kind, i.event_id, c.course_id FROM lms_items i
		JOIN lms_courses c ON c.user_id = ?1 AND c.lms_id = i.lms_course
		WHERE i.user_id = ?1 AND i.id = ?2 AND i.kind = 'deadline' AND i.status = 'pending'`, id).
		Scan(&it.Course, &it.Title, &it.At, &it.DeadlineKind, &it.EventID, &it.CourseID)
	if errors.Is(err, sql.ErrNoRows) {
		return it, ErrNotFound
	}
	return it, err
}

// AddLMSNotice records a notice, or the new title, address and date of one
// known already, and its text when it was read (Body; "" keeps the text
// kept before).
func (u *UserStore) AddLMSNotice(ctx context.Context, course string, it LMSItem) error {
	_, err := u.db.Exec(ctx, `INSERT INTO lms_items (user_id, lms_course, kind, lms_id, title, view_url, at, body, status, created_at)
		VALUES (?1, ?2, 'notice', ?3, ?4, ?5, ?6, ?7, 'new', ?8)
		ON CONFLICT (user_id, lms_course, kind, lms_id) DO UPDATE SET title = excluded.title, view_url = excluded.view_url,
		at = CASE WHEN excluded.at = '' THEN lms_items.at ELSE excluded.at END,
		body = CASE WHEN excluded.body = '' THEN lms_items.body ELSE excluded.body END
		WHERE lms_items.user_id = ?1`, course, it.LMSID, it.Title, it.ViewURL, it.At, it.Body, now())
	return err
}

// LMSNotices are the notices of a course with their text and the hash they
// were last read for exams with (Screened).
func (u *UserStore) LMSNotices(ctx context.Context, course string) ([]LMSItem, error) {
	rows, err := u.db.Query(ctx, `SELECT id, lms_id, title, view_url, at, body, screened FROM lms_items
		WHERE user_id = ?1 AND lms_course = ?2 AND kind = 'notice' ORDER BY at, id`, course)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LMSItem
	for rows.Next() {
		it := LMSItem{Course: course, Kind: "notice"}
		if err := rows.Scan(&it.ID, &it.LMSID, &it.Title, &it.ViewURL, &it.At, &it.Body, &it.Screened); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// SetLMSNoticeScreened records the hash a notice was read for exams with.
func (u *UserStore) SetLMSNoticeScreened(ctx context.Context, id int64, hash string) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_items SET screened = ?3 WHERE user_id = ?1 AND id = ?2 AND kind = 'notice'`, id, hash)
	return err
}

// AddLMSVideo records an online lecture of a course's week, or its new
// title and week.
func (u *UserStore) AddLMSVideo(ctx context.Context, course string, it LMSItem) error {
	_, err := u.db.Exec(ctx, `INSERT INTO lms_items (user_id, lms_course, kind, lms_id, title, week, status, created_at)
		VALUES (?1, ?2, 'video', ?3, ?4, ?5, 'new', ?6)
		ON CONFLICT (user_id, lms_course, kind, lms_id) DO UPDATE SET title = excluded.title, week = excluded.week
		WHERE lms_items.user_id = ?1`, course, it.LMSID, it.Title, it.Week, now())
	return err
}

// LMSVideo is an online lecture of a week of a Mentora course's LMS course.
type LMSVideo struct {
	Week  int    `json:"week"`
	Title string `json:"title"`
}

// LMSVideos are the online lectures of the LMS courses that fill the course,
// by week.
func (u *UserStore) LMSVideos(ctx context.Context, courseID int64) ([]LMSVideo, error) {
	rows, err := u.db.Query(ctx, `SELECT i.week, i.title FROM lms_items i JOIN lms_courses c ON c.user_id = ?1 AND c.lms_id = i.lms_course
		WHERE i.user_id = ?1 AND i.kind = 'video' AND c.course_id = ?2 ORDER BY i.week, i.id`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LMSVideo{}
	for rows.Next() {
		var v LMSVideo
		if err := rows.Scan(&v.Week, &v.Title); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// HasLMSCaption says whether a caption track was taken already.
func (u *UserStore) HasLMSCaption(ctx context.Context, course, lmsID string) (bool, error) {
	var n int
	err := u.db.QueryRow(ctx, `SELECT COUNT(*) FROM lms_items WHERE user_id = ?1 AND lms_course = ?2 AND kind = 'caption' AND lms_id = ?3`,
		course, lmsID).Scan(&n)
	return n > 0, err
}

// AddLMSCaption keeps a caption track until it is a transcript.
func (u *UserStore) AddLMSCaption(ctx context.Context, course string, it LMSItem) (int64, error) {
	var id int64
	err := u.db.QueryRow(ctx, `INSERT INTO lms_items (user_id, lms_course, kind, lms_id, title, url, week, status, data, created_at)
		VALUES (?1, ?2, 'caption', ?3, ?4, ?5, ?6, 'pending', ?7, ?8) RETURNING id`, course, it.LMSID, it.Title, it.URL, it.Week, it.Data, now()).Scan(&id)
	return id, err
}

// LMSWeekMaterials are the materials the files of a course's week became.
func (u *UserStore) LMSWeekMaterials(ctx context.Context, course string, week int) ([]int64, error) {
	return u.int64s(ctx, `SELECT material_id FROM lms_items WHERE user_id = ?1 AND lms_course = ?2 AND kind = 'file'
		AND status = 'imported' AND week = ?3`, course, week)
}

// PendingLMSCaption returns a caption track waiting to be a transcript.
func (u *UserStore) PendingLMSCaption(ctx context.Context, id int64) (LMSItem, error) {
	it := LMSItem{ID: id, Kind: "caption"}
	err := u.db.QueryRow(ctx, `SELECT title, week, data FROM lms_items WHERE user_id = ?1 AND id = ?2 AND kind = 'caption' AND status = 'pending'`, id).
		Scan(&it.Title, &it.Week, &it.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return it, ErrNotFound
	}
	return it, err
}

// TookLMSCaption records that a caption track became a transcript.
func (u *UserStore) TookLMSCaption(ctx context.Context, id, material int64) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_items SET status = 'imported', material_id = ?3, data = NULL WHERE user_id = ?1 AND id = ?2`, id, material)
	return err
}

// LMSItems are the items of listed courses shown to the student, by what
// they are: "deadlines" waiting, the latest "notices" and "links" of chosen
// courses, "captions" waiting for a PDF.
func (u *UserStore) LMSItems(ctx context.Context, what string) ([]LMSItem, error) {
	where := map[string]string{
		"deadlines": `i.kind = 'deadline' AND i.status = 'pending' ORDER BY i.at, i.id`,
		"notices":   `i.kind = 'notice' AND c.selected = 1 ORDER BY i.at DESC, i.id DESC LIMIT 10`,
		"links":     `i.kind = 'file' AND i.status = 'link' AND c.selected = 1 ORDER BY i.id DESC LIMIT 50`,
		"captions":  `i.kind = 'caption' AND i.status = 'pending' ORDER BY i.id`,
	}[what]
	if where == "" {
		return nil, errors.New("store: unknown LMS item list " + what)
	}
	rows, err := u.db.Query(ctx, `SELECT i.id, i.lms_course, i.title, i.deadline_kind, i.at, i.reason, i.view_url, c.course_id
		FROM lms_items i JOIN lms_courses c ON c.user_id = ?1 AND c.lms_id = i.lms_course
		WHERE i.user_id = ?1 AND c.listed = 1 AND `+where)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LMSItem
	for rows.Next() {
		var it LMSItem
		if err := rows.Scan(&it.ID, &it.Course, &it.Title, &it.DeadlineKind, &it.At, &it.Reason, &it.ViewURL, &it.CourseID); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
