package desktop

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/agent"
	"harness/internal/extract/pdftest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/lms"
	"harness/internal/lms/lmstest"
	"harness/internal/study/store"
)

type fakeWindow struct {
	mu     sync.Mutex
	opened []string
	closed int
}

func (w *fakeWindow) Open(address string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.opened = append(w.opened, address)
	return nil
}

func (w *fakeWindow) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed++
}

func (w *fakeWindow) state() ([]string, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.opened...), w.closed
}

// The LMS's clock in these tests: before every deadline of the stand-ins.
var lmsNow = time.Date(2026, 4, 1, 9, 0, 0, 0, lms.Seoul)

func newLMS(t *testing.T, d *device, transport http.RoundTripper) (*LMS, *fakeWindow, *memVault) {
	t.Helper()
	if err := PrepareLMS(d.db); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w := &fakeWindow{}
	v := newVault()
	l := &LMS{DB: d.db, Study: d.svc, User: d.us, Secrets: v, Window: w, Ctx: ctx, Transport: transport, Interval: -1,
		Now: func() time.Time { return lmsNow }}
	return l, w, v
}

func lmsCall(t *testing.T, l *LMS, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, h := range l.Routes() {
		mux.HandleFunc(pattern, h)
	}
	var b bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&b).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, path, &b))
	return rec
}

