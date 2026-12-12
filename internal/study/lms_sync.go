package study

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"harness/internal/llm"
	"harness/internal/lms"
	"harness/internal/semester"
	"harness/internal/study/store"
)

// LMSStatus is what the settings screen shows of the connection.
type LMSStatus struct {
	Available bool   `json:"available"`
	Connected bool   `json:"connected"`
	Name      string `json:"name,omitempty"`
	URL       string `json:"url,omitempty"`
	Kind      string `json:"kind,omitempty"`
	SignedIn  bool   `json:"signed_in"`
	AutoLogin bool   `json:"auto_login"`
	Recipe    bool   `json:"recipe"`
	Busy      string `json:"busy"` // "", "scan", "sync" or "learn"
	Done      int    `json:"done"`
	Total     int    `json:"total"`
	Problem   string `json:"problem,omitempty"`
	// SyncWeekday is -1 for every day, else 0 (Sunday) to 6; SyncTime is
	// "HH:MM" in TimeZone.
	SyncWeekday int    `json:"sync_weekday"`
	SyncTime    string `json:"sync_time"`
	TimeZone    string `json:"time_zone"`
	SyncedAt    int64  `json:"synced_at"`
	// NextSyncAt is when the server syncs by itself next (Unix ms); 0 when
	// it will not (signed out, no recipe, no course chosen).
	NextSyncAt int64 `json:"next_sync_at"`
	// Learning is a learning run that stopped part way, to be resumed.
	Learning *LMSLearning `json:"learning,omitempty"`
	// Learned is what a recipe just learned read when it was tried.
	Learned   *lms.Trial      `json:"learned,omitempty"`
	Courses   []LMSCourseView `json:"courses"`
	Deadlines []LMSItemView   `json:"deadlines"`
	Notices   []LMSItemView   `json:"notices"`
	Links     []LMSItemView   `json:"links"`
	Captions  []LMSItemView   `json:"captions"`
}

