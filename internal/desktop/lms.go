package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"harness/internal/agent"
	"harness/internal/lms"
	"harness/internal/study"
	"harness/internal/study/store"
)

// LMS connects the app to the student's school LMS and brings its files,
// deadlines, notices and lecture captions into Mentora.
//
// The student signs in in a window of the app that shows the school's own
// sign-in page (LoginWindow); the app never asks for a password. When a page
// there loads, the window hands over the cookies of the LMS's host, and once
// they open the LMS, they are kept sealed in the database under a key in the
// credential store. A Canvas access token, if the student gives one instead,
// is kept the same way.
//
// Known LMSs are read by an adapter (internal/lms). Another LMS, or one whose
// adapter no longer understands it, is read by a recipe that a model of the
// student's choosing writes once while it browses the LMS, only by GET and
// only on the LMS's host (lms.Learner); syncs replay it without a model.
//
// Files go into the linked Mentora course as materials (notes are the
// student's to start). A deadline waits for the student to add it to the
// planner; a new date for one already added waits as a date change, as a
// syllabus uploaded again does. A caption track becomes a transcript of the
// lecture PDF of its week. What was taken is remembered by the LMS's ids and
// the files' SHA-256, so nothing is taken twice.
//
// Nothing here is in the Drive copy, and nothing is logged but error codes.
type LMS struct {
	DB      *sql.DB
	Study   *study.Service
	User    *store.UserStore
	Secrets study.KeyVault
	// Window opens the sign-in window of the app.
	Window LoginWindow
	// Ctx bounds the work that outlives a request.
	Ctx context.Context
	// Transport and Interval are the LMS client's (tests); zero values are
	// the defaults.
	Transport http.RoundTripper
	Interval  time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	mu       sync.Mutex
	busy     string // "", "login", "scan", "sync" or "learn"
	done     int    // progress of the work: courses or rounds done
	total    int
	problem  string // code of the last failure; "" after a success
	learned  *lms.Trial
	cancel   context.CancelFunc
	cookies  []lms.Cookie // the newest the window handed over, not yet checked
	checking bool
	closed   bool // the window was closed during the sign-in
	wake     chan struct{}
}

// LoginWindow is the app's window for signing in to the LMS.
type LoginWindow interface {
	// Open shows the address in the sign-in window.
	Open(address string) error
	// Close closes it.
	Close()
}

// The LMS's tables. Only this device has them: they are not synced.
const lmsSchema = `
CREATE TABLE IF NOT EXISTS lms_connection (
    id             INTEGER PRIMARY KEY CHECK (id = 1),
    name           TEXT NOT NULL,             -- the school, as the student named it
    url            TEXT NOT NULL,             -- the LMS's address the student gave
    kind           TEXT NOT NULL CHECK (kind IN ('ilos', 'canvas', 'recipe')),
    recipe         TEXT NOT NULL DEFAULT '',  -- a learned recipe (JSON)
    session        BLOB,                      -- the sealed session; NULL when signed out
    interval_hours INTEGER NOT NULL DEFAULT 6,
    synced_at      INTEGER NOT NULL DEFAULT 0,
    learn_state    TEXT NOT NULL DEFAULT '',  -- a learning run that stopped part way (JSON)
    created_at     INTEGER NOT NULL
);
-- The LMS's courses. course_id is the Mentora course one fills: 0 to match
-- (by course number or name) or make one at the next sync, -1 to make a new
-- one. The rows stay after a disconnect, so connecting again finds the same
-- courses.
CREATE TABLE IF NOT EXISTS lms_courses (
    lms_id    TEXT PRIMARY KEY,
    name      TEXT NOT NULL,
    code      TEXT NOT NULL DEFAULT '',
    professor TEXT NOT NULL DEFAULT '',
    selected  INTEGER NOT NULL DEFAULT 0,
    course_id INTEGER NOT NULL DEFAULT 0,
    listed    INTEGER NOT NULL DEFAULT 1,  -- in the LMS's latest list
    position  INTEGER NOT NULL DEFAULT 0
);
-- What was found in the LMS, by its own ids. Files stay after a disconnect,
-- so nothing is taken twice.
--   file:     new, imported, duplicate, link (reason says why), failed (tried again)
--   read:     a post or module whose files were all listed
--   deadline: pending, accepted (event_id), rejected
--   notice:   new
--   caption:  pending (data holds it), imported
CREATE TABLE IF NOT EXISTS lms_items (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    lms_course    TEXT NOT NULL,
    kind          TEXT NOT NULL CHECK (kind IN ('file', 'read', 'deadline', 'notice', 'caption')),
    lms_id        TEXT NOT NULL,
    title         TEXT NOT NULL DEFAULT '',
    url           TEXT NOT NULL DEFAULT '',
    view_url      TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL,
    reason        TEXT NOT NULL DEFAULT '',
    at            TEXT NOT NULL DEFAULT '',  -- 'YYYY-MM-DD HH:MM': a deadline's due time, a notice's date
    deadline_kind TEXT NOT NULL DEFAULT '',
    week          INTEGER NOT NULL DEFAULT 0,
    sha256        TEXT NOT NULL DEFAULT '',
    material_id   INTEGER NOT NULL DEFAULT 0,
    event_id      INTEGER NOT NULL DEFAULT 0,
    data          BLOB,
    created_at    INTEGER NOT NULL,
    UNIQUE (lms_course, kind, lms_id)
);
CREATE INDEX IF NOT EXISTS lms_items_by_hash ON lms_items (sha256) WHERE sha256 != '';
`