// settleLMS waits until no work runs and returns the status.
func settleLMS(t *testing.T, l *LMS) lmsStatus {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		st, err := l.current(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if st.Busy == "" {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("still busy: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func courseView(t *testing.T, st lmsStatus, name string) lmsCourseView {
	t.Helper()
	for _, c := range st.Courses {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no course %q in %+v", name, st.Courses)
	return lmsCourseView{}
}

func materialNames(t *testing.T, d *device, course int64) []string {
	t.Helper()
	ms, err := d.us.Materials(context.Background(), course)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range ms {
		out = append(out, m.Name)
	}
	slices.Sort(out)
	return out
}

func ilosCourses(extraPost bool, due string) ([]lmstest.ILOSCourse, []lmstest.ILOSTodo) {
	posts := []lmstest.ILOSPost{{ID: "8723729", Title: "1주차 강의자료", Files: []lmstest.ILOSFile{
		{Seq: "11", Name: "1주차 정리.txt", Data: longText("스택과 큐: 먼저 들어간 것이 나중에 나온다.")},
		{Seq: "12", Name: "1주차 슬라이드.pptx", Data: []byte("pk")},
		{Seq: "13", Name: "교재 미리보기", PreviewOnly: true},
	}}}
	if extraPost {
		// The same file posted again under another name.
		posts = append(posts, lmstest.ILOSPost{ID: "8723800", Title: "재공지", Files: []lmstest.ILOSFile{
			{Seq: "21", Name: "1주차 정리(재업로드).txt", Data: longText("스택과 큐: 먼저 들어간 것이 나중에 나온다.")},
			{Seq: "22", Name: "2주차.txt", Data: longText("트리와 그래프")},
		}})
	}
	return []lmstest.ILOSCourse{
		{KJ: "A20263109829011001", Name: "자료구조", Code: "109829-01", Professor: "김교수", Posts: posts,
			Notices: []lmstest.ILOSPost{{ID: "9618277", Title: "중간고사 안내", Date: "2026-04-15"}}},
		{KJ: "A20263100001022002", Name: "운영체제", Code: "100001-02", Posts: []lmstest.ILOSPost{
			{ID: "9000001", Title: "OS 1주차", Files: []lmstest.ILOSFile{{Seq: "31", Name: "process.txt", Data: longText("프로세스와 스레드")}}},
		}},
	}, []lmstest.ILOSTodo{
		{KJ: "A20263109829011001", Seq: "501", Category: "report", Title: "과제 1", Due: due},
		{KJ: "A20263109829011001", Seq: "502", Category: "test", Title: "중간고사", Due: "2026-04-25 10:00"},
		{KJ: "A20263109829011001", Seq: "499", Category: "report", Title: "지난 과제", Due: "2026-03-20 23:59"},
	}
}

func TestLMSSignInSyncAndDisconnect(t *testing.T) {
	d := newDevice(t, "pc")
	ctx := context.Background()
	// A course from the timetable, with its course number written its own way.
	if _, err := d.us.ApplyTimetable(ctx, []store.TimetableCourse{{Name: "자료구조(이론)", Code: "109829 01"}}); err != nil {
		t.Fatal(err)
	}
	existing, err := d.us.Courses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site := lmstest.NewILOS(ilosCourses(false, "2026.04.20 오후 11:59"))
	defer site.Close()
	l, window, vault := newLMS(t, d, nil)

	rec := lmsCall(t, l, "POST", "/api/desktop/lms/connect", connectRequest{Name: "서울과기대", URL: site.URL + "/ilos/main/main_form.acl"})
	if rec.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	if opened, _ := window.state(); !slices.Equal(opened, []string{site.URL + "/ilos/main/main_form.acl"}) {
		t.Fatalf("the sign-in window opened %q", opened)
	}

	// The window hands over cookies as pages load: first those of the sign-in
	// page, then those of the signed-in LMS (in the app's line format).
	name, value := site.Cookie()
	line := func(cookies []lms.Cookie) string {
		raw, _ := json.Marshal(cookies)
		return appCookies + hex.EncodeToString(raw) + "\n"
	}
	in := line([]lms.Cookie{{Name: name, Value: "before-sign-in"}}) +
		strings.Repeat("x", maxAppLine+10) + "\n" + // a line too long is skipped
		line([]lms.Cookie{{Name: name, Value: value, Domain: "127.0.0.1", Path: "/"}, {Name: "ads", Value: "x", Domain: "ads.example"}})
	if err := ReadApp(strings.NewReader(in), l); err != nil {
		t.Fatal(err)
	}
	st := settleLMS(t, l)
	if !st.SignedIn || st.Problem != "" || st.Kind != "ilos" {
		t.Fatalf("after the sign-in: %+v", st)
	}
	if _, closed := window.state(); closed != 1 {
		t.Errorf("the window was closed %d times", closed)
	}
	if _, err := vault.Get(sessionKeyName); err != nil {
		t.Errorf("no sealing key in the credential store: %v", err)
	}
	var sealed []byte
	if err := d.db.QueryRow(`SELECT session FROM lms_connection`).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte(value)) {
		t.Errorf("the session is not sealed: %q", sealed)
	}

	// The sign-in was followed by a scan: the courses and their files.
	ds, osc := courseView(t, st, "자료구조"), courseView(t, st, "운영체제")
	if ds.Files != 3 || ds.Suggested != existing[0].ID || osc.Files != 1 || osc.Suggested != 0 {
		t.Fatalf("courses after the scan: %+v", st.Courses)
	}

	rec = lmsCall(t, l, "PUT", "/api/desktop/lms/courses", map[string]any{"courses": []courseChoice{
		{ID: ds.ID, Selected: true}, {ID: osc.ID, Selected: true, CourseID: -1},
	}})
	if rec.Code != http.StatusOK {
		t.Fatalf("courses: %d %s", rec.Code, rec.Body)
	}
	site.Reset()
	if rec := lmsCall(t, l, "POST", "/api/desktop/lms/sync", nil); rec.Code != http.StatusOK {
		t.Fatalf("sync: %d %s", rec.Code, rec.Body)
	}
	st = settleLMS(t, l)
	if st.Problem != "" || st.SyncedAt == 0 {
		t.Fatalf("after the sync: %+v", st)
	}
	if got := materialNames(t, d, existing[0].ID); !slices.Equal(got, []string{"1주차 정리.txt"}) {
		t.Errorf("materials of the matched course = %q", got)
	}
	ds, osc = courseView(t, st, "자료구조"), courseView(t, st, "운영체제")
	if ds.CourseID != existing[0].ID || osc.CourseID <= 0 || osc.CourseID == existing[0].ID {
		t.Fatalf("links: %+v %+v", ds, osc)
	}
	if got := materialNames(t, d, osc.CourseID); !slices.Equal(got, []string{"process.txt"}) {
		t.Errorf("materials of the new course = %q", got)
	}
	var reasons []string
	for _, link := range st.Links {
		reasons = append(reasons, link.Title+":"+link.Reason)
	}
	slices.Sort(reasons)
	if !slices.Equal(reasons, []string{"1주차 슬라이드.pptx:unsupported", "교재 미리보기:view_only"}) {
		t.Errorf("links = %q", reasons)
	}
	// The scan read the posts already: the sync only downloaded.
	if n := site.Count("POST", "/ilos/cls/st/board/open_material_view_pop.acl"); n != 0 {
		t.Errorf("the sync opened %d posts the scan had read", n)
	}
	if n := site.Count("GET", "/ilos/co/efile_download.acl"); n != 2 {
		t.Errorf("%d downloads, want 2 (the pptx is not downloaded)", n)
	}
	var titles []string
	for _, dl := range st.Deadlines {
		titles = append(titles, dl.Title+"@"+dl.At)
	}
	if !slices.Equal(titles, []string{"과제 1@2026-04-20 23:59", "중간고사@2026-04-25 10:00"}) {
		t.Errorf("deadlines waiting = %q (a past one is left out)", titles)
	}
	if len(st.Notices) != 1 || st.Notices[0].Title != "중간고사 안내" {
		t.Errorf("notices = %+v", st.Notices)
	}
	events, _ := d.us.Events(ctx, existing[0].ID)
	if len(events) != 0 {
		t.Errorf("deadlines went into the planner before the student agreed: %+v", events)
	}

	// The student adds one deadline and dismisses the other.
	for _, dl := range st.Deadlines {
		rec := lmsCall(t, l, "POST", "/api/desktop/lms/deadlines/"+strconv.FormatInt(dl.ID, 10)+"/decide", map[string]bool{"accept": dl.Title == "과제 1"})
		if rec.Code != http.StatusOK {
			t.Fatalf("decide: %d %s", rec.Code, rec.Body)
		}
	}
	events, _ = d.us.Events(ctx, existing[0].ID)
	if len(events) != 1 || events[0].Title != "과제 1" || events[0].Kind != "assignment" || events[0].Date != "2026-04-20" || events[0].Time != "23:59" {
		t.Fatalf("events = %+v", events)
	}

	// Next sync: the same file again under another name, a new file, and
	// the deadline moved.
	site.SetCourses(ilosCourses(true, "2026-04-22 18:00"))
	site.Reset()
	lmsCall(t, l, "POST", "/api/desktop/lms/sync", nil)
	st = settleLMS(t, l)
	if st.Problem != "" {
		t.Fatalf("second sync: %+v", st)
	}
	if got := materialNames(t, d, existing[0].ID); !slices.Equal(got, []string{"1주차 정리.txt", "2주차.txt"}) {
		t.Errorf("materials after the second sync = %q", got)
	}
	if n := site.Count("POST", "/ilos/cls/st/board/open_material_view_pop.acl"); n != 1 {
		t.Errorf("the second sync opened %d posts, want only the new one", n)
	}
	if len(st.Deadlines) != 0 {
		t.Errorf("deadlines asked again: %+v", st.Deadlines)
	}
	changes, err := d.us.Changes(ctx, existing[0].ID)
	if err != nil || len(changes) != 1 || changes[0].NewDate != "2026-04-22" || changes[0].NewTime != "18:00" || changes[0].OldDate != "2026-04-20" {
		t.Errorf("date changes = %+v, %v", changes, err)
	}
	events, _ = d.us.Events(ctx, existing[0].ID)
	if events[0].Date != "2026-04-20" {
		t.Errorf("the event moved before the student accepted: %+v", events[0])
	}

	// A third sync takes nothing.
	site.Reset()
	lmsCall(t, l, "POST", "/api/desktop/lms/sync", nil)
	settleLMS(t, l)
	if n := site.Count("GET", "/ilos/co/efile_download.acl"); n != 0 {
		t.Errorf("a sync with nothing new downloaded %d files", n)
	}

	// Scheduled syncs: not while the last is recent, then after the interval.
	site.Reset()
	if err := l.syncIfDue(ctx, false); err != nil {
		t.Fatal(err)
	}
	settleLMS(t, l)
	if len(site.Requests()) != 0 {
		t.Errorf("a sync ran though one just ran: %q", site.Requests())
	}
	l.Now = func() time.Time { return lmsNow.Add(7 * time.Hour) }
	if err := l.syncIfDue(ctx, false); err != nil {
		t.Fatal(err)
	}
	settleLMS(t, l)
	if len(site.Requests()) == 0 {
		t.Errorf("no sync after the interval")
	}

	// The LMS ends the session: the app forgets it and asks for a sign-in.
	site.Session = "renewed"
	lmsCall(t, l, "POST", "/api/desktop/lms/sync", nil)
	st = settleLMS(t, l)
	if st.SignedIn || st.Problem != "lms_signed_out" {
		t.Errorf("after the session ended: %+v", st)
	}

	// Disconnecting forgets the session and the connection; what was taken stays.
	if rec := lmsCall(t, l, "POST", "/api/desktop/lms/disconnect", nil); rec.Code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", rec.Code, rec.Body)
	}
	st = settleLMS(t, l)
	if st.Connected || len(st.Courses) != 0 {
		t.Errorf("after disconnecting: %+v", st)
	}
	if _, err := vault.Get(sessionKeyName); err == nil {
		t.Errorf("the sealing key is still in the credential store")
	}
	if got := materialNames(t, d, existing[0].ID); len(got) != 2 {
		t.Errorf("materials after disconnecting = %q", got)
	}
	for _, r := range site.Requests() {
		if strings.Contains(r, "logout") || strings.Contains(r, "online_view") {
			t.Errorf("the LMS got %q", r)
		}
	}
}

func TestLMSLearnsARecipeForAnUnknownLMS(t *testing.T) {
	d := newDevice(t, "pc")
	ctx := context.Background()
	site := lmstest.NewSchool([]lmstest.SchoolCourse{
		{ID: 12, Name: "자료구조", Posts: []lmstest.SchoolPost{
			{ID: 901, Title: "1주차", Files: []lmstest.SchoolFile{{ID: 5001, Name: "intro.txt", Data: longText("stacks and queues")}}},
		}, Events: []lmstest.SchoolEvent{{ID: 77, Name: "과제 1", Date: "2026-04-20 23:59"}}},
	})
	defer site.Close()
	recipe := `{
  "courses": {"url": "/my", "format": "html", "select": {"tag": "a", "class": "course", "attr": "href", "pattern": "id=(?P<id>\\d+)"}, "fields": {"id": "group:id", "name": "text"}},
  "files": {"url": "/course/view.php?id={course}", "format": "html", "select": {"tag": "a", "class": "post", "attr": "href", "pattern": "id=(?P<id>\\d+)"},
    "fields": {"id": "group:id", "page": "link"},
    "then": {"format": "html", "select": {"tag": "a", "class": "file"}, "fields": {"id": "attr:data-id", "name": "text", "url": "link"}}},
  "deadlines": {"url": "/calendar/upcoming?course={course}", "format": "html", "select": {"tag": "div", "class": "event"}, "fields": {"id": "attr:data-event-id", "title": "child:name", "due": "child:date"}}
}`
	provider := fake.New(
		fake.Calls(fake.Call("1", agent.SubmitTool, map[string]any{"fetch": []string{"https://evil.example/steal", "/logout", "/course/view.php?id=12"}})),
		fake.Calls(fake.Call("2", agent.SubmitTool, map[string]any{"recipe": recipe})),
	)
	d.svc.NewProvider = func(name, key string) (llm.Provider, error) { return provider, nil }
	if _, err := d.svc.SaveKey(ctx, d.us, "anthropic", "", "sk-test-0123456789abcdefghij"); err != nil {
		t.Fatal(err)
	}
	l, _, _ := newLMS(t, d, nil)

	if rec := lmsCall(t, l, "POST", "/api/desktop/lms/connect", connectRequest{URL: site.URL + "/my", Kind: "other"}); rec.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	l.Cookies([]lms.Cookie{{Name: "sid", Value: site.Session}})
	st := settleLMS(t, l)
	if !st.SignedIn || st.Kind != "recipe" || st.Recipe || len(st.Courses) != 0 {
		t.Fatalf("after the sign-in: %+v", st)
	}
	if rec := lmsCall(t, l, "POST", "/api/desktop/lms/sync", nil); rec.Code != http.StatusConflict {
		t.Errorf("a sync without a recipe: %d", rec.Code)
	}
	if rec := lmsCall(t, l, "POST", "/api/desktop/lms/learn", map[string]string{"provider": "anthropic"}); rec.Code != http.StatusOK {
		t.Fatalf("learn: %d %s", rec.Code, rec.Body)
	}
	st = settleLMS(t, l)
	if st.Problem != "" || !st.Recipe || st.Learned == nil || st.Learned.Courses != 1 || st.Learning != nil {
		t.Fatalf("after learning: %+v", st)
	}
	course := courseView(t, st, "자료구조")
	if course.Files != 1 {
		t.Errorf("the recipe's scan found %d files", course.Files)
	}
	lmsCall(t, l, "PUT", "/api/desktop/lms/courses", map[string]any{"courses": []courseChoice{{ID: course.ID, Selected: true}}})
	lmsCall(t, l, "POST", "/api/desktop/lms/sync", nil)
	st = settleLMS(t, l)
	course = courseView(t, st, "자료구조")
	if st.Problem != "" || course.Imported != 1 || len(st.Deadlines) != 1 {
		t.Fatalf("after the sync: %+v", st)
	}
	if got := materialNames(t, d, course.CourseID); !slices.Equal(got, []string{"intro.txt"}) {
		t.Errorf("materials = %q", got)
	}
	if n := len(provider.Requests()); n != 2 {
		t.Errorf("the model was called %d times; the sync must not call it", n)
	}
	for _, r := range site.Requests() {
		if !strings.HasPrefix(r, "GET ") || strings.Contains(r, "logout") {
			t.Errorf("the LMS got %q", r)
		}
	}
}

func TestLMSCanvasWithAToken(t *testing.T) {
	d := newDevice(t, "pc")
	site := lmstest.NewCanvas([]lmstest.CanvasCourse{{ID: 101, Name: "Linear Algebra", Code: "MATH201",
		Files: []lmstest.CanvasFile{{ID: 1, Name: "week1.txt", Data: longText("vectors and matrices")}}}})
	defer site.Close()
	l, window, _ := newLMS(t, d, site.Client().Transport)
	rec := lmsCall(t, l, "POST", "/api/desktop/lms/connect", connectRequest{URL: site.URL, Kind: "canvas", Token: site.Token})
	if rec.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	st := settleLMS(t, l)
	if opened, _ := window.state(); len(opened) != 0 || !st.SignedIn || len(st.Courses) != 1 || st.Courses[0].Files != 1 {
		t.Fatalf("after connecting with a token: %+v (window %q)", st, opened)
	}
	lmsCall(t, l, "PUT", "/api/desktop/lms/courses", map[string]any{"courses": []courseChoice{{ID: "101", Selected: true}}})
	lmsCall(t, l, "POST", "/api/desktop/lms/sync", nil)
	st = settleLMS(t, l)
	if st.Problem != "" || st.Courses[0].Imported != 1 {
		t.Fatalf("after the sync: %+v", st)
	}
	if rec := lmsCall(t, l, "POST", "/api/desktop/lms/connect", connectRequest{URL: site.URL, Kind: "canvas"}); rec.Code != http.StatusConflict {
		t.Errorf("a second connection: %d", rec.Code)
	}
}

// longText is a text file with enough letters to be a material.
func longText(s string) []byte { return []byte(strings.Repeat(s+"\n", 6)) }

func TestLMSCaptionsBecomeTranscripts(t *testing.T) {
	d := newDevice(t, "pc")
	ctx := context.Background()
	vtt := func(s string) []byte {
		return []byte("WEBVTT\n\n00:00:01.000 --> 00:00:09.000\n" + s + "\n\n00:00:10.000 --> 00:00:19.000\n" + s + " 다시 정리합니다.\n")
	}
	site := lmstest.NewSchool([]lmstest.SchoolCourse{{ID: 12, Name: "자료구조",
		Posts: []lmstest.SchoolPost{
			{ID: 901, Title: "1주차", Week: 1, Files: []lmstest.SchoolFile{{ID: 5001, Name: "week1.pdf", Data: pdftest.Text("Stacks\nA stack is last in, first out. Push and pop work at the top.")}}},
			{ID: 902, Title: "2주차", Week: 2, Files: []lmstest.SchoolFile{{ID: 5002, Name: "week2.pdf", Data: pdftest.Text("Queues\nA queue is first in, first out. Enqueue at the back.")}}},
		},
		Captions: []lmstest.SchoolCaption{
			{ID: 1, Title: "1주차 강의", Week: 1, Data: vtt("Today a stack: last in, first out, push and pop at the top.")},
			{ID: 2, Title: "보충 강의", Week: 0, Data: vtt("A queue is first in, first out; enqueue at the back.")},
		},
	}})
	defer site.Close()
	l, _, _ := newLMS(t, d, nil)
	if rec := lmsCall(t, l, "POST", "/api/desktop/lms/connect", connectRequest{URL: site.URL + "/my", Kind: "other"}); rec.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	recipe := `{
  "courses": {"url": "/my", "format": "html", "select": {"tag": "a", "class": "course", "attr": "href", "pattern": "id=(?P<id>\\d+)"}, "fields": {"id": "group:id", "name": "text"}},
  "files": {"url": "/course/view.php?id={course}", "format": "html", "select": {"tag": "a", "class": "post", "attr": "href", "pattern": "id=(?P<id>\\d+)"},
    "fields": {"id": "group:id", "page": "link", "week": "attr:data-week"},
    "then": {"format": "html", "select": {"tag": "a", "class": "file"}, "fields": {"id": "attr:data-id", "name": "text", "url": "link"}}},
  "captions": {"url": "/course/captions?course={course}", "format": "html", "select": {"tag": "a", "class": "caption"}, "fields": {"id": "attr:data-id", "title": "text", "url": "link", "week": "attr:data-week"}}
}`
	if _, err := d.db.Exec(`UPDATE lms_connection SET recipe = ?`, recipe); err != nil {
		t.Fatal(err)
	}
	l.Cookies([]lms.Cookie{{Name: "sid", Value: site.Session}})
	st := settleLMS(t, l)
	course := courseView(t, st, "자료구조")
	lmsCall(t, l, "PUT", "/api/desktop/lms/courses", map[string]any{"courses": []courseChoice{{ID: course.ID, Selected: true}}})
	lmsCall(t, l, "POST", "/api/desktop/lms/sync", nil)
	st = settleLMS(t, l)
	if st.Problem != "" {
		t.Fatalf("sync: %+v", st)
	}
	course = courseView(t, st, "자료구조")
	materials, err := d.us.Materials(ctx, course.CourseID)
	if err != nil || len(materials) != 2 {
		t.Fatalf("materials = %+v, %v", materials, err)
	}
	byName := map[string]int64{}
	for _, m := range materials {
		byName[m.Name] = m.ID
	}
	// The week's caption went to the week's PDF; the one without a week waits.
	if ts, _ := d.us.Transcripts(ctx, byName["week1.pdf"]); len(ts) != 1 {
		t.Errorf("transcripts of week 1 = %+v", ts)
	}
	if len(st.Captions) != 1 || st.Captions[0].Title != "보충 강의" {
		t.Fatalf("captions waiting = %+v", st.Captions)
	}
	rec := lmsCall(t, l, "POST", "/api/desktop/lms/captions/"+strconv.FormatInt(st.Captions[0].ID, 10)+"/transcript", map[string]int64{"material_id": byName["week2.pdf"]})
	if rec.Code != http.StatusOK {
		t.Fatalf("attach: %d %s", rec.Code, rec.Body)
	}
	if ts, _ := d.us.Transcripts(ctx, byName["week2.pdf"]); len(ts) != 1 {
		t.Errorf("transcripts of week 2 = %+v", ts)
	}
	st = settleLMS(t, l)
	if len(st.Captions) != 0 {
		t.Errorf("captions still waiting: %+v", st.Captions)
	}
	// A second sync downloads no caption again.
	site.Reset()
	lmsCall(t, l, "POST", "/api/desktop/lms/sync", nil)
	settleLMS(t, l)
	for _, r := range site.Requests() {
		if strings.HasPrefix(r, "GET /captions/") {
			t.Errorf("the second sync got %q", r)
		}
	}
}
