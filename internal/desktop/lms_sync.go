package desktop

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"harness/internal/agent"
	"harness/internal/lms"
	"harness/internal/study"
	"harness/internal/study/store"
)

// lmsCourse is a row of lms_courses.
type lmsCourse struct {
	lms.Course
	Selected bool
	CourseID int64
}

// courses returns the LMS's courses in its order; selected only the ones
// to sync.
func (l *LMS) courses(ctx context.Context, selected bool) ([]lmsCourse, error) {
	q := `SELECT lms_id, name, code, professor, selected, course_id FROM lms_courses WHERE listed = 1`
	if selected {
		q += ` AND selected = 1`
	}
	rows, err := l.DB.QueryContext(ctx, q+` ORDER BY position, lms_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []lmsCourse
	for rows.Next() {
		var c lmsCourse
		if err := rows.Scan(&c.ID, &c.Name, &c.Code, &c.Professor, &c.Selected, &c.CourseID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// readKeys says which containers of a course were read before.
func (l *LMS) readKeys(ctx context.Context, course string) (func(string) bool, error) {
	rows, err := l.DB.QueryContext(ctx, `SELECT lms_id FROM lms_items WHERE lms_course = ? AND kind = 'read'`, course)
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
	return func(k string) bool { return read[k] }, rows.Err()
}

// scan reads the LMS's course list and what each course holds, so the
// student can pick the courses to sync by their files.
func (l *LMS) scan(ctx context.Context) error {
	_, _, adapter, err := l.reader(ctx)
	if err != nil {
		return err
	}
	list, err := adapter.Courses(ctx)
	if err != nil {
		return err
	}
	tx, err := l.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE lms_courses SET listed = 0`); err != nil {
		return err
	}
	for i, c := range list {
		if _, err := tx.ExecContext(ctx, `INSERT INTO lms_courses (lms_id, name, code, professor, position) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (lms_id) DO UPDATE SET name = excluded.name, code = excluded.code, professor = excluded.professor,
			position = excluded.position, listed = 1`, c.ID, c.Name, c.Code, c.Professor, i); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	var first error
	for i, c := range list {
		l.setProgress(i, len(list))
		read, err := l.readKeys(ctx, c.ID)
		if err != nil {
			return err
		}
		content, err := adapter.Content(ctx, c, read)
		if err != nil {
			if stops(ctx, err) {
				return err
			}
			first = cmp.Or(first, err)
			continue
		}
		if err := l.recordFiles(ctx, c.ID, content); err != nil {
			return err
		}
	}
	l.setProgress(len(list), len(list))
	return first
}

// stops says whether a failure ends a read of the LMS; any other leaves the
// one course for next time and goes on with the rest.
func stops(ctx context.Context, err error) bool {
	var p *study.Problem
	return ctx.Err() != nil || errors.Is(err, lms.ErrSession) || errors.As(err, &p) && (p.Code == "storage_full" || p.Code == "limit_reached")
}

// recordFiles keeps the files found and the containers read; files known
// already are left as they are.
func (l *LMS) recordFiles(ctx context.Context, course string, content lms.Content) error {
	now := l.now().UnixMilli()
	for _, f := range content.Files {
		if _, err := l.DB.ExecContext(ctx, `INSERT INTO lms_items (lms_course, kind, lms_id, title, url, view_url, week, status, created_at)
			VALUES (?, 'file', ?, ?, ?, ?, ?, 'new', ?)
			ON CONFLICT (lms_course, kind, lms_id) DO UPDATE SET url = excluded.url, view_url = excluded.view_url
			WHERE lms_items.status IN ('new', 'failed')`, course, f.ID, f.Name, f.URL, f.ViewURL, f.Week, now); err != nil {
			return err
		}
	}
	for _, k := range content.Read {
		if _, err := l.DB.ExecContext(ctx, `INSERT INTO lms_items (lms_course, kind, lms_id, status, created_at) VALUES (?, 'read', ?, 'done', ?)
			ON CONFLICT DO NOTHING`, course, k, now); err != nil {
			return err
		}
	}
	return nil
}

// sync reads the selected courses and takes what is new.
func (l *LMS) sync(ctx context.Context) error {
	_, client, adapter, err := l.reader(ctx)
	if err != nil {
		return err
	}
	courses, err := l.courses(ctx, true)
	if err != nil {
		return err
	}
	budget := lmsFilesPerSync
	var first error
	for i, c := range courses {
		l.setProgress(i, len(courses))
		if err := l.syncCourse(ctx, client, adapter, c, &budget); err != nil {
			if stops(ctx, err) {
				return err
			}
			first = cmp.Or(first, err)
		}
	}
	l.setProgress(len(courses), len(courses))
	// A course that failed waits for the next sync like the rest: the
	// school's server is not asked again every few minutes.
	if _, err := l.DB.ExecContext(ctx, `UPDATE lms_connection SET synced_at = ? WHERE id = 1`, l.now().UnixMilli()); err != nil {
		return err
	}
	return first
}

// syncCourse reads one course and takes what is new.
func (l *LMS) syncCourse(ctx context.Context, client *lms.Client, adapter lms.Adapter, c lmsCourse, budget *int) error {
	courseID, err := l.link(ctx, c)
	if err != nil {
		return err
	}
	read, err := l.readKeys(ctx, c.ID)
	if err != nil {
		return err
	}
	content, err := adapter.Content(ctx, c.Course, read)
	if err != nil {
		return err
	}
	if err := l.recordFiles(ctx, c.ID, content); err != nil {
		return err
	}
	if err := l.importFiles(ctx, client, c.ID, courseID, budget); err != nil {
		return err
	}
	if err := l.recordDeadlines(ctx, c.ID, content.Deadlines); err != nil {
		return err
	}
	if err := l.recordNotices(ctx, c.ID, content.Notices); err != nil {
		return err
	}
	return l.takeCaptions(ctx, client, c.ID, courseID, content.Captions)
}

// courseMatcher pairs LMS courses with Mentora courses: the same course
// number first (as the timetable import keeps it), else the same name.
type courseMatcher struct {
	byCode map[string]int64
	byName map[string]int64
	taken  map[int64]bool
}

func (l *LMS) matcher(ctx context.Context) (*courseMatcher, error) {
	m := &courseMatcher{byCode: map[string]int64{}, byName: map[string]int64{}, taken: map[int64]bool{}}
	courses, err := l.User.Courses(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range courses {
		key := nameKey(c.Name)
		if _, dup := m.byName[key]; dup {
			m.byName[key] = 0 // two of one name: neither is the match
		} else {
			m.byName[key] = c.ID
		}
	}
	coded, err := l.User.CodedCourses(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range coded {
		for _, key := range codeKeys(c.Code) {
			if _, ok := m.byCode[key]; !ok {
				m.byCode[key] = c.ID
			}
		}
	}
	rows, err := l.DB.QueryContext(ctx, `SELECT course_id FROM lms_courses WHERE course_id > 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		m.taken[id] = true
	}
	return m, rows.Err()
}

// match returns the Mentora course of an LMS course, 0 for a new one.
func (m *courseMatcher) match(c lmsCourse) int64 {
	for _, key := range codeKeys(c.Code) {
		if id := m.byCode[key]; id > 0 && !m.taken[id] {
			return id
		}
	}
	if id := m.byName[nameKey(c.Name)]; id > 0 && !m.taken[id] {
		return id
	}
	return 0
}

// codeKeys are the forms a course number is compared in: as written
// (upper case, no spaces) and its digits alone, when it has enough of them
// (the LMS writes "109829-01" what the timetable writes "109829 01").
func codeKeys(code string) []string {
	plain := strings.ToUpper(strings.Join(strings.Fields(code), ""))
	if plain == "" {
		return nil
	}
	digits := strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return r
		}
		return -1
	}, plain)
	if len(digits) >= 5 {
		return []string{plain, "#" + digits}
	}
	return []string{plain}
}

// nameKey compares course names without spaces, punctuation and case.
func nameKey(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
}

// link returns the Mentora course an LMS course fills, matching or making
// it on its first sync.
func (l *LMS) link(ctx context.Context, c lmsCourse) (int64, error) {
	if c.CourseID > 0 {
		if _, err := l.User.Course(ctx, c.CourseID); err == nil {
			return c.CourseID, nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return 0, err
		}
		// The course was deleted (or a Drive copy replaced it): match again.
		c.CourseID = 0
	}
	var id int64
	if c.CourseID == 0 {
		m, err := l.matcher(ctx)
		if err != nil {
			return 0, err
		}
		id = m.match(c)
	}
	if id == 0 {
		created, err := l.Study.CreateCourse(ctx, l.User, c.Name)
		if err != nil {
			return 0, err
		}
		id = created.ID
	}
	_, err := l.DB.ExecContext(ctx, `UPDATE lms_courses SET course_id = ? WHERE lms_id = ?`, id, c.ID)
	return id, err
}

// unsupported are kinds of file a material cannot be; they stay links and
// are not downloaded.
var unsupported = map[string]bool{
	".ppt": true, ".pptx": true, ".doc": true, ".docx": true, ".hwp": true, ".hwpx": true, ".xls": true, ".xlsx": true,
	".zip": true, ".rar": true, ".7z": true, ".alz": true, ".egg": true, ".mp4": true, ".mov": true, ".avi": true, ".mkv": true,
	".mp3": true, ".wav": true, ".m4a": true, ".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".exe": true, ".ipynb": true,
}

// importFiles takes the course's files not taken yet, while the budget lasts.
func (l *LMS) importFiles(ctx context.Context, client *lms.Client, course string, courseID int64, budget *int) error {
	type pending struct {
		id         int64
		name, link string
	}
	rows, err := l.DB.QueryContext(ctx, `SELECT id, title, url FROM lms_items WHERE lms_course = ? AND kind = 'file' AND status IN ('new', 'failed') ORDER BY id`, course)
	if err != nil {
		return err
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.name, &p.link); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range todo {
		set := func(status, reason, sum string, material int64) error {
			_, err := l.DB.ExecContext(ctx, `UPDATE lms_items SET status = ?, reason = ?, sha256 = ?, material_id = ? WHERE id = ?`, status, reason, sum, material, p.id)
			return err
		}
		if p.link == "" {
			if err := set("link", "view_only", "", 0); err != nil {
				return err
			}
			continue
		}
		if unsupported[strings.ToLower(path.Ext(p.name))] {
			if err := set("link", "unsupported", "", 0); err != nil {
				return err
			}
			continue
		}
		if *budget <= 0 {
			return nil
		}
		*budget--
		d, err := client.Download(ctx, p.link, study.MaxUploadBytes)
		switch {
		case errors.Is(err, lms.ErrTooLarge):
			if err := set("link", "too_large", "", 0); err != nil {
				return err
			}
			continue
		case errors.Is(err, lms.ErrBlocked) || lms.IsStatus(err, http.StatusForbidden, http.StatusNotFound, http.StatusGone):
			if err := set("link", "not_downloadable", "", 0); err != nil {
				return err
			}
			continue
		case err != nil:
			return err
		}
		if d.Type == "text/html" && lms.SignedOut(&lms.Page{URL: client.Base(), Type: d.Type, Body: d.Data}) {
			return lms.ErrSession
		}
		sum := sha256.Sum256(d.Data)
		hash := hex.EncodeToString(sum[:])
		var same int64
		err = l.DB.QueryRowContext(ctx, `SELECT i.material_id FROM lms_items i JOIN lms_courses c ON c.lms_id = i.lms_course
			WHERE i.kind = 'file' AND i.status = 'imported' AND i.sha256 = ? AND c.course_id = ? LIMIT 1`, hash, courseID).Scan(&same)
		if err == nil {
			if err := set("duplicate", "", hash, same); err != nil {
				return err
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		name := p.name
		if path.Ext(name) == "" && path.Ext(d.Name) != "" {
			name += path.Ext(d.Name)
		}
		m, err := l.Study.AddMaterial(ctx, l.User, courseID, name, bytes.NewReader(d.Data))
		var prob *study.Problem
		switch {
		case err == nil:
			if err := set("imported", "", hash, m.ID); err != nil {
				return err
			}
		case errors.As(err, &prob) && (prob.Code == "storage_full" || prob.Code == "limit_reached" || prob.Code == "not_found"):
			_ = set("failed", prob.Code, "", 0)
			return err
		case errors.As(err, &prob):
			// The file is not a material (a scan without text, a type Mentora
			// does not read): it stays a link to the LMS.
			if err := set("link", prob.Code, hash, 0); err != nil {
				return err
			}
		default:
			_ = set("failed", "internal", "", 0)
			return err
		}
	}
	return nil
}

// dueText writes a time as the planner keeps dates: 'YYYY-MM-DD HH:MM'.
func dueText(t time.Time) string { return t.In(lms.Seoul).Format("2006-01-02 15:04") }

// splitDue is a due text as the planner's date and time (” at midnight,
// which a page writes for a date alone).
func splitDue(at string) (date, clock string) {
	date, clock, _ = strings.Cut(at, " ")
	if clock == "00:00" {
		clock = ""
	}
	return date, clock
}

// recordDeadlines keeps the course's deadlines for the student to decide on.
// A new date for one already in the planner waits there as a date change.
func (l *LMS) recordDeadlines(ctx context.Context, course string, deadlines []lms.Deadline) error {
	now := l.now()
	for _, d := range deadlines {
		at := dueText(d.Due)
		var id, event int64
		var status, old string
		err := l.DB.QueryRowContext(ctx, `SELECT id, status, at, event_id FROM lms_items WHERE lms_course = ? AND kind = 'deadline' AND lms_id = ?`,
			course, d.ID).Scan(&id, &status, &old, &event)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if d.Due.Before(now) {
				continue // over already
			}
			if _, err := l.DB.ExecContext(ctx, `INSERT INTO lms_items (lms_course, kind, lms_id, title, view_url, at, deadline_kind, status, created_at)
				VALUES (?, 'deadline', ?, ?, ?, ?, ?, 'pending', ?)`, course, d.ID, d.Title, d.URL, at, d.Kind, now.UnixMilli()); err != nil {
				return err
			}
			continue
		case err != nil:
			return err
		}
		if at == old {
			continue
		}
		switch status {
		case "pending":
			_, err = l.DB.ExecContext(ctx, `UPDATE lms_items SET at = ?, title = ? WHERE id = ?`, at, d.Title, id)
		case "rejected":
			_, err = l.DB.ExecContext(ctx, `UPDATE lms_items SET at = ?, title = ?, status = 'pending' WHERE id = ?`, at, d.Title, id)
		case "accepted":
			date, clock := splitDue(at)
			_, err = l.User.ProposeEventDate(ctx, event, date, clock, "LMS")
			if errors.Is(err, store.ErrNotFound) {
				// The student deleted the event: the deadline asks again.
				_, err = l.DB.ExecContext(ctx, `UPDATE lms_items SET at = ?, status = 'pending', event_id = 0 WHERE id = ?`, at, id)
				break
			}
			if err == nil {
				_, err = l.DB.ExecContext(ctx, `UPDATE lms_items SET at = ? WHERE id = ?`, at, id)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (l *LMS) recordNotices(ctx context.Context, course string, notices []lms.Notice) error {
	now := l.now().UnixMilli()
	for _, n := range notices {
		at := ""
		if !n.Posted.IsZero() {
			at = dueText(n.Posted)
		}
		if _, err := l.DB.ExecContext(ctx, `INSERT INTO lms_items (lms_course, kind, lms_id, title, view_url, at, status, created_at)
			VALUES (?, 'notice', ?, ?, ?, ?, 'new', ?) ON CONFLICT DO NOTHING`, course, n.ID, n.Title, n.URL, at, now); err != nil {
			return err
		}
	}
	return nil
}

// takeCaptions downloads new caption tracks and makes each a transcript of
// the lecture PDF of its week, when there is exactly one; the others wait
// for the student to pick the PDF.
func (l *LMS) takeCaptions(ctx context.Context, client *lms.Client, course string, courseID int64, captions []lms.Caption) error {
	for _, c := range captions {
		var known int
		if err := l.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM lms_items WHERE lms_course = ? AND kind = 'caption' AND lms_id = ?`, course, c.ID).Scan(&known); err != nil {
			return err
		}
		if known > 0 {
			continue
		}
		d, err := client.Download(ctx, c.URL, study.MaxTranscriptBytes)
		if errors.Is(err, lms.ErrTooLarge) || errors.Is(err, lms.ErrBlocked) || lms.IsStatus(err, http.StatusForbidden, http.StatusNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		res, err := l.DB.ExecContext(ctx, `INSERT INTO lms_items (lms_course, kind, lms_id, title, url, week, status, data, created_at)
			VALUES (?, 'caption', ?, ?, ?, ?, 'pending', ?, ?)`, course, c.ID, c.Title, c.URL, c.Week, d.Data, l.now().UnixMilli())
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if c.Week == 0 {
			continue
		}
		var week []int64
		rows, err := l.DB.QueryContext(ctx, `SELECT material_id FROM lms_items WHERE lms_course = ? AND kind = 'file' AND status = 'imported' AND week = ?`, course, c.Week)
		if err != nil {
			return err
		}
		for rows.Next() {
			var m int64
			if err := rows.Scan(&m); err != nil {
				rows.Close()
				return err
			}
			week = append(week, m)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		var pdfs []int64
		for _, m := range week {
			if mat, _, err := l.User.MaterialFile(ctx, m); err == nil && mat.Kind == "pdf" && mat.CourseID == courseID {
				pdfs = append(pdfs, m)
			}
		}
		if len(pdfs) == 1 {
			if err := l.transcript(ctx, id, pdfs[0]); err != nil {
				var prob *study.Problem
				if !errors.As(err, &prob) {
					return err
				}
				log.Printf("desktop: lms: a caption: %s", prob.Code)
			}
		}
	}
	return nil
}

// transcript makes the waiting caption a transcript of the material.
func (l *LMS) transcript(ctx context.Context, item, material int64) error {
	var title string
	var data []byte
	err := l.DB.QueryRowContext(ctx, `SELECT title, data FROM lms_items WHERE id = ? AND kind = 'caption' AND status = 'pending'`, item).Scan(&title, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return &study.Problem{Status: http.StatusNotFound, Code: "not_found", Message: "No such caption."}
	}
	if err != nil {
		return err
	}
	name := title
	if path.Ext(name) == "" {
		name += ".vtt"
	}
	if _, err := l.Study.AddTranscript(ctx, l.User, material, name, bytes.NewReader(data)); err != nil {
		return err
	}
	_, err = l.DB.ExecContext(ctx, `UPDATE lms_items SET status = 'imported', material_id = ?, data = NULL WHERE id = ?`, material, item)
	return err
}

// decideDeadline adds a deadline to the planner (as an event of its course)
// or dismisses it.
func (l *LMS) decideDeadline(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "No such deadline.")
		return
	}
	var in struct {
		Accept bool `json:"accept"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request is not valid JSON.")
		return
	}
	ctx := r.Context()
	var title, at, kind string
	var courseID int64
	err = l.DB.QueryRowContext(ctx, `SELECT i.title, i.at, i.deadline_kind, c.course_id FROM lms_items i JOIN lms_courses c ON c.lms_id = i.lms_course
		WHERE i.id = ? AND i.kind = 'deadline' AND i.status = 'pending'`, id).Scan(&title, &at, &kind, &courseID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "No such deadline.")
		return
	}
	if err != nil {
		lmsInternal(w, "deadline", err)
		return
	}
	if !in.Accept {
		if _, err := l.DB.ExecContext(ctx, `UPDATE lms_items SET status = 'rejected' WHERE id = ?`, id); err != nil {
			lmsInternal(w, "deadline", err)
			return
		}
		l.status(w, r)
		return
	}
	if courseID <= 0 {
		writeError(w, http.StatusConflict, "lms_not_synced", "Sync the course first: it has no Mentora course yet.")
		return
	}
	event, err := l.addDeadline(ctx, courseID, title, at, kind)
	if err != nil {
		if !lmsProblem(w, err) {
			lmsInternal(w, "deadline", err)
		}
		return
	}
	if _, err := l.DB.ExecContext(ctx, `UPDATE lms_items SET status = 'accepted', event_id = ? WHERE id = ?`, event, id); err != nil {
		lmsInternal(w, "deadline", err)
		return
	}
	l.status(w, r)
}

// addDeadline puts a deadline in the course's events, or finds the event of
// that name it has already (from a syllabus); a different date of that one
// waits as a date change.
func (l *LMS) addDeadline(ctx context.Context, courseID int64, title, at, kind string) (int64, error) {
	date, clock := splitDue(at)
	events, err := l.User.Events(ctx, courseID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, &study.Problem{Status: http.StatusConflict, Code: "lms_not_synced", Message: "The course is gone; sync again."}
	}
	if err != nil {
		return 0, err
	}
	for _, e := range events {
		if e.Kind == kind && nameKey(e.Title) == nameKey(title) {
			if _, err := l.User.ProposeEventDate(ctx, e.ID, date, clock, "LMS"); err != nil {
				return 0, err
			}
			return e.ID, nil
		}
	}
	e, err := l.User.AddEvent(ctx, courseID, store.Event{Kind: kind, Title: cleanLine(title, 200), Date: date, Time: clock})
	if errors.Is(err, store.ErrNotFound) {
		return 0, &study.Problem{Status: http.StatusConflict, Code: "lms_not_synced", Message: "The course is gone; sync again."}
	}
	return e.ID, err
}

// attachCaption makes a waiting caption a transcript of the PDF the student
// picked.
func (l *LMS) attachCaption(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "No such caption.")
		return
	}
	var in struct {
		MaterialID int64 `json:"material_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request is not valid JSON.")
		return
	}
	if err := l.transcript(r.Context(), id, in.MaterialID); err != nil {
		if !lmsProblem(w, err) {
			lmsInternal(w, "caption", err)
		}
		return
	}
	l.status(w, r)
}

// runLearn lets the chosen model write a recipe, keeping each round, and
// reads the courses with it once it works.
func (l *LMS) runLearn(ctx context.Context, model func(agent.Input) agent.Input) error {
	c, err := l.connection(ctx)
	if err != nil {
		return err
	}
	s, err := l.session(c)
	if err != nil {
		return err
	}
	// A client of its own: GET only, no adapter's list requests.
	client, err := lms.NewClient(c.URL, s, lms.Options{Transport: l.Transport, Interval: l.Interval})
	if err != nil {
		return err
	}
	var st lms.LearnState
	if c.LearnState != "" {
		_ = json.Unmarshal([]byte(c.LearnState), &st)
	}
	learner := &lms.Learner{
		Get:   client,
		Base:  c.URL,
		Model: model,
		Save: func(st lms.LearnState) {
			l.setProgress(st.Rounds, lms.LearnRounds)
			raw, _ := json.Marshal(st)
			if _, err := l.DB.Exec(`UPDATE lms_connection SET learn_state = ? WHERE id = 1`, string(raw)); err != nil {
				log.Printf("desktop: lms: keep the learning state: %s", lmsCode(err))
			}
		},
	}
	l.setProgress(st.Rounds, lms.LearnRounds)
	recipe, trial, err := learner.Learn(ctx, &st)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(recipe)
	if err != nil {
		return err
	}
	if _, err := l.DB.ExecContext(ctx, `UPDATE lms_connection SET recipe = ?, kind = 'recipe', learn_state = '' WHERE id = 1`, string(raw)); err != nil {
		return err
	}
	l.mu.Lock()
	l.learned = &trial
	l.mu.Unlock()
	l.relabel("learn", "scan")
	return l.scan(ctx)
}

// Run syncs when one is due: soon after the app starts, when the last sync
// is older than half an hour, and then every interval the student set. It
// returns when ctx ends.
func (l *LMS) Run(ctx context.Context) {
	timer := time.NewTimer(lmsStartDelay)
	defer timer.Stop()
	first := true
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if err := l.syncIfDue(ctx, first); err != nil {
			log.Printf("desktop: lms: scheduled sync: %s", lmsCode(err))
		}
		first = false
		timer.Reset(lmsTick)
	}
}

func (l *LMS) syncIfDue(ctx context.Context, first bool) error {
	c, err := l.connection(ctx)
	if errors.Is(err, errNotConnected) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(c.Session) == 0 || c.Kind == "recipe" && c.Recipe == "" {
		return nil
	}
	var selected int
	if err := l.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM lms_courses WHERE selected = 1 AND listed = 1`).Scan(&selected); err != nil {
		return err
	}
	if selected == 0 {
		return nil
	}
	age := time.Duration(c.IntervalHours) * time.Hour
	if first {
		age = min(age, lmsStartAge)
	}
	if l.now().Sub(time.UnixMilli(c.SyncedAt)) < age {
		return nil
	}
	l.start("sync", l.sync)
	return nil
}
