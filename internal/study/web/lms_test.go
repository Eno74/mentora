package web

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"harness/internal/agent"
	"harness/internal/extract/pdftest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/lms/lmstest"
	"harness/internal/semester"
	"harness/internal/study"
	"harness/internal/study/store"
)

// lmsSettle polls the status as the page does until no LMS job runs.
func (c *client) lmsSettle() study.LMSStatus {
	c.e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		st := expect[study.LMSStatus](c.e.t, c.do(http.MethodGet, "/api/lms", nil), http.StatusOK)
		if st.Busy == "" {
			return st
		}
		if time.Now().After(deadline) {
			c.e.t.Fatalf("still busy: %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// lmsOK sends an LMS request that must succeed, and settles.
func (c *client) lmsOK(method, path string, body any) study.LMSStatus {
	c.e.t.Helper()
	expect[study.LMSStatus](c.e.t, c.do(method, path, body), http.StatusOK)
	return c.lmsSettle()
}

func lmsCourseOf(t *testing.T, st study.LMSStatus, name string) study.LMSCourseView {
	t.Helper()
	for _, c := range st.Courses {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no course %q in %+v", name, st.Courses)
	return study.LMSCourseView{}
}

func (c *client) materialNames(course int64) []string {
	c.e.t.Helper()
	ms, err := c.e.svc.Store.ForUser(c.userID).Materials(context.Background(), course)
	if err != nil {
		c.e.t.Fatal(err)
	}
	var out []string
	for _, m := range ms {
		out = append(out, m.Name)
	}
	slices.Sort(out)
	return out
}

// longText is a text file with enough letters to be a material.
func longText(s string) []byte { return []byte(strings.Repeat(s+"\n", 6)) }

func ilosCourses(extraPost bool, due string) ([]lmstest.ILOSCourse, []lmstest.ILOSTodo) {
	posts := []lmstest.ILOSPost{{ID: "8723729", Title: "1주차 강의자료", Files: []lmstest.ILOSFile{
		{Seq: "11", Name: "1주차 정리.txt", Data: longText("스택과 큐: 먼저 들어간 것이 나중에 나온다.")},
		{Seq: "12", Name: "1주차 슬라이드.ppt", Data: []byte("pk")},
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
		{KJ: "A20993109829011001", Name: "자료구조", Code: "109829-01", Professor: "김교수", Posts: posts,
			Notices: []lmstest.ILOSPost{{ID: "9618277", Title: "중간고사 안내", Date: "2099-04-15"}}},
		{KJ: "A20993100001022002", Name: "운영체제", Code: "100001-02", Posts: []lmstest.ILOSPost{
			{ID: "9000001", Title: "OS 1주차", Files: []lmstest.ILOSFile{{Seq: "31", Name: "process.txt", Data: longText("프로세스와 스레드")}}},
		}},
	}, []lmstest.ILOSTodo{
		{KJ: "A20993109829011001", Seq: "501", Category: "report", Title: "과제 1", Due: due},
		{KJ: "A20993109829011001", Seq: "502", Category: "test", Title: "중간고사", Due: "2099-04-25 10:00"},
		{KJ: "A20993109829011001", Seq: "499", Category: "report", Title: "지난 과제", Due: "2020-03-20 23:59"},
	}
}

// The student connects e-Class with the school account; the server signs in,
// keeps only the session (sealed), reads the courses, and takes what is new
// on each sync without taking anything twice. Deadlines wait for the student;
// a moved one becomes a date change. Disconnecting forgets the session.
func TestLMSConnectSyncAndDisconnect(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ctx := context.Background()
	us := e.svc.Store.ForUser(alice.userID)
	// A course from the timetable, with its course number written its own way.
	if _, err := us.ApplyTimetable(ctx, []store.TimetableCourse{{Name: "자료구조(이론)", Code: "109829 01"}}, semester.Term{}); err != nil {
		t.Fatal(err)
	}
	existing, _ := us.Courses(ctx)
	site := lmstest.NewILOS(ilosCourses(false, "2099.04.20 오후 11:59"))
	defer site.Close()

	connect := map[string]any{"name": "서울과기대", "url": site.URL + "/ilos/main/main_form.acl", "username": site.User, "password": "wrong-password"}
	refused(t, "a wrong password", alice.do(http.MethodPost, "/api/lms/connect", connect), http.StatusUnprocessableEntity, "lms_bad_login")
	if st := alice.lmsSettle(); st.Connected {
		t.Fatalf("a failed sign-in kept a connection: %+v", st)
	}
	connect["password"] = site.Password
	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", connect)
	if !st.SignedIn || st.AutoLogin || st.Problem != "" || st.Kind != "ilos" {
		t.Fatalf("after connecting: %+v", st)
	}
	if n := site.Count(http.MethodPost, "/ilos/lo/login.acl"); n != 2 {
		t.Errorf("%d sign-ins, want 2", n)
	}

	// The account is nowhere: not in the database files, not in the log.
	// The session is there only sealed.
	_, session := site.Cookie()
	files, _ := filepath.Glob(filepath.Join(e.dataDir, "study.db*"))
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		if bytes.Contains(raw, []byte(site.Password)) || bytes.Contains(raw, []byte(session)) {
			t.Errorf("%s holds the password or the session in the clear", filepath.Base(f))
		}
	}
	if strings.Contains(e.logs.String(), site.Password) || strings.Contains(e.logs.String(), session) {
		t.Errorf("the log holds a secret: %s", e.logs.String())
	}

	// The sign-in was followed by a scan: the courses and their files.
	ds, osc := lmsCourseOf(t, st, "자료구조"), lmsCourseOf(t, st, "운영체제")
	if ds.Files != 3 || ds.Suggested != existing[0].ID || osc.Files != 1 || osc.Suggested != 0 {
		t.Fatalf("courses after the scan: %+v", st.Courses)
	}
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{
		{"id": ds.ID, "selected": true}, {"id": osc.ID, "selected": true, "course_id": -1},
	}})
	site.Reset()
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if st.Problem != "" || st.SyncedAt == 0 {
		t.Fatalf("after the sync: %+v", st)
	}
	if got := alice.materialNames(existing[0].ID); !slices.Equal(got, []string{"1주차 정리.txt"}) {
		t.Errorf("materials of the matched course = %q", got)
	}
	ds, osc = lmsCourseOf(t, st, "자료구조"), lmsCourseOf(t, st, "운영체제")
	if ds.CourseID != existing[0].ID || osc.CourseID <= 0 || osc.CourseID == existing[0].ID {
		t.Fatalf("links: %+v %+v", ds, osc)
	}
	if got := alice.materialNames(osc.CourseID); !slices.Equal(got, []string{"process.txt"}) {
		t.Errorf("materials of the new course = %q", got)
	}
	var reasons []string
	for _, link := range st.Links {
		reasons = append(reasons, link.Title+":"+link.Reason)
	}
	slices.Sort(reasons)
	if !slices.Equal(reasons, []string{"1주차 슬라이드.ppt:ppt_old", "교재 미리보기:view_only"}) {
		t.Errorf("links = %q", reasons)
	}
	if n := site.Count(http.MethodGet, "/ilos/co/efile_download.acl"); n != 2 {
		t.Errorf("%d downloads, want 2 (the ppt is not downloaded)", n)
	}
	var titles []string
	for _, dl := range st.Deadlines {
		titles = append(titles, dl.Title+"@"+dl.At)
	}
	if !slices.Equal(titles, []string{"과제 1@2099-04-20 23:59", "중간고사@2099-04-25 10:00"}) {
		t.Errorf("deadlines waiting = %q (a past one is left out)", titles)
	}
	if len(st.Notices) != 1 || st.Notices[0].Title != "중간고사 안내" {
		t.Errorf("notices = %+v", st.Notices)
	}
	if events, _ := us.Events(ctx, existing[0].ID); len(events) != 0 {
		t.Errorf("deadlines went into the planner before the student agreed: %+v", events)
	}

	// Another user sees none of it and can decide none of it.
	bob := e.signIn("bob@example.com")
	if bst := bob.lmsSettle(); bst.Connected || len(bst.Courses) != 0 || len(bst.Deadlines) != 0 {
		t.Errorf("bob sees alice's LMS: %+v", bst)
	}
	refused(t, "bob decides alice's deadline", bob.do(http.MethodPost, fmt.Sprintf("/api/lms/deadlines/%d/decide", st.Deadlines[0].ID), map[string]bool{"accept": true}),
		http.StatusNotFound, "not_found")
	refused(t, "bob syncs", bob.do(http.MethodPost, "/api/lms/sync", nil), http.StatusConflict, "lms_not_connected")

	// The student adds one deadline and dismisses the other.
	for _, dl := range st.Deadlines {
		alice.lmsOK(http.MethodPost, fmt.Sprintf("/api/lms/deadlines/%d/decide", dl.ID), map[string]bool{"accept": dl.Title == "과제 1"})
	}
	events, _ := us.Events(ctx, existing[0].ID)
	if len(events) != 1 || events[0].Title != "과제 1" || events[0].Kind != "assignment" || events[0].Date != "2099-04-20" || events[0].Time != "23:59" {
		t.Fatalf("events = %+v", events)
	}

	// Next sync: the same file again under another name, a new file, and
	// the deadline moved.
	site.SetCourses(ilosCourses(true, "2099-04-22 18:00"))
	site.Reset()
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if st.Problem != "" {
		t.Fatalf("second sync: %+v", st)
	}
	if got := alice.materialNames(existing[0].ID); !slices.Equal(got, []string{"1주차 정리.txt", "2주차.txt"}) {
		t.Errorf("materials after the second sync = %q", got)
	}
	if n := site.Count(http.MethodPost, "/ilos/cls/st/board/open_material_view_pop.acl"); n != 1 {
		t.Errorf("the second sync opened %d posts, want only the new one", n)
	}
	if len(st.Deadlines) != 0 {
		t.Errorf("deadlines asked again: %+v", st.Deadlines)
	}
	changes, err := us.Changes(ctx, existing[0].ID)
	if err != nil || len(changes) != 1 || changes[0].NewDate != "2099-04-22" || changes[0].NewTime != "18:00" || changes[0].OldDate != "2099-04-20" {
		t.Errorf("date changes = %+v, %v", changes, err)
	}

	// A third sync takes nothing.
	site.Reset()
	alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if n := site.Count(http.MethodGet, "/ilos/co/efile_download.acl"); n != 0 {
		t.Errorf("a sync with nothing new downloaded %d files", n)
	}

	// The LMS ends the session; no account is kept, so the screen asks for a
	// sign-in and no sync tries again.
	site.Session = "renewed"
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if st.SignedIn || st.Problem != "lms_signed_out" {
		t.Fatalf("after the session ended: %+v", st)
	}
	refused(t, "a sync signed out", alice.do(http.MethodPost, "/api/lms/sync", nil), http.StatusConflict, "lms_signed_out")
	// Signing in again, this time keeping the account: the next time the
	// session ends, the server signs in by itself.
	st = alice.lmsOK(http.MethodPost, "/api/lms/login", map[string]any{"username": site.User, "password": site.Password, "remember": true})
	if !st.SignedIn || !st.AutoLogin || st.Problem != "" {
		t.Fatalf("after signing in again: %+v", st)
	}
	site.Session = "renewed-again"
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if !st.SignedIn || st.Problem != "" {
		t.Fatalf("the kept account did not sign in again: %+v", st)
	}
	files, _ = filepath.Glob(filepath.Join(e.dataDir, "study.db*"))
	for _, f := range files {
		if raw, _ := os.ReadFile(f); bytes.Contains(raw, []byte(site.Password)) {
			t.Errorf("%s holds the kept password in the clear", filepath.Base(f))
		}
	}

	// Disconnecting forgets the connection and its secrets; what was taken stays.
	st = alice.lmsOK(http.MethodPost, "/api/lms/disconnect", nil)
	if st.Connected || len(st.Courses) != 0 {
		t.Errorf("after disconnecting: %+v", st)
	}
	var left int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM lms_connections`).Scan(&left); err != nil || left != 0 {
		t.Errorf("connections left: %d, %v", left, err)
	}
	if got := alice.materialNames(existing[0].ID); len(got) != 2 {
		t.Errorf("materials after disconnecting = %q", got)
	}
	for _, r := range site.Requests() {
		if strings.Contains(r, "logout") || strings.Contains(r, "online_view") {
			t.Errorf("the LMS got %q", r)
		}
	}
}

// The sync enters each course's classroom: the files of its weeks become
// materials in those weeks of the course, its online lectures are listed by
// week on the course's home, its dated items wait as deadlines. A course
// whose classroom shows another course is skipped, with the reason beside
// it, and the other courses go on.
func TestLMSClassroomWeeks(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ctx := context.Background()
	us := e.svc.Store.ForUser(alice.userID)
	site := lmstest.NewILOS([]lmstest.ILOSCourse{
		{KJ: "A20993109829011001", Name: "자료구조", Code: "109829-01",
			Weeks: []lmstest.ILOSWeek{
				{Week: 1, Activities: []lmstest.ILOSActivity{
					{Menu: "lecture_material", ID: "701", Title: "1주 강의노트",
						Files: []lmstest.ILOSFile{{Seq: "41", Name: "1주 강의노트.txt", Data: longText("스택은 나중에 넣은 것을 먼저 꺼낸다.")}}},
					{Menu: "lecture_weeks", ID: "801", Title: "1주 동영상: 스택"},
				}},
				{Week: 2, Activities: []lmstest.ILOSActivity{
					{Menu: "report", ID: "501", Title: "과제 2", Info: "2099.03.09 ~ 2099.03.16 23:59",
						Files: []lmstest.ILOSFile{{Seq: "42", Name: "과제2 안내.txt", Data: longText("큐를 배열 하나로 만들어 보라.")}}},
					{Menu: "test", ID: "601", Title: "퀴즈 1", Info: "2099.03.12 10:00 ~ 2099.03.12 10:30"},
				}},
			},
			Notices: []lmstest.ILOSPost{{ID: "9001", Title: "휴강 안내", Date: "2099-03-10",
				Files: []lmstest.ILOSFile{{Seq: "43", Name: "휴강.txt", Data: longText("다음 주 화요일 수업은 쉰다.")}}}},
		},
		{KJ: "A20993100001022002", Name: "운영체제", Code: "100001-02",
			Weeks: []lmstest.ILOSWeek{{Week: 3, Activities: []lmstest.ILOSActivity{
				{Menu: "lecture_material", ID: "711", Title: "3주 자료", Files: []lmstest.ILOSFile{{Seq: "51", Name: "OS 3주.txt", Data: longText("프로세스와 스레드")}}},
			}}},
		},
	}, nil)
	defer site.Close()

	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"url": site.URL + "/ilos/main/main_form.acl", "username": site.User, "password": site.Password})
	ds, osc := lmsCourseOf(t, st, "자료구조"), lmsCourseOf(t, st, "운영체제")
	if ds.Files != 3 || osc.Files != 1 {
		t.Fatalf("files found by the scan: %+v", st.Courses)
	}
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{
		{"id": ds.ID, "selected": true, "course_id": -1}, {"id": osc.ID, "selected": true, "course_id": -1},
	}})
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if st.Problem != "" {
		t.Fatalf("after the sync: %+v", st)
	}
	ds, osc = lmsCourseOf(t, st, "자료구조"), lmsCourseOf(t, st, "운영체제")
	if got := alice.materialNames(ds.CourseID); !slices.Equal(got, []string{"1주 강의노트.txt", "과제2 안내.txt", "휴강.txt"}) {
		t.Errorf("materials = %q", got)
	}
	// Each file of a week is in that week of the course; a notice's is in none.
	weeks := func(course int64) []string {
		ms, err := us.Materials(ctx, course)
		if err != nil {
			t.Fatal(err)
		}
		names := map[int64]string{}
		for _, m := range ms {
			names[m.ID] = m.Name
		}
		var out []string
		for _, w := range alice.courseHome(course).Weeks {
			for _, id := range w.MaterialIDs {
				out = append(out, fmt.Sprintf("%d:%s", w.Week, names[id]))
			}
		}
		return out
	}
	if got := weeks(ds.CourseID); !slices.Equal(got, []string{"1:1주 강의노트.txt", "2:과제2 안내.txt"}) {
		t.Errorf("weeks of 자료구조 = %q", got)
	}
	if got := weeks(osc.CourseID); !slices.Equal(got, []string{"3:OS 3주.txt"}) {
		t.Errorf("weeks of 운영체제 = %q", got)
	}
	if got := alice.courseHome(ds.CourseID).LMSVideos; !slices.Equal(got, []store.LMSVideo{{Week: 1, Title: "1주 동영상: 스택"}}) {
		t.Errorf("videos = %+v", got)
	}
	var deadlines []string
	for _, dl := range st.Deadlines {
		deadlines = append(deadlines, dl.Kind+" "+dl.Title+"@"+dl.At)
	}
	if !slices.Equal(deadlines, []string{"quiz 퀴즈 1@2099-03-12 10:30", "assignment 과제 2@2099-03-16 23:59"}) {
		t.Errorf("deadlines = %q", deadlines)
	}

	// The classroom of 운영체제 does not open (the session stays on
	// 자료구조): it is skipped and says why; 자료구조 is read as before.
	site.SetStuck("A20993100001022002", true)
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	ds, osc = lmsCourseOf(t, st, "자료구조"), lmsCourseOf(t, st, "운영체제")
	if st.Problem != "lms_wrong_course" || osc.Problem != "lms_wrong_course" || ds.Problem != "" {
		t.Errorf("a classroom of another course: %q, 운영체제 %q, 자료구조 %q", st.Problem, osc.Problem, ds.Problem)
	}
	if got := alice.materialNames(osc.CourseID); !slices.Equal(got, []string{"OS 3주.txt"}) {
		t.Errorf("materials of the skipped course = %q", got)
	}
	site.SetStuck("A20993100001022002", false)
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if osc = lmsCourseOf(t, st, "운영체제"); st.Problem != "" || osc.Problem != "" {
		t.Errorf("after the classroom opens again: %q, %q", st.Problem, osc.Problem)
	}
	for _, r := range site.Requests() {
		if strings.Contains(r, "online") || strings.Contains(r, "logout") {
			t.Errorf("the LMS got %q", r)
		}
	}
}

// A sealed session copied into another user's row does not open there.
func TestLMSSealedSessionIsBoundToItsUser(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	site := lmstest.NewILOS(ilosCourses(false, "2099-04-20 23:59"))
	defer site.Close()
	connect := map[string]any{"url": site.URL + "/ilos/main/main_form.acl", "username": site.User, "password": site.Password, "remember": true}
	alice.lmsOK(http.MethodPost, "/api/lms/connect", connect)
	bob.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"url": site.URL + "/ilos/main/main_form.acl", "username": site.User, "password": site.Password})
	if _, err := e.db.Exec(`UPDATE lms_connections SET data_key = (SELECT data_key FROM lms_connections WHERE user_id = ?1),
		session = (SELECT session FROM lms_connections WHERE user_id = ?1), account = (SELECT account FROM lms_connections WHERE user_id = ?1)
		WHERE user_id = ?2`, alice.userID, bob.userID); err != nil {
		t.Fatal(err)
	}
	site.Reset()
	st := bob.lmsOK(http.MethodPost, "/api/lms/scan", nil)
	if st.SignedIn || st.Problem != "lms_signed_out" {
		t.Fatalf("bob read with alice's sealed session: %+v", st)
	}
	if n := site.Count(http.MethodPost, "/ilos/lo/login.acl"); n != 0 {
		t.Errorf("bob's job signed in with alice's kept account %d times", n)
	}
}

// One school account can be tried only a few times, whoever types it, and
// nothing goes to the school without an account.
func TestLMSSignInsAreLimitedPerSchoolAccount(t *testing.T) {
	e := newEnv(t, func(o *options) { o.allowed = "*" })
	site := lmstest.NewILOS(nil, nil)
	defer site.Close()
	url := site.URL + "/ilos/main/main_form.acl"
	refused(t, "no account", e.signIn("alice@example.com").do(http.MethodPost, "/api/lms/connect", map[string]any{"url": url}),
		http.StatusBadRequest, "lms_account_missing")
	if n := len(site.Requests()); n != 0 {
		t.Fatalf("the school got %d requests without an account", n)
	}
	for i := range 5 {
		c := e.signIn(fmt.Sprintf("u%d@example.com", i))
		refused(t, "a guess", c.do(http.MethodPost, "/api/lms/connect", map[string]any{"url": url, "username": site.User, "password": fmt.Sprint("guess", i)}),
			http.StatusUnprocessableEntity, "lms_bad_login")
	}
	site.Reset()
	refused(t, "a sixth guess from another user", e.signIn("bob@example.com").do(http.MethodPost, "/api/lms/connect", map[string]any{"url": url, "username": site.User, "password": site.Password}),
		http.StatusTooManyRequests, "lms_too_many_logins")
	if n := len(site.Requests()); n != 0 {
		t.Errorf("the school got %d requests after the limit", n)
	}
}

// The server reaches only public https addresses; the address is checked
// before anything is sent.
func TestLMSRefusesPrivateAddresses(t *testing.T) {
	e := newEnv(t, func(o *options) { o.lms = study.LMSConfig{} })
	alice := e.signIn("alice@example.com")
	site := lmstest.NewILOS(ilosCourses(false, "2099-04-20 23:59"))
	defer site.Close()
	for _, url := range []string{
		site.URL + "/ilos/main/main_form.acl",                 // http
		"https://127.0.0.1/ilos/main/main_form.acl",           // loopback
		"https://169.254.169.254/ilos/main/main_form.acl",     // cloud metadata
		"https://10.0.0.1:8443/ilos/main/main_form.acl",       // LAN, another port
		"https://user@eclass.example/ilos/main/main_form.acl", // a user part
		"file:///etc/passwd",
	} {
		rec := alice.do(http.MethodPost, "/api/lms/connect", map[string]any{"url": url, "username": "student", "password": "pa55word"})
		refused(t, url, rec, http.StatusBadRequest, "lms_invalid_url")
	}
	if n := len(site.Requests()); n != 0 {
		t.Errorf("the stand-in got %d requests", n)
	}
}

// An LMS without an adapter: the server signs in by its form, a model learns
// a recipe through GET only on the LMS's host, and syncs replay the recipe
// without the model.
func TestLMSLearnsARecipeForAnUnknownLMS(t *testing.T) {
	recipe := `{
  "courses": {"url": "/my", "format": "html", "select": {"tag": "a", "class": "course", "attr": "href", "pattern": "id=(?P<id>\\d+)"}, "fields": {"id": "group:id", "name": "text"}},
  "files": {"url": "/course/view.php?id={course}", "format": "html", "select": {"tag": "a", "class": "post", "attr": "href", "pattern": "id=(?P<id>\\d+)"},
    "fields": {"id": "group:id", "page": "link"},
    "then": {"format": "html", "select": {"tag": "a", "class": "file"}, "fields": {"id": "attr:data-id", "name": "text", "url": "link"}}},
  "deadlines": {"url": "/calendar/upcoming?course={course}", "format": "html", "select": {"tag": "div", "class": "event"}, "fields": {"id": "attr:data-event-id", "title": "child:name", "due": "child:date"}}
}`
	model := fake.New(
		fake.Calls(fake.Call("1", agent.SubmitTool, map[string]any{"fetch": []string{"https://evil.example/steal", "/logout", "/course/view.php?id=12"}})),
		fake.Calls(fake.Call("2", agent.SubmitTool, map[string]any{"recipe": recipe})),
	)
	e := newEnv(t, func(o *options) { o.provider = func(string, string) (llm.Provider, error) { return model, nil } })
	alice := e.signIn("alice@example.com")
	alice.key("anthropic", testKey("alice"))
	site := lmstest.NewSchool([]lmstest.SchoolCourse{
		{ID: 12, Name: "자료구조", Posts: []lmstest.SchoolPost{
			{ID: 901, Title: "1주차", Files: []lmstest.SchoolFile{{ID: 5001, Name: "intro.txt", Data: longText("stacks and queues")}}},
		}, Events: []lmstest.SchoolEvent{{ID: 77, Name: "과제 1", Date: "2099-04-20 23:59"}}},
	})
	defer site.Close()

	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"url": site.URL + "/my", "kind": "other", "username": "student", "password": "pa55word"})
	if !st.SignedIn || st.Kind != "recipe" || st.Recipe || len(st.Courses) != 0 {
		t.Fatalf("after connecting: %+v", st)
	}
	refused(t, "a sync without a recipe", alice.do(http.MethodPost, "/api/lms/sync", nil), http.StatusConflict, "lms_no_recipe")
	st = alice.lmsOK(http.MethodPost, "/api/lms/learn", map[string]string{"provider": "anthropic"})
	if st.Problem != "" || !st.Recipe || st.Learned == nil || st.Learned.Courses != 1 || st.Learning != nil {
		t.Fatalf("after learning: %+v", st)
	}
	course := lmsCourseOf(t, st, "자료구조")
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{{"id": course.ID, "selected": true}}})
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	course = lmsCourseOf(t, st, "자료구조")
	if st.Problem != "" || course.Imported != 1 || len(st.Deadlines) != 1 {
		t.Fatalf("after the sync: %+v", st)
	}
	if n := len(model.Requests()); n != 2 {
		t.Errorf("the model was called %d times; the sync must not call it", n)
	}
	for _, r := range site.Requests() {
		if r == "POST /login" {
			continue // the sign-in
		}
		if !strings.HasPrefix(r, "GET ") || strings.Contains(r, "logout") {
			t.Errorf("the LMS got %q", r)
		}
	}
	if strings.Contains(e.logs.String(), "pa55word") {
		t.Errorf("the log holds the password")
	}
}

func TestLMSCanvasWithAToken(t *testing.T) {
	site := lmstest.NewCanvas([]lmstest.CanvasCourse{{ID: 101, Name: "Linear Algebra", Code: "MATH201",
		Files: []lmstest.CanvasFile{{ID: 1, Name: "week1.txt", Data: longText("vectors and matrices")}}}})
	defer site.Close()
	e := newEnv(t, func(o *options) { o.lms.Client.Transport = site.Client().Transport })
	alice := e.signIn("alice@example.com")
	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"url": site.URL, "kind": "canvas", "token": site.Token})
	if !st.SignedIn || len(st.Courses) != 1 || st.Courses[0].Files != 1 {
		t.Fatalf("after connecting with a token: %+v", st)
	}
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{{"id": "101", "selected": true}}})
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if st.Problem != "" || st.Courses[0].Imported != 1 {
		t.Fatalf("after the sync: %+v", st)
	}
	refused(t, "a second connection", alice.do(http.MethodPost, "/api/lms/connect", map[string]any{"url": site.URL, "kind": "canvas", "token": site.Token}),
		http.StatusConflict, "lms_connected")
}

// The sync runs every day at 06:00 Seoul time unless the student picks
// another day and time; the screen shows when it runs next.
func TestLMSSchedule(t *testing.T) {
	site := lmstest.NewCanvas([]lmstest.CanvasCourse{{ID: 101, Name: "Linear Algebra"}})
	defer site.Close()
	e := newEnv(t, func(o *options) { o.lms.Client.Transport = site.Client().Transport })
	alice := e.signIn("alice@example.com")
	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"url": site.URL, "kind": "canvas", "token": site.Token})
	if st.SyncWeekday != -1 || st.SyncTime != "06:00" || st.TimeZone != "Asia/Seoul" || st.NextSyncAt != 0 {
		t.Fatalf("before a course is chosen: %+v", st)
	}
	st = alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{{"id": "101", "selected": true}}})
	seoul, _ := time.LoadLocation("Asia/Seoul")
	next := time.UnixMilli(st.NextSyncAt).In(seoul)
	if !next.After(time.Now()) || next.Sub(time.Now()) > 24*time.Hour || next.Hour() != 6 || next.Minute() >= 20 {
		t.Errorf("next sync = %v, want the next 06:00-06:20 in Seoul", next)
	}

	st = alice.lmsOK(http.MethodPut, "/api/lms/settings", map[string]any{"sync_weekday": 3, "sync_time": "21:30", "time_zone": "America/New_York"})
	ny, _ := time.LoadLocation("America/New_York")
	next = time.UnixMilli(st.NextSyncAt).In(ny)
	if st.SyncWeekday != 3 || st.SyncTime != "21:30" || st.TimeZone != "America/New_York" ||
		next.Weekday() != time.Wednesday || next.Hour() != 21 || next.Minute() < 30 || next.Minute() >= 50 || next.Sub(time.Now()) > 7*24*time.Hour {
		t.Errorf("weekly: %+v, next %v", st, next)
	}
	for _, bad := range []map[string]any{
		{"sync_weekday": 7, "sync_time": "06:00"},
		{"sync_weekday": -1, "sync_time": "24:00"},
		{"sync_weekday": -1, "sync_time": "06:00", "time_zone": "Mars/Base"},
		{"sync_weekday": -1, "sync_time": "06:00", "time_zone": "Local"},
	} {
		refused(t, fmt.Sprint(bad), alice.do(http.MethodPut, "/api/lms/settings", bad), http.StatusBadRequest, "lms_invalid_schedule")
	}
	refused(t, "bob without a connection", e.signIn("bob@example.com").do(http.MethodPut, "/api/lms/settings", map[string]any{"sync_weekday": -1, "sync_time": "06:00"}),
		http.StatusConflict, "lms_not_connected")
}

func TestLMSCaptionsBecomeTranscripts(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ctx := context.Background()
	us := e.svc.Store.ForUser(alice.userID)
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
	alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"url": site.URL + "/my", "kind": "other", "username": "student", "password": "pa55word"})
	recipe := `{
  "courses": {"url": "/my", "format": "html", "select": {"tag": "a", "class": "course", "attr": "href", "pattern": "id=(?P<id>\\d+)"}, "fields": {"id": "group:id", "name": "text"}},
  "files": {"url": "/course/view.php?id={course}", "format": "html", "select": {"tag": "a", "class": "post", "attr": "href", "pattern": "id=(?P<id>\\d+)"},
    "fields": {"id": "group:id", "page": "link", "week": "attr:data-week"},
    "then": {"format": "html", "select": {"tag": "a", "class": "file"}, "fields": {"id": "attr:data-id", "name": "text", "url": "link"}}},
  "captions": {"url": "/course/captions?course={course}", "format": "html", "select": {"tag": "a", "class": "caption"}, "fields": {"id": "attr:data-id", "title": "text", "url": "link", "week": "attr:data-week"}}
}`
	if err := us.SetLMSRecipe(ctx, recipe); err != nil {
		t.Fatal(err)
	}
	st := alice.lmsOK(http.MethodPost, "/api/lms/scan", nil)
	course := lmsCourseOf(t, st, "자료구조")
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{{"id": course.ID, "selected": true}}})
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if st.Problem != "" {
		t.Fatalf("sync: %+v", st)
	}
	course = lmsCourseOf(t, st, "자료구조")
	materials, err := us.Materials(ctx, course.CourseID)
	if err != nil || len(materials) != 2 {
		t.Fatalf("materials = %+v, %v", materials, err)
	}
	byName := map[string]int64{}
	for _, m := range materials {
		byName[m.Name] = m.ID
	}
	// The week's caption went to the week's PDF; the one without a week waits.
	if ts, _ := us.Transcripts(ctx, byName["week1.pdf"]); len(ts) != 1 {
		t.Errorf("transcripts of week 1 = %+v", ts)
	}
	if len(st.Captions) != 1 || st.Captions[0].Title != "보충 강의" {
		t.Fatalf("captions waiting = %+v", st.Captions)
	}
	bob := e.signIn("bob@example.com")
	refused(t, "bob attaches alice's caption", bob.do(http.MethodPost, fmt.Sprintf("/api/lms/captions/%d/transcript", st.Captions[0].ID), map[string]int64{"material_id": byName["week2.pdf"]}),
		http.StatusNotFound, "not_found")
	st = alice.lmsOK(http.MethodPost, fmt.Sprintf("/api/lms/captions/%d/transcript", st.Captions[0].ID), map[string]int64{"material_id": byName["week2.pdf"]})
	if ts, _ := us.Transcripts(ctx, byName["week2.pdf"]); len(ts) != 1 {
		t.Errorf("transcripts of week 2 = %+v", ts)
	}
	if len(st.Captions) != 0 {
		t.Errorf("captions still waiting: %+v", st.Captions)
	}
	// A second sync downloads no caption again.
	site.Reset()
	alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	for _, r := range site.Requests() {
		if strings.HasPrefix(r, "GET /captions/") {
			t.Errorf("the second sync got %q", r)
		}
	}
}

// runLines are the lines of the newest run of the LMS log as
// "course step n detail".
func (c *client) runLines() (store.LMSRun, []string) {
	c.e.t.Helper()
	got := expect[struct {
		Runs []store.LMSRun `json:"runs"`
	}](c.e.t, c.do(http.MethodGet, "/api/lms/runs", nil), http.StatusOK)
	if len(got.Runs) == 0 {
		c.e.t.Fatal("no run in the log")
	}
	var lines []string
	for _, l := range got.Runs[0].Lines {
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s %s %d %s", l.Course, l.Step, l.N, l.Detail)))
	}
	return got.Runs[0], lines
}

// A sync writes what it did, course by course, to a log the settings screen
// shows; a course's syllabus on the LMS goes to the syllabus import (read
// with the student's model into a proposal to check), once per content.
func TestLMSSyncLogAndSyllabus(t *testing.T) {
	e := newEnv(t, func(o *options) { o.provider = syllabusModel })
	alice := e.signIn("alice@example.com")
	alice.key("anthropic", testKey("alice"))
	courses, todos := ilosCourses(false, "2099.04.20 오후 11:59")
	courses = courses[:1]
	courses[0].Syllabus = [][2]string{{"교과목명", "자료구조"}, {"주별강의계획", "8주 중간고사 midterm: 2099-04-22"}}
	site := lmstest.NewILOS(courses, todos)
	defer site.Close()

	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"name": "학교", "url": site.URL + "/ilos/main/main_form.acl",
		"username": site.User, "password": site.Password})
	run, lines := alice.runLines()
	if run.Kind != "scan" || run.EndedAt == 0 || run.Problem != "" || !slices.Contains(lines, "자료구조 files_found 3") {
		t.Errorf("scan run = %+v %q", run, lines)
	}
	ds := lmsCourseOf(t, st, "자료구조")
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{{"id": ds.ID, "selected": true, "course_id": -1}}})
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	run, lines = alice.runLines()
	for _, want := range []string{"courses 1", "자료구조 course 0", "자료구조 classroom 1", "자료구조 board_posts 1",
		"자료구조 files_taken 1", "자료구조 files_link 1 ppt_old", "자료구조 files_link 1 view_only", "자료구조 syllabus 0 queued"} {
		if !slices.Contains(lines, want) {
			t.Errorf("the sync's log lacks %q: %q", want, lines)
		}
	}
	if run.Kind != "sync" || run.EndedAt == 0 || run.Problem != "" {
		t.Errorf("sync run = %+v", run)
	}
	raw := alice.do(http.MethodGet, "/api/lms/runs", nil).Body.String()
	_, session := site.Cookie()
	for _, secret := range []string{site.URL, session, site.Password, "20261234"} {
		if strings.Contains(raw, secret) {
			t.Errorf("the log holds %q", secret)
		}
	}

	// The syllabus was read into a proposal; nothing of it is saved before
	// the student confirms it.
	course := lmsCourseOf(t, st, "자료구조").CourseID
	h := alice.home(course)
	var syllabusJobs []jobView
	for _, j := range h.Jobs {
		if j.Kind == "syllabus" {
			syllabusJobs = append(syllabusJobs, j)
		}
	}
	if len(syllabusJobs) != 1 {
		t.Fatalf("syllabus jobs = %+v", h.Jobs)
	}
	if job := alice.await(syllabusJobs[0].ID); job.Status != "done" {
		t.Fatalf("the syllabus's job: %+v", job)
	}
	if got := expect[jobView](t, alice.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", syllabusJobs[0].ID), nil), http.StatusOK); got.Result.Syllabus == nil ||
		got.Result.Syllabus.Events[0].Date != "2099-04-22" {
		t.Errorf("proposal = %+v", got.Result)
	}
	if h := alice.home(course); len(h.Events) != 0 {
		t.Errorf("the syllabus was saved before the student confirmed it: %+v", h.Events)
	}

	// The same syllabus is not read again; a changed one is.
	alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if _, lines := alice.runLines(); !slices.Contains(lines, "자료구조 syllabus 0 same") {
		t.Errorf("second sync: %q", lines)
	}
	courses[0].Syllabus[1][1] = "8주 중간고사 midterm: 2099-04-29"
	site.SetCourses(courses, todos)
	alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if _, lines := alice.runLines(); !slices.Contains(lines, "자료구조 syllabus 0 queued") {
		t.Errorf("sync after the syllabus changed: %q", lines)
	}

	// A session that ended is in the log, in a word the screen shows.
	site.Session = "renewed"
	alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if run, _ := alice.runLines(); run.Problem != "lms_signed_out" || run.EndedAt == 0 {
		t.Errorf("run after the session ended = %+v", run)
	}
	got := expect[struct {
		Runs []store.LMSRun `json:"runs"`
	}](t, alice.do(http.MethodGet, "/api/lms/runs", nil), http.StatusOK)
	if len(got.Runs) != store.KeepLMSRuns {
		t.Errorf("%d runs kept, want %d", len(got.Runs), store.KeepLMSRuns)
	}
	bob := e.signIn("bob@example.com")
	if other := expect[struct {
		Runs []store.LMSRun `json:"runs"`
	}](t, bob.do(http.MethodGet, "/api/lms/runs", nil), http.StatusOK); len(other.Runs) != 0 {
		t.Errorf("bob sees alice's log: %+v", other.Runs)
	}
}