// PrepareLMS creates the LMS's tables.
func PrepareLMS(db *sql.DB) error {
	if _, err := db.Exec(lmsSchema); err != nil {
		return fmt.Errorf("desktop: lms schema: %w", err)
	}
	return nil
}

// Limits of the LMS sync.
const (
	lmsMinInterval = 1
	lmsMaxInterval = 24 * 7
	// lmsFilesPerSync bounds the downloads of one sync; the rest come next time.
	lmsFilesPerSync = 100
	// lmsStartDelay is how long after the app starts it syncs (when due),
	// and lmsStartAge how old the last sync must be then.
	lmsStartDelay = 20 * time.Second
	lmsStartAge   = 30 * time.Minute
	lmsTick       = 10 * time.Minute
	// sessionKeyName is the key that seals the LMS session, in the
	// credential store.
	sessionKeyName = "lms_session_key"
)

func (l *LMS) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Routes are the app's endpoints for web.Desktop.Routes.
func (l *LMS) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/desktop/lms":                           l.status,
		"POST /api/desktop/lms/connect":                  l.connect,
		"POST /api/desktop/lms/login":                    l.login,
		"POST /api/desktop/lms/cancel":                   l.stop,
		"POST /api/desktop/lms/scan":                     l.scanNow,
		"PUT /api/desktop/lms/courses":                   l.saveCourses,
		"POST /api/desktop/lms/sync":                     l.syncNow,
		"POST /api/desktop/lms/learn":                    l.learn,
		"PUT /api/desktop/lms/settings":                  l.settings,
		"POST /api/desktop/lms/deadlines/{id}/decide":    l.decideDeadline,
		"POST /api/desktop/lms/captions/{id}/transcript": l.attachCaption,
		"POST /api/desktop/lms/disconnect":               l.disconnect,
	}
}

// connection is the row of lms_connection.
type connection struct {
	Name, URL, Kind, Recipe string
	Session                 []byte
	IntervalHours           int
	SyncedAt                int64
	LearnState              string
}

var errNotConnected = errors.New("desktop: no LMS is connected")

func (l *LMS) connection(ctx context.Context) (connection, error) {
	var c connection
	err := l.DB.QueryRowContext(ctx, `SELECT name, url, kind, recipe, session, interval_hours, synced_at, learn_state FROM lms_connection WHERE id = 1`).
		Scan(&c.Name, &c.URL, &c.Kind, &c.Recipe, &c.Session, &c.IntervalHours, &c.SyncedAt, &c.LearnState)
	if errors.Is(err, sql.ErrNoRows) {
		return c, errNotConnected
	}
	return c, err
}

// Status is what the settings screen shows.
type lmsStatus struct {
	Connected     bool   `json:"connected"`
	Name          string `json:"name,omitempty"`
	URL           string `json:"url,omitempty"`
	Kind          string `json:"kind,omitempty"`
	SignedIn      bool   `json:"signed_in"`
	Recipe        bool   `json:"recipe"`
	Busy          string `json:"busy"`
	Done          int    `json:"done"`
	Total         int    `json:"total"`
	Problem       string `json:"problem,omitempty"`
	IntervalHours int    `json:"interval_hours"`
	SyncedAt      int64  `json:"synced_at"`
	// Learning is a learning run that stopped part way, to be resumed.
	Learning *lmsLearning `json:"learning,omitempty"`
	// Learned is what a recipe just learned read when it was tried.
	Learned   *lms.Trial      `json:"learned,omitempty"`
	Courses   []lmsCourseView `json:"courses"`
	Deadlines []lmsItemView   `json:"deadlines"`
	Notices   []lmsItemView   `json:"notices"`
	Links     []lmsItemView   `json:"links"`
	Captions  []lmsItemView   `json:"captions"`
}