type LMSLearning struct {
	Rounds       int `json:"rounds"`
	Pages        int `json:"pages"`
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type LMSCourseView struct {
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
	// Problem is why the course's last read failed (a code), shown beside
	// it; the other courses go on.
	Problem string `json:"problem,omitempty"`
}

type LMSItemView struct {
	ID       int64  `json:"id"`
	Course   string `json:"course"` // the LMS course's name
	Title    string `json:"title"`
	Kind     string `json:"kind,omitempty"`   // a deadline's
	At       string `json:"at,omitempty"`     // 'YYYY-MM-DD HH:MM'
	Reason   string `json:"reason,omitempty"` // why a file is only a link
	URL      string `json:"url,omitempty"`    // where a person opens it
	CourseID int64  `json:"course_id,omitempty"`
}

// LMSStatusOf returns the user's connection as the screen shows it.
func (s *Service) LMSStatusOf(ctx context.Context, us *store.UserStore) (LMSStatus, error) {
	def := defaultLMSSchedule()
	st := LMSStatus{Available: s.Box != nil, SyncWeekday: def.Weekday, SyncTime: dayClock(def.Minute), TimeZone: def.Zone,
		Courses: []LMSCourseView{}, Deadlines: []LMSItemView{}, Notices: []LMSItemView{}, Links: []LMSItemView{}, Captions: []LMSItemView{}}
	// The job first: a job that ends after the connection was read would
	// leave the outcome of the run before it on a status that is not busy.
	job, busy, err := s.lmsRunning(ctx, us)
	if err != nil {
		return st, err
	}
	c, err := us.LMSConnection(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Connected, st.Name, st.URL, st.Kind = true, c.Name, c.URL, c.Kind
	st.SignedIn, st.AutoLogin, st.Recipe = len(c.Session) > 0, len(c.Account) > 0, c.Recipe != ""
	st.SyncWeekday, st.SyncTime, st.TimeZone = c.Schedule.Weekday, dayClock(c.Schedule.Minute), c.Schedule.Zone
	st.SyncedAt, st.Problem = c.SyncedAt, c.Problem
	if st.SignedIn && (c.Kind != "recipe" || c.Recipe != "") {
		chosen, err := us.HasLMSCourseChosen(ctx)
		if err != nil {
			return st, err
		}
		if chosen {
			st.NextSyncAt = lmsNextSync(c.Schedule, lmsOffset(us.UserID()), lmsSince(c.SyncedAt, c.CreatedAt), time.Now()).UnixMilli()
		}
	}
	if st.Problem == "canceled" {
		st.Problem = ""
	}
	if busy {
		st.Busy, st.Done, st.Total = strings.TrimPrefix(job.Kind, "lms_"), c.Done, c.Total
		st.Problem = ""
	}
	if c.LearnState != "" {
		var ls lms.LearnState
		if json.Unmarshal([]byte(c.LearnState), &ls) == nil {
			st.Learning = &LMSLearning{Rounds: ls.Rounds, Pages: len(ls.Pages), InputTokens: ls.InputTokens, OutputTokens: ls.OutputTokens}
		}
	}
	if c.Learned != "" {
		var t lms.Trial
		if json.Unmarshal([]byte(c.Learned), &t) == nil {
			st.Learned = &t
		}
	}
	courses, err := us.LMSCourses(ctx, false)
	if err != nil {
		return st, err
	}
	matcher, err := newCourseMatcher(ctx, us)
	if err != nil {
		return st, err
	}
	names := map[string]string{}
	for _, lc := range courses {
		names[lc.ID] = lc.Name
		view := LMSCourseView{ID: lc.ID, Name: lc.Name, Code: lc.Code, Professor: lc.Professor, Selected: lc.Selected, CourseID: lc.CourseID,
			Problem: lc.Problem}
		if lc.CourseID == 0 {
			view.Suggested = matcher.match(lc)
		}
		if view.Files, view.Imported, err = us.LMSFileCounts(ctx, lc.ID); err != nil {
			return st, err
		}
		st.Courses = append(st.Courses, view)
	}
	for what, into := range map[string]*[]LMSItemView{"deadlines": &st.Deadlines, "notices": &st.Notices, "links": &st.Links, "captions": &st.Captions} {
		items, err := us.LMSItems(ctx, what)
		if err != nil {
			return st, err
		}
		for _, it := range items {
			*into = append(*into, LMSItemView{ID: it.ID, Course: names[it.Course], Title: it.Title, Kind: it.DeadlineKind, At: it.At,
				Reason: it.Reason, URL: webLink(it.ViewURL), CourseID: max(it.CourseID, 0)})
		}
	}
	return st, nil
}

// webLink is an address a page an LMS served may be linked to from Mentora:
// http(s) only, so a javascript: or data: address a page wrote is dropped.
func webLink(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return u.String()
}

// progress keeps how far a job got, for the screen.
func progress(ctx context.Context, us *store.UserStore, done, total int) {
	if err := us.SetLMSProgress(ctx, done, total); err != nil && ctx.Err() == nil {
		log.Printf("study: lms: keep the progress: %s", LMSCode(err))
	}
}

// lmsScan reads the LMS's course list and what each course holds, so the
// student can pick the courses to sync by their files.
func (s *Service) lmsScan(ctx context.Context, us *store.UserStore, _ lmsJob) error {
	r, err := s.lmsReader(ctx, us, true)
	if err != nil {
		return err
	}
	list, err := r.adapter.Courses(ctx)
	if err != nil {
		return err
	}
	rows := make([]store.LMSCourse, len(list))
	for i, c := range list {
		rows[i] = store.LMSCourse{ID: c.ID, Name: c.Name, Code: c.Code, Professor: c.Professor}
	}
	if err := us.ListLMSCourses(ctx, rows); err != nil {
		return err
	}
	runLog := lmsLogOf(ctx)
	runLog.line(ctx, "", "courses", len(list), "")
	var first error
	for i, c := range list {
		progress(ctx, us, i, len(list))
		read, err := us.LMSReadKeys(ctx, c.ID)
		if err != nil {
			return err
		}
		runLog.line(ctx, c.Name, "course", 0, "")
		content, err := r.adapter.Content(ctx, c, func(k string) bool { return read[k] })
		logContent(ctx, runLog, c.Name, content)
		if err != nil {
			runLog.line(ctx, c.Name, "course_failed", 0, LMSCode(err))
		}
		if err := lmsCourseOutcome(ctx, us, c.ID, err); err != nil {
			if lmsStops(ctx, err) {
				return err
			}
			first = cmp.Or(first, err)
			continue
		}
		if err := recordLMSFiles(ctx, us, c.ID, content); err != nil {
			return err
		}
		// A notice's text is read once: it is kept now and read for exams
		// at the course's sync.
		if err := recordLMSNotices(ctx, us, c.ID, content.Notices); err != nil {
			return err
		}
	}
	progress(ctx, us, len(list), len(list))
	return first
}

// recordLMSNotices keeps the course's notices with what was read of their text.
func recordLMSNotices(ctx context.Context, us *store.UserStore, course string, notices []lms.Notice) error {
	for _, n := range notices {
		at := ""
		if !n.Posted.IsZero() {
			at = dueText(n.Posted)
		}
		if err := us.AddLMSNotice(ctx, course, store.LMSItem{LMSID: n.ID, Title: n.Title, ViewURL: n.URL, At: at, Body: n.Body}); err != nil {
			return err
		}
	}
	return nil
}

// logContent writes what a read of a course found to the run's log.
func logContent(ctx context.Context, l *lmsLog, course string, content lms.Content) {
	for _, st := range content.Steps {
		l.line(ctx, course, st.What, st.N, "")
	}
	l.line(ctx, course, "files_found", len(content.Files), "")
	if len(content.Deadlines) > 0 {
		l.line(ctx, course, "deadlines_found", len(content.Deadlines), "")
	}
	if len(content.Videos) > 0 {
		l.line(ctx, course, "videos", len(content.Videos), "")
	}
}

// lmsCourseOutcome keeps how the read of one course went, beside the
// course: the failure's code, or none. A failure that ends the whole read
// (lmsStops) is not the course's and is kept on the connection only. It
// returns err.
func lmsCourseOutcome(ctx context.Context, us *store.UserStore, course string, err error) error {
	if err != nil && lmsStops(ctx, err) {
		return err
	}
	if dbErr := us.SetLMSCourseProblem(ctx, course, LMSCode(err)); dbErr != nil {
		return dbErr
	}
	return err
}

// lmsStops says whether a failure ends a read of the LMS; any other leaves
// the one course for next time and goes on with the rest.
func lmsStops(ctx context.Context, err error) bool {
	var p *Problem
	return ctx.Err() != nil || errors.Is(err, lms.ErrSession) || errors.As(err, &p) && (p.Code == "storage_full" || p.Code == "limit_reached")
}

// recordLMSFiles keeps the files found and the containers read.
func recordLMSFiles(ctx context.Context, us *store.UserStore, course string, content lms.Content) error {
	for _, f := range content.Files {
		if err := us.AddLMSFile(ctx, course, store.LMSItem{LMSID: f.ID, Title: f.Name, URL: f.URL, ViewURL: f.ViewURL, Week: f.Week}); err != nil {
			return err
		}
	}
	for _, k := range content.Read {
		if err := us.AddLMSRead(ctx, course, k); err != nil {
			return err
		}
	}
	return nil
}

// lmsSync reads the chosen courses and takes what is new.
func (s *Service) lmsSync(ctx context.Context, us *store.UserStore, _ lmsJob) error {
	// Marked at the start: a sync that fails waits for the next scheduled
	// time like the rest, so the school's server is not asked again every
	// few minutes.
	if err := us.SetLMS(ctx, "synced_at", time.Now().UnixMilli()); errors.Is(err, store.ErrNotFound) {
		return errLMSNotConnected
	} else if err != nil {
		return err
	}
	r, err := s.lmsReader(ctx, us, true)
	if err != nil {
		return err
	}
	courses, err := us.LMSCourses(ctx, true)
	if err != nil {
		return err
	}
	budget := lmsFilesPerSync
	runLog := lmsLogOf(ctx)
	runLog.line(ctx, "", "courses", len(courses), "")
	var first error
	// One course after another: an LMS session has one current course
	// (ILOS), and a course's files are downloaded before the next is entered.
	for i, c := range courses {
		progress(ctx, us, i, len(courses))
		runLog.line(ctx, c.Name, "course", 0, "")
		err := s.syncLMSCourse(ctx, us, r, c, &budget)
		if err != nil {
			runLog.line(ctx, c.Name, "course_failed", 0, LMSCode(err))
		}
		if err := lmsCourseOutcome(ctx, us, c.ID, err); err != nil {
			if lmsStops(ctx, err) {
				return err
			}
			first = cmp.Or(first, err)
		}
	}
	progress(ctx, us, len(courses), len(courses))
	return first
}

// syncLMSCourse reads one course and takes what is new.
func (s *Service) syncLMSCourse(ctx context.Context, us *store.UserStore, r *lmsReader, c store.LMSCourse, budget *int) error {
	courseID, err := s.linkLMSCourse(ctx, us, c)
	if err != nil {
		return err
	}
	read, err := us.LMSReadKeys(ctx, c.ID)
	if err != nil {
		return err
	}
	runLog := lmsLogOf(ctx)
	content, err := r.adapter.Content(ctx, lms.Course{ID: c.ID, Name: c.Name, Code: c.Code, Professor: c.Professor}, func(k string) bool { return read[k] })
	logContent(ctx, runLog, c.Name, content)
	if err != nil {
		return err
	}
	if term, ok := lmsTerm(c, content); ok {
		if err := us.SetCourseTerm(ctx, courseID, term, store.TermByLMS); err != nil {
			return err
		}
	}
	if err := recordLMSFiles(ctx, us, c.ID, content); err != nil {
		return err
	}
	var tally lmsTally
	err = s.importLMSFiles(ctx, us, r.client, c.ID, courseID, budget, &tally)
	tally.log(ctx, runLog, c.Name)
	if err != nil {
		return err
	}
	added, err := recordLMSDeadlines(ctx, us, c.ID, content.Deadlines)
	if err != nil {
		return err
	}
	if len(content.Deadlines) > 0 {
		runLog.line(ctx, c.Name, "deadlines_new", added, "")
	}
	// The new files of an assignment or a notice the course has as an event
	// go with it; those taken before are proposed by "자동 정리".
	if n, err := attachTaskFiles(ctx, us, courseID, func(f store.TaskFile) bool { return tally.materials[f.MaterialID] }); err != nil {
		return err
	} else if n > 0 {
		runLog.line(ctx, c.Name, "task_files", n, "")
	}
	if content.Syllabus != "" {
		outcome, err := s.takeLMSSyllabus(ctx, us, r, c.ID, courseID, content.Syllabus, read)
		if err != nil {
			return err
		}
		runLog.line(ctx, c.Name, "syllabus", 0, outcome)
	}
	if err := recordLMSNotices(ctx, us, c.ID, content.Notices); err != nil {
		return err
	}
	for _, v := range content.Videos {
		if err := us.AddLMSVideo(ctx, c.ID, store.LMSItem{LMSID: v.ID, Title: v.Title, Week: v.Week}); err != nil {
			return err
		}
	}
	if err := s.takeLMSCaptions(ctx, us, r.client, c.ID, courseID, content.Captions); err != nil {
		return err
	}
	zone, err := time.LoadLocation(r.conn.Schedule.Zone)
	if err != nil {
		zone = lms.Seoul
	}
	return s.readNoticeExams(ctx, us, zone, c, courseID)
}

// lmsTerm is the semester of an LMS course: as its classroom says it, else
// as its name or its syllabus writes it.
func lmsTerm(c store.LMSCourse, content lms.Content) (semester.Term, bool) {
	if content.Term.Valid() {
		return content.Term, true
	}
	if t, ok := semester.Find(c.Name); ok {
		return t, true
	}
	return semester.Find(content.Syllabus)
}

// courseMatcher pairs LMS courses with Mentora courses: the same course
// number first (as the timetable import keeps it), else the same name.
type courseMatcher struct {
	byCode map[string]int64
	byName map[string]int64
	taken  map[int64]bool
}

func newCourseMatcher(ctx context.Context, us *store.UserStore) (*courseMatcher, error) {
	m := &courseMatcher{byCode: map[string]int64{}, byName: map[string]int64{}, taken: map[int64]bool{}}
	courses, err := us.Courses(ctx)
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
	coded, err := us.CodedCourses(ctx)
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
	linked, err := us.LinkedCourseIDs(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range linked {
		m.taken[id] = true
	}
	return m, nil
}

// match returns the Mentora course of an LMS course, 0 for a new one.
func (m *courseMatcher) match(c store.LMSCourse) int64 {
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

// linkLMSCourse returns the Mentora course an LMS course fills, matching or
// making it on its first sync.
func (s *Service) linkLMSCourse(ctx context.Context, us *store.UserStore, c store.LMSCourse) (int64, error) {
	if c.CourseID > 0 {
		if _, err := us.Course(ctx, c.CourseID); err == nil {
			return c.CourseID, nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return 0, err
		}
		c.CourseID = 0 // the course was deleted: match again
	}
	var id int64
	if c.CourseID == 0 {
		m, err := newCourseMatcher(ctx, us)
		if err != nil {
			return 0, err
		}
		id = m.match(c)
	}
	if id == 0 {
		created, err := s.CreateCourse(ctx, us, c.Name, 0, nil)
		if err != nil {
			return 0, err
		}
		id = created.ID
	}
	return id, us.LinkLMSCourse(ctx, c.ID, id)
}

// lmsTally counts what became of a course's files in a sync, for its log.
type lmsTally struct {
	taken, duplicate, waiting int
	links                     map[string]int // by reason
	// materials are the materials the files taken or found again are.
	materials map[int64]bool
}

func (t *lmsTally) link(reason string) {
	if t.links == nil {
		t.links = map[string]int{}
	}
	t.links[reason]++
}

func (t *lmsTally) log(ctx context.Context, l *lmsLog, course string) {
	if t.taken > 0 {
		l.line(ctx, course, "files_taken", t.taken, "")
	}
	if t.duplicate > 0 {
		l.line(ctx, course, "files_duplicate", t.duplicate, "")
	}
	for _, reason := range slices.Sorted(maps.Keys(t.links)) {
		l.line(ctx, course, "files_link", t.links[reason], reason)
	}
	if t.waiting > 0 {
		l.line(ctx, course, "files_waiting", t.waiting, "")
	}
}

// takeLMSSyllabus hands a course's syllabus, read from the LMS, to the
// syllabus import: it is kept as an upload of the course and read with the
// student's model into a proposal the student checks (an existing syllabus
// is not overwritten; its changed dates wait as changes). A syllabus is
// taken once per content; it returns what happened as a code for the log:
// "same" (taken before), "queued", "no_key" (no model to read it; tried
// again next time), "busy" (too many jobs; next time).
func (s *Service) takeLMSSyllabus(ctx context.Context, us *store.UserStore, r *lmsReader, course string, courseID int64, text string, read map[string]bool) (string, error) {
	sum := sha256.Sum256([]byte(text))
	key := "syllabus:" + hex.EncodeToString(sum[:8])
	if read[key] {
		return "same", nil
	}
	provider, err := s.keyProvider(ctx, us)
	if err != nil {
		return "", err
	}
	if provider == "" {
		return "no_key", nil
	}
	im, err := us.AddImport(ctx, courseID, store.Import{Name: "학교 LMS 강의계획서.txt", Kind: "text", Text: text, Tokens: llm.EstimateTokens(text)})
	if err != nil {
		return "", storeError(err)
	}
	zone, err := time.LoadLocation(r.conn.Schedule.Zone)
	if err != nil {
		zone = lms.Seoul
	}
	if _, err := s.StartExtract(ctx, us, courseID, im.ID, provider, time.Now().In(zone).Format("2006-01-02")); err != nil {
		// The syllabus waits for the next sync; the course's files do not.
		var p *Problem
		if errors.As(err, &p) {
			if p.Code == "too_many_jobs" {
				return "busy", nil
			}
			return p.Code, nil
		}
		return "", err
	}
	return "queued", us.AddLMSRead(ctx, course, key)
}

// unsupportedLMSFile are kinds of file a material cannot be; they stay links
// and are not downloaded.
var unsupportedLMSFile = map[string]bool{
	".doc": true, ".docx": true, ".xls": true, ".xlsx": true,
	".zip": true, ".rar": true, ".7z": true, ".alz": true, ".egg": true, ".mp4": true, ".mov": true, ".avi": true, ".mkv": true,
	".mp3": true, ".wav": true, ".m4a": true, ".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".exe": true, ".ipynb": true,
}

// importLMSFiles takes the course's files not taken yet, while the budget
// lasts, counting what became of them in tally.
func (s *Service) importLMSFiles(ctx context.Context, us *store.UserStore, client *lms.Client, course string, courseID int64, budget *int, tally *lmsTally) error {
	todo, err := us.PendingLMSFiles(ctx, course)
	if err != nil {
		return err
	}
	for i, p := range todo {
		set := func(status, reason, sum string, material int64) error {
			switch status {
			case "imported":
				tally.taken++
			case "duplicate":
				tally.duplicate++
			case "link":
				tally.link(reason)
			}
			if material > 0 {
				if tally.materials == nil {
					tally.materials = map[int64]bool{}
				}
				tally.materials[material] = true
			}
			return us.SetLMSFile(ctx, p.ID, status, reason, sum, material)
		}
		if p.URL == "" {
			if err := set("link", "view_only", "", 0); err != nil {
				return err
			}
			continue
		}
		if ext := strings.ToLower(path.Ext(p.Title)); unsupportedLMSFile[ext] || ext == ".ppt" {
			reason := "unsupported"
			if ext == ".ppt" {
				reason = errOldPPT.Code
			}
			if err := set("link", reason, "", 0); err != nil {
				return err
			}
			continue
		}
		if *budget <= 0 {
			tally.waiting = len(todo) - i
			return nil
		}
		*budget--
		d, err := client.Download(ctx, p.URL, MaxUploadBytes)
		switch {
		case errors.Is(err, lms.ErrTooLarge):
			if err := set("link", "too_large", "", 0); err != nil {
				return err
			}
			continue
		case errors.Is(err, lms.ErrBlocked) || errors.Is(err, lms.ErrPrivate) || lms.IsStatus(err, http.StatusForbidden, http.StatusNotFound, http.StatusGone):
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
		if same, err := us.LMSMaterialByHash(ctx, hash, courseID); err == nil {
			if err := set("duplicate", "", hash, same); err != nil {
				return err
			}
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		name := p.Title
		if path.Ext(name) == "" && path.Ext(d.Name) != "" {
			name += path.Ext(d.Name)
		}
		m, err := s.AddMaterial(ctx, us, courseID, name, bytes.NewReader(d.Data))
		var prob *Problem
		switch {
		case err == nil:
			if err := set("imported", "", hash, m.ID); err != nil {
				return err
			}
			// A file of a week of the LMS goes in that week of the course.
			if p.Week >= 1 && p.Week <= 30 {
				if err := us.AddWeekMaterial(ctx, courseID, p.Week, m.ID); err != nil {
					return err
				}
			}
		case errors.As(err, &prob) && (prob.Code == "storage_full" || prob.Code == "limit_reached" || prob.Code == "not_found"):
			_ = set("failed", prob.Code, "", 0)
			return err
		case errors.As(err, &prob):
			// Not a material (a scan without text, a type Mentora does not
			// read): it stays a link to the LMS.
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

// splitDue is a due text as the planner's date and time ("" at midnight,
// which a page writes for a date alone).
func splitDue(at string) (date, clock string) {
	date, clock, _ = strings.Cut(at, " ")
	if clock == "00:00" {
		clock = ""
	}
	return date, clock
}

// recordLMSDeadlines keeps the course's deadlines for the student to decide
// on, and returns how many are new. A new date for one already in the
// planner waits there as a date change.
func recordLMSDeadlines(ctx context.Context, us *store.UserStore, course string, deadlines []lms.Deadline) (int, error) {
	now := time.Now()
	added := 0
	for _, d := range deadlines {
		at := dueText(d.Due)
		it, err := us.LMSDeadline(ctx, course, d.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			if d.Due.Before(now) {
				continue // over already
			}
			if err := us.AddLMSDeadline(ctx, course, store.LMSItem{LMSID: d.ID, Title: d.Title, ViewURL: d.URL, At: at, DeadlineKind: d.Kind, State: d.State}); err != nil {
				return added, err
			}
			added++
			continue
		case err != nil:
			return added, err
		}
		if err := us.SetLMSDeadlineState(ctx, course, d.ID, d.State); err != nil {
			return added, err
		}
		if at == it.At {
			continue
		}
		switch it.Status {
		case "pending":
			err = us.SetLMSDeadline(ctx, it.ID, at, d.Title, "pending", 0)
		case "rejected":
			err = us.SetLMSDeadline(ctx, it.ID, at, d.Title, "pending", 0)
		case "accepted":
			date, clock := splitDue(at)
			_, err = us.ProposeEventDate(ctx, it.EventID, date, clock, "LMS")
			if errors.Is(err, store.ErrNotFound) {
				// The student deleted the event: the deadline asks again.
				err = us.SetLMSDeadline(ctx, it.ID, at, "", "pending", 0)
				break
			}
			if err == nil {
				err = us.SetLMSDeadline(ctx, it.ID, at, "", "accepted", it.EventID)
			}
		}
		if err != nil {
			return added, err
		}
	}
	return added, nil
}

// takeLMSCaptions downloads new caption tracks and makes each a transcript
// of the lecture PDF (or HWP document) of its week, when there is exactly
// one; the others wait for the student to pick it.
func (s *Service) takeLMSCaptions(ctx context.Context, us *store.UserStore, client *lms.Client, course string, courseID int64, captions []lms.Caption) error {
	for _, c := range captions {
		if known, err := us.HasLMSCaption(ctx, course, c.ID); err != nil {
			return err
		} else if known {
			continue
		}
		d, err := client.Download(ctx, c.URL, MaxTranscriptBytes)
		if errors.Is(err, lms.ErrTooLarge) || errors.Is(err, lms.ErrBlocked) || errors.Is(err, lms.ErrPrivate) || lms.IsStatus(err, http.StatusForbidden, http.StatusNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		id, err := us.AddLMSCaption(ctx, course, store.LMSItem{LMSID: c.ID, Title: c.Title, URL: c.URL, Week: c.Week, Data: d.Data})
		if err != nil {
			return err
		}
		if c.Week == 0 {
			continue
		}
		week, err := us.LMSWeekMaterials(ctx, course, c.Week)
		if err != nil {
			return err
		}
		var pdfs []int64
		for _, m := range week {
			if mat, _, err := us.MaterialFile(ctx, m); err == nil && mat.Pages > 0 && mat.CourseID == courseID {
				pdfs = append(pdfs, m)
			}
		}
		if len(pdfs) == 1 {
			// The note of its week, unless its words clearly cover others
			// (a note handed out in an earlier week still being taught).
			if err := s.AttachLMSCaption(ctx, us, id, pdfs[0], true); err != nil {
				var prob *Problem
				if !errors.As(err, &prob) {
					return err
				}
				log.Printf("study: lms: a caption: %s", prob.Code)
			}
		}
	}
	return nil
}

// AttachLMSCaption makes a waiting caption a transcript of the material:
// chosen by the student, or with auto the note of its week that the
// caption's words may replace with the notes they cover.
func (s *Service) AttachLMSCaption(ctx context.Context, us *store.UserStore, item, material int64, auto bool) error {
	it, err := us.PendingLMSCaption(ctx, item)
	if errors.Is(err, store.ErrNotFound) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	name := it.Title
	if path.Ext(name) == "" {
		name += ".vtt"
	}
	meta := TranscriptMeta{MaterialsBy: "user", Week: it.Week}
	if auto {
		meta.MaterialsBy = ""
	}
	if _, err := s.AddTranscript(ctx, us, []int64{material}, name, bytes.NewReader(it.Data), meta); err != nil {
		return err
	}
	return us.TookLMSCaption(ctx, item, material)
}

// DecideLMSDeadline adds a deadline to the planner (as an event of its
// course) or dismisses it.
func (s *Service) DecideLMSDeadline(ctx context.Context, us *store.UserStore, id int64, accept bool) error {
	it, err := us.PendingLMSDeadline(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if !accept {
		return us.SetLMSDeadline(ctx, id, it.At, "", "rejected", 0)
	}
	if it.CourseID <= 0 {
		return problem(http.StatusConflict, "lms_not_synced", "Sync the course first: it has no Mentora course yet.")
	}
	event, err := addLMSDeadline(ctx, us, it.CourseID, it.Title, it.At, it.DeadlineKind)
	if err != nil {
		return err
	}
	if err := us.SetLMSDeadline(ctx, id, it.At, "", "accepted", event); err != nil {
		return err
	}
	_, err = attachTaskFiles(ctx, us, it.CourseID, func(f store.TaskFile) bool { return f.EventID == event })
	return err
}

// attachTaskFiles puts the course's materials the LMS posted with one of its
// events (an assignment's attachments, an applied notice's files) with that
// event, those keep says, unless the student placed them by hand. It
// returns how many it put.
func attachTaskFiles(ctx context.Context, us *store.UserStore, courseID int64, keep func(store.TaskFile) bool) (int, error) {
	files, err := us.TaskFiles(ctx, courseID)
	if err != nil {
		return 0, err
	}
	var chosen []store.TaskFile
	for _, f := range files {
		if keep(f) {
			chosen = append(chosen, f)
		}
	}
	if len(chosen) == 0 {
		return 0, nil
	}
	return us.AttachTaskFiles(ctx, chosen)
}

// addLMSDeadline puts a deadline in the course's events, or finds the event
// of that name it has already (from a syllabus); a different date of that
// one waits as a date change.
func addLMSDeadline(ctx context.Context, us *store.UserStore, courseID int64, title, at, kind string) (int64, error) {
	date, clock := splitDue(at)
	gone := problem(http.StatusConflict, "lms_not_synced", "The course is gone; sync again.")
	events, err := us.Events(ctx, courseID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, gone
	}
	if err != nil {
		return 0, err
	}
	for _, e := range events {
		if e.Kind == kind && nameKey(e.Title) == nameKey(title) {
			if _, err := us.ProposeEventDate(ctx, e.ID, date, clock, "LMS"); err != nil {
				return 0, err
			}
			return e.ID, nil
		}
	}
	e, err := us.AddEvent(ctx, courseID, store.Event{Kind: kind, Title: cleanLine(title, 200), Date: date, Time: clock})
	if errors.Is(err, store.ErrNotFound) {
		return 0, gone
	}
	return e.ID, err
}

// lmsLearn lets the student's model write a recipe, keeping each round, and
// reads the courses with it once it works.
func (s *Service) lmsLearn(ctx context.Context, us *store.UserStore, job lmsJob) error {
	r, err := s.lmsReader(ctx, us, false)
	if err != nil {
		return err
	}
	model, err := s.AgentModel(ctx, us, job.Provider)
	if err != nil {
		return err
	}
	// A client of its own: GET only, no adapter's list requests.
	sess := lms.Session{}
	if err := openJSON(r.box, r.conn.Session, lmsContext("session", us.UserID()), &sess); err != nil {
		return lms.ErrSession
	}
	client, err := lms.NewClient(r.conn.URL, sess, s.LMS.Client)
	if err != nil {
		return err
	}
	var st lms.LearnState
	if r.conn.LearnState != "" {
		_ = json.Unmarshal([]byte(r.conn.LearnState), &st)
	}
	learner := &lms.Learner{
		Get:   client,
		Base:  r.conn.URL,
		Model: model,
		Save: func(st lms.LearnState) {
			progress(ctx, us, st.Rounds, lms.LearnRounds)
			raw, _ := json.Marshal(st)
			if err := us.SetLMS(context.WithoutCancel(ctx), "learn_state", string(raw)); err != nil {
				log.Printf("study: lms: keep the learning state: %s", LMSCode(err))
			}
		},
	}
	progress(ctx, us, st.Rounds, lms.LearnRounds)
	recipe, trial, err := learner.Learn(ctx, &st)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(recipe)
	if err != nil {
		return err
	}
	if err := us.SetLMSRecipe(ctx, string(raw)); err != nil {
		return err
	}
	learned, _ := json.Marshal(trial)
	if err := us.SetLMS(ctx, "learned", string(learned)); err != nil {
		return err
	}
	return s.lmsScan(ctx, us, job)
}