type lmsLearning struct {
	Rounds       int `json:"rounds"`
	Pages        int `json:"pages"`
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type lmsCourseView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Code      string `json:"code,omitempty"`
	Professor string `json:"professor,omitempty"`
	Selected  bool   `json:"selected"`
	// CourseID is the Mentora course: -1 a new one, 0 matched at the next
	// sync (Suggested is the match it would make, 0 a new course).
	CourseID  int64 `json:"course_id"`
	Suggested int64 `json:"suggested"`
	Files     int   `json:"files"`
	Imported  int   `json:"imported"`
}

type lmsItemView struct {
	ID       int64  `json:"id"`
	Course   string `json:"course"` // the LMS course's name
	Title    string `json:"title"`
	Kind     string `json:"kind,omitempty"`   // a deadline's
	At       string `json:"at,omitempty"`     // 'YYYY-MM-DD HH:MM'
	Reason   string `json:"reason,omitempty"` // why a file is only a link
	URL      string `json:"url,omitempty"`    // where a person opens it
	CourseID int64  `json:"course_id,omitempty"`
}

func (l *LMS) current(ctx context.Context) (lmsStatus, error) {
	st := lmsStatus{Courses: []lmsCourseView{}, Deadlines: []lmsItemView{}, Notices: []lmsItemView{}, Links: []lmsItemView{}, Captions: []lmsItemView{}}
	l.mu.Lock()
	st.Busy, st.Done, st.Total, st.Problem, st.Learned = l.busy, l.done, l.total, l.problem, l.learned
	l.mu.Unlock()
	c, err := l.connection(ctx)
	if errors.Is(err, errNotConnected) {
		st.IntervalHours = 6
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Connected, st.Name, st.URL, st.Kind = true, c.Name, c.URL, c.Kind
	st.SignedIn, st.Recipe = len(c.Session) > 0, c.Recipe != ""
	st.IntervalHours, st.SyncedAt = c.IntervalHours, c.SyncedAt
	if c.LearnState != "" {
		var ls lms.LearnState
		if json.Unmarshal([]byte(c.LearnState), &ls) == nil {
			st.Learning = &lmsLearning{Rounds: ls.Rounds, Pages: len(ls.Pages), InputTokens: ls.InputTokens, OutputTokens: ls.OutputTokens}
		}
	}
	courses, err := l.courses(ctx, false)
	if err != nil {
		return st, err
	}
	matcher, err := l.matcher(ctx)
	if err != nil {
		return st, err
	}
	names := map[string]string{}
	for _, lc := range courses {
		names[lc.ID] = lc.Name
		view := lmsCourseView{ID: lc.ID, Name: lc.Name, Code: lc.Code, Professor: lc.Professor, Selected: lc.Selected, CourseID: lc.CourseID}
		if lc.CourseID == 0 {
			view.Suggested = matcher.match(lc)
		}
		if err := l.DB.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE status = 'imported') FROM lms_items
			WHERE lms_course = ? AND kind = 'file' AND status != 'duplicate'`, lc.ID).Scan(&view.Files, &view.Imported); err != nil {
			return st, err
		}
		st.Courses = append(st.Courses, view)
	}
	items := func(where string, args ...any) ([]lmsItemView, error) {
		rows, err := l.DB.QueryContext(ctx, `SELECT i.id, i.lms_course, i.title, i.deadline_kind, i.at, i.reason, i.view_url, COALESCE(c.course_id, 0)
			FROM lms_items i JOIN lms_courses c ON c.lms_id = i.lms_course WHERE c.listed = 1 AND `+where, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []lmsItemView{}
		for rows.Next() {
			var v lmsItemView
			var course string
			if err := rows.Scan(&v.ID, &course, &v.Title, &v.Kind, &v.At, &v.Reason, &v.URL, &v.CourseID); err != nil {
				return nil, err
			}
			v.Course = names[course]
			out = append(out, v)
		}
		return out, rows.Err()
	}
	if st.Deadlines, err = items(`i.kind = 'deadline' AND i.status = 'pending' ORDER BY i.at, i.id`); err != nil {
		return st, err
	}
	if st.Notices, err = items(`i.kind = 'notice' AND c.selected = 1 ORDER BY i.at DESC, i.id DESC LIMIT 10`); err != nil {
		return st, err
	}
	if st.Links, err = items(`i.kind = 'file' AND i.status = 'link' AND c.selected = 1 ORDER BY i.id DESC LIMIT 50`); err != nil {
		return st, err
	}
	if st.Captions, err = items(`i.kind = 'caption' AND i.status = 'pending' ORDER BY i.id`); err != nil {
		return st, err
	}
	return st, nil
}

func (l *LMS) status(w http.ResponseWriter, r *http.Request) {
	st, err := l.current(r.Context())
	if err != nil {
		lmsInternal(w, "status", err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func lmsInternal(w http.ResponseWriter, what string, err error) {
	log.Printf("desktop: lms %s: %s", what, lmsCode(err))
	writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
}

// lmsCode is a failure as a code for the screen and the log. It never holds
// an address, a cookie or anything a page said.
func lmsCode(err error) string {
	var p *study.Problem
	var stop *agent.StopError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &p):
		return p.Code
	case errors.Is(err, lms.ErrSession):
		return "lms_signed_out"
	case errors.Is(err, lms.ErrBroken):
		return "lms_changed"
	case errors.Is(err, lms.ErrBlocked):
		return "lms_blocked"
	case errors.Is(err, lms.ErrNoRecipe):
		return "lms_no_recipe"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case lms.IsStatus(err, http.StatusTooManyRequests, http.StatusServiceUnavailable):
		return "lms_busy"
	case errors.As(err, &stop):
		code, _ := agent.Describe(err)
		return code
	}
	if code, _ := agent.Describe(err); code != "internal" {
		return code
	}
	var status *lms.StatusError
	if errors.As(err, &status) {
		return "lms_status_" + strconv.Itoa(status.Status)
	}
	if strings.HasPrefix(err.Error(), "lms: ") {
		return "lms_unreachable"
	}
	return "internal"
}

func lmsProblem(w http.ResponseWriter, err error) bool {
	var p *study.Problem
	if errors.As(err, &p) {
		writeError(w, p.Status, p.Code, p.Message)
		return true
	}
	return false
}

// start runs work in the background as the busy operation op; one at a time.
func (l *LMS) start(op string, work func(ctx context.Context) error) bool {
	l.mu.Lock()
	if l.busy != "" {
		l.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(l.Ctx)
	l.busy, l.done, l.total, l.problem, l.cancel = op, 0, 0, "", cancel
	if op != "scan" {
		l.learned = nil
	}
	l.mu.Unlock()
	go func() {
		defer cancel()
		err := work(ctx)
		l.mu.Lock()
		current := l.busy // the work may have gone on to a next step
		l.mu.Unlock()
		l.finish(current, err)
	}()
	return true
}

// finish ends the busy operation. A session the LMS ended is forgotten, so
// the screen asks for a sign-in and no sync tries it again.
func (l *LMS) finish(op string, err error) {
	if errors.Is(err, lms.ErrSession) {
		if _, dbErr := l.DB.Exec(`UPDATE lms_connection SET session = NULL WHERE id = 1`); dbErr != nil {
			log.Printf("desktop: lms: forget the session: %s", lmsCode(dbErr))
		}
	}
	code := lmsCode(err)
	if code != "" && code != "canceled" {
		log.Printf("desktop: lms %s: %s", op, code)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.busy == op {
		l.busy, l.cancel = "", nil
	}
	if code != "canceled" {
		l.problem = code
	}
}

// relabel says the busy work went on to the next step.
func (l *LMS) relabel(from, to string) {
	l.mu.Lock()
	if l.busy == from {
		l.busy = to
	}
	l.mu.Unlock()
}

func (l *LMS) setProgress(done, total int) {
	l.mu.Lock()
	l.done, l.total = done, total
	l.mu.Unlock()
}

func (l *LMS) busyError(w http.ResponseWriter) {
	writeError(w, http.StatusConflict, "lms_busy_here", "The LMS connection is busy with another task.")
}

// stop cancels the running work: a sign-in, a read or a learning run.
func (l *LMS) stop(w http.ResponseWriter, r *http.Request) {
	l.cancelWork()
	l.status(w, r)
}

// cancelWork stops the running work; a sign-in closes its window.
func (l *LMS) cancelWork() {
	l.mu.Lock()
	cancel, login := l.cancel, l.busy == "login"
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if login {
		l.Window.Close()
		l.finish("login", context.Canceled)
	}
}

type connectRequest struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Kind  string `json:"kind"`  // "", "ilos", "canvas" or "other"
	Token string `json:"token"` // a Canvas access token, instead of signing in
}

// connect remembers the school's LMS and starts the sign-in.
func (l *LMS) connect(w http.ResponseWriter, r *http.Request) {
	var in connectRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request is not valid JSON.")
		return
	}
	base, err := lms.ParseBase(in.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "lms_invalid_url", "The LMS's address must be an http(s) address.")
		return
	}
	name := cleanLine(in.Name, 100)
	if name == "" {
		name = base.Hostname()
	}
	kind := in.Kind
	switch kind {
	case "":
		kind = l.detect(r.Context(), base.String())
	case "other":
		kind = "recipe"
	case "ilos", "canvas":
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "Unknown kind of LMS.")
		return
	}
	token := ""
	if in.Token != "" {
		var ok bool
		if token, ok = lms.CanvasToken(in.Token); !ok || kind != "canvas" {
			writeError(w, http.StatusBadRequest, "lms_invalid_token", "An access token is for Canvas and has no spaces.")
			return
		}
	}
	if _, err := l.connection(r.Context()); err == nil {
		writeError(w, http.StatusConflict, "lms_connected", "An LMS is connected already. Disconnect it first.")
		return
	} else if !errors.Is(err, errNotConnected) {
		lmsInternal(w, "connect", err)
		return
	}
	if _, err := l.DB.ExecContext(r.Context(), `INSERT INTO lms_connection (id, name, url, kind, created_at) VALUES (1, ?, ?, ?, ?)`,
		name, base.String(), kind, l.now().UnixMilli()); err != nil {
		lmsInternal(w, "connect", err)
		return
	}
	if token != "" {
		if !l.start("login", func(ctx context.Context) error {
			if err := l.signIn(ctx, lms.Session{Token: token}); err != nil {
				return err
			}
			l.relabel("login", "scan")
			return l.scan(ctx)
		}) {
			l.busyError(w)
			return
		}
	} else if err := l.openLogin(r.Context()); err != nil {
		if !lmsProblem(w, err) {
			lmsInternal(w, "login", err)
		}
		return
	}
	l.status(w, r)
}

// detect tells the kind of LMS from its address, or from its start page
// read without a session.
func (l *LMS) detect(ctx context.Context, base string) string {
	u, _ := lms.ParseBase(base)
	if lms.IsILOS(u) {
		return "ilos"
	}
	c, err := lms.NewClient(base, lms.Session{}, lms.Options{Transport: l.Transport, Interval: l.Interval})
	if err != nil {
		return "recipe"
	}
	p, err := c.Get(ctx, base)
	if err != nil {
		return "recipe"
	}
	if lms.IsILOS(p.URL) || strings.Contains(string(p.Body), "/ilos/") {
		return "ilos"
	}
	lower := strings.ToLower(string(p.Body))
	if strings.Contains(lower, "instructure") || strings.Contains(lower, "canvas") && strings.Contains(lower, "/login/") {
		return "canvas"
	}
	return "recipe"
}

// cleanLine is s without control characters, trimmed, at most limit runes.
func cleanLine(s string, limit int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit])
	}
	return s
}

// login opens the sign-in window again (the session ended).
func (l *LMS) login(w http.ResponseWriter, r *http.Request) {
	if err := l.openLogin(r.Context()); err != nil {
		if !lmsProblem(w, err) {
			lmsInternal(w, "login", err)
		}
		return
	}
	l.status(w, r)
}

func (l *LMS) scanNow(w http.ResponseWriter, r *http.Request) {
	if !l.ready(w, r) {
		return
	}
	if !l.start("scan", l.scan) {
		l.busyError(w)
		return
	}
	l.status(w, r)
}

func (l *LMS) syncNow(w http.ResponseWriter, r *http.Request) {
	if !l.ready(w, r) {
		return
	}
	if !l.start("sync", l.sync) {
		l.busyError(w)
		return
	}
	l.status(w, r)
}

// ready refuses work without a signed-in connection.
func (l *LMS) ready(w http.ResponseWriter, r *http.Request) bool {
	c, err := l.connection(r.Context())
	switch {
	case errors.Is(err, errNotConnected):
		writeError(w, http.StatusConflict, "lms_not_connected", "Connect an LMS first.")
		return false
	case err != nil:
		lmsInternal(w, "connection", err)
		return false
	case len(c.Session) == 0:
		writeError(w, http.StatusConflict, "lms_signed_out", "Sign in to the LMS first.")
		return false
	case c.Kind == "recipe" && c.Recipe == "":
		writeError(w, http.StatusConflict, "lms_no_recipe", "This LMS needs a recipe: let an AI learn how to read it first.")
		return false
	}
	return true
}

type courseChoice struct {
	ID       string `json:"id"`
	Selected bool   `json:"selected"`
	CourseID int64  `json:"course_id"`
}

// saveCourses saves which courses are synced, and into which Mentora course.
func (l *LMS) saveCourses(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Courses []courseChoice `json:"courses"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request is not valid JSON.")
		return
	}
	ctx := r.Context()
	for _, c := range in.Courses {
		if c.CourseID > 0 {
			if _, err := l.User.Course(ctx, c.CourseID); err != nil {
				writeError(w, http.StatusBadRequest, "not_found", "No such course.")
				return
			}
		} else if c.CourseID < -1 {
			writeError(w, http.StatusBadRequest, "invalid_request", "Unknown course link.")
			return
		}
	}
	tx, err := l.DB.BeginTx(ctx, nil)
	if err != nil {
		lmsInternal(w, "courses", err)
		return
	}
	defer tx.Rollback()
	for _, c := range in.Courses {
		if _, err := tx.ExecContext(ctx, `UPDATE lms_courses SET selected = ?, course_id = ? WHERE lms_id = ?`, c.Selected, c.CourseID, c.ID); err != nil {
			lmsInternal(w, "courses", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		lmsInternal(w, "courses", err)
		return
	}
	l.status(w, r)
}

// settings sets how often the LMS is read.
func (l *LMS) settings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IntervalHours int `json:"interval_hours"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request is not valid JSON.")
		return
	}
	if in.IntervalHours < lmsMinInterval || in.IntervalHours > lmsMaxInterval {
		writeError(w, http.StatusBadRequest, "lms_invalid_interval", "The interval is 1 to 168 hours.")
		return
	}
	res, err := l.DB.ExecContext(r.Context(), `UPDATE lms_connection SET interval_hours = ? WHERE id = 1`, in.IntervalHours)
	if err != nil {
		lmsInternal(w, "settings", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusConflict, "lms_not_connected", "Connect an LMS first.")
		return
	}
	l.status(w, r)
}

// learn starts a learning run with the model the student chose. A run that
// stopped part way resumes.
func (l *LMS) learn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider string `json:"provider"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request is not valid JSON.")
		return
	}
	c, err := l.connection(r.Context())
	switch {
	case errors.Is(err, errNotConnected):
		writeError(w, http.StatusConflict, "lms_not_connected", "Connect an LMS first.")
		return
	case err != nil:
		lmsInternal(w, "learn", err)
		return
	case len(c.Session) == 0:
		writeError(w, http.StatusConflict, "lms_signed_out", "Sign in to the LMS first.")
		return
	}
	model, err := l.Study.AgentModel(r.Context(), l.User, in.Provider)
	if err != nil {
		if !lmsProblem(w, err) {
			lmsInternal(w, "learn", err)
		}
		return
	}
	if !l.start("learn", func(ctx context.Context) error { return l.runLearn(ctx, model) }) {
		l.busyError(w)
		return
	}
	l.status(w, r)
}

// disconnect forgets the session, the recipe and the connection, and what
// was waiting for the student (deadlines, notices, captions). What was
// taken stays in Mentora, and the record of it stays, so connecting again
// takes nothing twice.
func (l *LMS) disconnect(w http.ResponseWriter, r *http.Request) {
	l.cancelWork()
	ctx := r.Context()
	tx, err := l.DB.BeginTx(ctx, nil)
	if err != nil {
		lmsInternal(w, "disconnect", err)
		return
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM lms_connection`,
		`DELETE FROM lms_items WHERE kind IN ('notice', 'caption') OR kind = 'deadline' AND status != 'accepted'`,
		`UPDATE lms_courses SET listed = 0`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			lmsInternal(w, "disconnect", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		lmsInternal(w, "disconnect", err)
		return
	}
	if err := l.Secrets.Delete(sessionKeyName); err != nil {
		// The sealed session is gone with the row; the key alone opens nothing.
		log.Printf("desktop: lms: delete the session key: %s", lmsCode(err))
	}
	l.mu.Lock()
	l.problem, l.learned, l.cookies = "", nil, nil
	l.mu.Unlock()
	l.status(w, r)
}
