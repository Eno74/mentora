package lms_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"harness/internal/lms"
	"harness/internal/lms/lmstest"
)

func TestParseTime(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string // RFC 3339 in Seoul, "" for none
	}{
		{"2026-04-20 23:59", "2026-04-20T23:59:00+09:00"},
		{"2026.04.08 오후 11:59", "2026-04-08T23:59:00+09:00"},
		{"2026.04.08 오전 12:05", "2026-04-08T00:05:00+09:00"},
		{"2024년 9월 24일 (화) 오후 1:36", "2024-09-24T13:36:00+09:00"},
		{"마감 2026/05/01", "2026-05-01T00:00:00+09:00"},
		{"2026-04-20T14:59:00Z", "2026-04-20T23:59:00+09:00"},
		{"D-3", ""},
		{"2026-13-01", ""},
	} {
		got, ok := lms.ParseTime(tc.in)
		if tc.want == "" {
			if ok {
				t.Errorf("ParseTime(%q) = %v, want none", tc.in, got)
			}
			continue
		}
		if !ok || got.Format(time.RFC3339) != tc.want {
			t.Errorf("ParseTime(%q) = %v %v, want %s", tc.in, got.Format(time.RFC3339), ok, tc.want)
		}
	}
}

// newClient is a client of a stand-in on loopback, which the default
// transport refuses.
func newClient(t *testing.T, base string, s lms.Session, transport http.RoundTripper) *lms.Client {
	t.Helper()
	if transport == nil {
		transport = http.DefaultTransport
	}
	c, err := lms.NewClient(base, s, lms.Options{Interval: -1, Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClientSendsOnlyReadingGETsToTheSchool(t *testing.T) {
	var got []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, "other "+r.URL.Path)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, other.URL+"/x", http.StatusFound)
		case "/bye":
			http.Redirect(w, r, "/user/logout.php", http.StatusFound)
		default:
			w.Write([]byte("<p>ok</p>"))
		}
	}))
	defer srv.Close()
	c := newClient(t, srv.URL+"/start", lms.Session{}, nil)
	ctx := context.Background()

	if _, err := c.Get(ctx, "/course/view.php?id=1"); err != nil {
		t.Fatalf("a page of the school: %v", err)
	}
	for _, ref := range []string{
		other.URL + "/steal",                 // another host
		"/user/logout.php",                   // signs out
		"/board/deleteArticle.do?id=3",       // camelCase action
		"/mod/assign/view.php?action=submit", // action in the query
		"/report/save_form.acl",
		"/course/enrol%5Fme",
		"/ilos/cls/st/online/online_view_form.acl?n=1", // counts study time
		"javascript:alert(1)",
		"ftp://" + strings.TrimPrefix(srv.URL, "http://") + "/x",
		"/away", // redirects to another host
		"/bye",  // redirects to a sign-out
	} {
		if _, err := c.Get(ctx, ref); !errors.Is(err, lms.ErrBlocked) {
			t.Errorf("Get(%q) = %v, want ErrBlocked", ref, err)
		}
		if _, err := c.Download(ctx, ref, 1<<20); !errors.Is(err, lms.ErrBlocked) {
			t.Errorf("Download(%q) = %v, want ErrBlocked", ref, err)
		}
	}
	want := []string{"GET /course/view.php", "GET /away", "GET /away", "GET /bye", "GET /bye"}
	if !slices.Equal(got, want) {
		t.Errorf("the servers got %q, want %q", got, want)
	}
}

func TestClientWaitsBetweenRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	c, err := lms.NewClient(srv.URL, lms.Session{}, lms.Options{Interval: 60 * time.Millisecond, Transport: http.DefaultTransport})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for range 3 {
		if _, err := c.Get(context.Background(), "/"); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 120*time.Millisecond {
		t.Errorf("three requests took %v, want at least two intervals", d)
	}
}

func TestClientKeepsOnlyCookiesOfTheSchool(t *testing.T) {
	var cookies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, c := range r.Cookies() {
			cookies = append(cookies, c.Name)
		}
	}))
	defer srv.Close()
	c := newClient(t, srv.URL, lms.Session{Cookies: []lms.Cookie{
		{Name: "LMS_SESSIONID", Value: "a", Domain: "127.0.0.1"},
		{Name: "tracker", Value: "b", Domain: ".ads.example"},
		{Name: "sso", Value: "c", Domain: ""},
	}}, nil)
	if _, err := c.Get(context.Background(), "/"); err != nil {
		t.Fatal(err)
	}
	slices.Sort(cookies)
	if !slices.Equal(cookies, []string{"LMS_SESSIONID", "sso"}) {
		t.Errorf("sent cookies %q", cookies)
	}
}

func ilosSite() *lmstest.ILOS {
	return lmstest.NewILOS([]lmstest.ILOSCourse{
		{KJ: "A20263109829011001", Name: "자료구조", Code: "109829-01", Professor: "김교수",
			Posts: []lmstest.ILOSPost{
				{ID: "8723729", Title: "1주차 강의자료", Date: "2026년 3월 3일 (화) 오후 1:36", Files: []lmstest.ILOSFile{
					{Seq: "11", Name: "1주차.pdf", Data: []byte("%PDF-1.4 week1")},
					{Seq: "12", Name: "1주차 슬라이드.pptx", Data: []byte("pk")},
					{Seq: "13", Name: "교재 미리보기", PreviewOnly: true},
				}},
				{ID: "8723730", Title: "공지용 글", Files: nil},
			},
			Notices: []lmstest.ILOSPost{{ID: "9618277", Title: "중간고사 안내", Date: "2026-04-15",
				Body: `<p>중간고사는 <b>4월 22일(수) 오후 3시</b>입니다.</p><p>고사실: 미래관 101호</p><script>alert(1)</script>`}},
		},
		{KJ: "A20263100001022002", Name: "운영체제", Code: "100001-02", OldList: true},
	}, []lmstest.ILOSTodo{
		{KJ: "A20263109829011001", Seq: "501", Category: "report", Title: "과제 1", Due: "2026.04.20 오후 11:59", Course: "자료구조"},
		{KJ: "A20263109829011001", Seq: "502", Category: "test", Title: "중간고사", Due: "2026-04-25 10:00", Course: "자료구조"},
		{KJ: "A20263109829011001", Seq: "503", Category: "lecture_weeks", Title: "[온라인강의] 3주차", Due: "2026-04-21 23:59", Course: "자료구조"},
		{KJ: "A20263100001022002", Seq: "601", Category: "report", Title: "OS 과제", Due: "2026-05-01 23:59", Course: "운영체제"},
	})
}

// A classroom with weeks: lecture materials, assignments, a quiz, a survey
// and an online lecture in weeks, a notice with an attachment.
func classroomSite() *lmstest.ILOS {
	return lmstest.NewILOS([]lmstest.ILOSCourse{
		{KJ: "A20263109829011001", Name: "자료구조", Code: "109829-01",
			Syllabus: [][2]string{{"교과목명", "자료구조"}, {"과목개요", "스택, 큐, 트리와 그래프를 배운다."}, {"8주", "중간고사"}},
			Weeks: []lmstest.ILOSWeek{
				{Week: 1, Activities: []lmstest.ILOSActivity{
					{Menu: "lecture_material", ID: "701", Title: "1주 강의노트", Info: "2026.03.02 ~ 2026.03.08",
						Files: []lmstest.ILOSFile{{Seq: "41", Name: "1주 강의노트.pdf", Data: []byte("%PDF-1.4 notes")}}},
					{Menu: "lecture_weeks", ID: "801", Title: "1주 동영상: 스택", Info: "2026.03.02 ~ 2026.03.08 23:59"},
				}},
				{Week: 2, Activities: []lmstest.ILOSActivity{
					{Menu: "report", ID: "501", Title: "과제 2", Info: "2026.03.09 ~ 2026.03.16 23:59",
						Files: []lmstest.ILOSFile{{Seq: "42", Name: "과제2 안내.pdf", Data: []byte("%PDF-1.4 task")}}},
					{Menu: "report", ID: "502", Title: "보고서", Due: "2026-03-20 18:00"},
					{Menu: "test", ID: "601", Title: "퀴즈 1", Info: "2026.03.12 10:00 ~ 2026.03.12 10:30"},
					{Menu: "survey", ID: "901", Title: "수업 설문", Info: "2026.04.01 ~ 2026.04.07 23:59"},
				}},
			},
			Notices: []lmstest.ILOSPost{{ID: "9001", Title: "휴강 안내", Date: "2026-03-10",
				Files: []lmstest.ILOSFile{{Seq: "43", Name: "휴강.pdf", Data: []byte("%PDF-1.4 off")}}}},
		},
		{KJ: "A20263100001022002", Name: "운영체제", Code: "100001-02",
			Weeks: []lmstest.ILOSWeek{{Week: 3, Activities: []lmstest.ILOSActivity{
				{Menu: "lecture_material", ID: "711", Title: "3주 자료", Files: []lmstest.ILOSFile{{Seq: "51", Name: "OS 3주.pdf", Data: []byte("%PDF-1.4 os")}}},
			}}},
		},
	}, []lmstest.ILOSTodo{
		// Also in the weeks: listed once.
		{KJ: "A20263109829011001", Seq: "501", Category: "report", Title: "과제 2", Due: "2026.03.16 23:59"},
	})
}

// The adapter enters each course and reads its classroom's weeks: the files
// of lecture materials, assignments and notices with their week, the due
// dates of assignments, quizzes and surveys, and only the titles of online
// lectures, whose pages it never opens.
func TestILOSClassroom(t *testing.T) {
	site := classroomSite()
	defer site.Close()
	ctx := context.Background()
	name, value := site.Cookie()
	c := newClient(t, site.URL+"/ilos/main/main_form.acl", lms.Session{Cookies: []lms.Cookie{{Name: name, Value: value}}}, nil)
	a := lms.NewILOS(c)
	courses, err := a.Courses(ctx)
	if err != nil || len(courses) != 2 {
		t.Fatalf("courses = %+v, %v", courses, err)
	}

	content, err := a.Content(ctx, courses[0], func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range content.Files {
		files = append(files, fmt.Sprintf("%s@%d", f.Name, f.Week))
	}
	if !slices.Equal(files, []string{"1주 강의노트.pdf@1", "과제2 안내.pdf@2", "휴강.pdf@0"}) {
		t.Errorf("files = %q (the student's own submission is not one)", files)
	}
	if !slices.Equal(content.Videos, []lms.Video{{ID: "lecture_weeks:801", Title: "1주 동영상: 스택", Week: 1}}) {
		t.Errorf("videos = %+v", content.Videos)
	}
	var deadlines []string
	for _, d := range content.Deadlines {
		deadlines = append(deadlines, d.Kind+" "+d.Title+" "+d.Due.Format("2006-01-02 15:04"))
	}
	if !slices.Equal(deadlines, []string{
		"assignment 과제 2 2026-03-16 23:59",
		"assignment 보고서 2026-03-20 18:00", // from the assignment's page
		"quiz 퀴즈 1 2026-03-12 10:30",
		"other 수업 설문 2026-04-07 23:59",
	}) {
		t.Errorf("deadlines = %q", deadlines)
	}
	if len(content.Read) != 5 || !slices.Equal(content.Read[:3], []string{"lecture_material:701", "report:501", "report:502"}) ||
		!strings.HasPrefix(content.Read[3], "notice_text:9001:") || content.Read[4] != "notice:9001" {
		t.Errorf("read = %q", content.Read)
	}
	if want := "교과목명\n자료구조\n과목개요\n스택, 큐, 트리와 그래프를 배운다.\n8주\n중간고사"; content.Syllabus != want {
		t.Errorf("syllabus = %q, want %q", content.Syllabus, want)
	}

	// The next course: the session's current course is now that one, and
	// nothing of the first is mixed in.
	other, err := a.Content(ctx, courses[1], func(string) bool { return false })
	if err != nil || len(other.Files) != 1 || other.Files[0].Name != "OS 3주.pdf" || other.Files[0].Week != 3 {
		t.Errorf("second course = %+v, %v", other.Files, err)
	}
	if d, err := c.Download(ctx, other.Files[0].URL, 1<<20); err != nil || string(d.Data) != "%PDF-1.4 os" {
		t.Errorf("Download = %+v, %v", d, err)
	}
	for _, r := range site.Requests() {
		if strings.Contains(r, "online") || strings.Contains(r, "logout") {
			t.Errorf("request %q was sent", r)
		}
	}

	// What was read is not opened again; videos and the deadlines of the
	// week list are listed again (one dated only on its page was taken the
	// first time).
	site.Reset()
	again, err := a.Content(ctx, courses[0], func(k string) bool { return slices.Contains(content.Read, k) })
	if err != nil || len(again.Files) != 0 || len(again.Videos) != 1 || len(again.Deadlines) != 3 {
		t.Errorf("again: %+v, %v", again, err)
	}
	for _, p := range []string{"/ilos/cls/st/material/lecture_material_view_form.acl", "/ilos/cls/st/report/report_view_form.acl", "/ilos/cls/st/notice/notice_view_pop.acl"} {
		if n := site.Count("", p); n != 0 {
			t.Errorf("%s opened %d times again", p, n)
		}
	}

	// A course whose classroom does not open: the session stays on the
	// course before, so nothing is read of it.
	site.SetStuck(courses[1].ID, true)
	site.Reset()
	if _, err := a.Content(ctx, courses[1], func(string) bool { return false }); !errors.Is(err, lms.ErrWrongCourse) {
		t.Errorf("Content of a classroom that did not open = %v", err)
	}
	if got := site.Requests(); !slices.Equal(got, []string{"GET /ilos/cls/st/co/eclass_room2.acl", "GET /ilos/cls/st/submain/submain_form.acl"}) {
		t.Errorf("requests for a classroom of another course = %q", got)
	}
}

// A notice is opened once for its text and attachments; when its title
// changes it is opened again for its text, and its attachments are not
// listed twice.
func TestILOSNoticeText(t *testing.T) {
	notice := lmstest.ILOSPost{ID: "9001", Title: "중간고사 안내", Date: "2026-04-01", Body: `<div>범위: 1~7주</div>`,
		Files: []lmstest.ILOSFile{{Seq: "43", Name: "범위.pdf", Data: []byte("%PDF-1.4 scope")}}}
	courses := []lmstest.ILOSCourse{{KJ: "A20263109829011001", Name: "자료구조", Code: "109829-01", Notices: []lmstest.ILOSPost{notice}}}
	site := lmstest.NewILOS(courses, nil)
	defer site.Close()
	ctx := context.Background()
	name, value := site.Cookie()
	a := lms.NewILOS(newClient(t, site.URL+"/ilos/main/main_form.acl", lms.Session{Cookies: []lms.Cookie{{Name: name, Value: value}}}, nil))
	course := lms.Course{ID: "A20263109829011001", Name: "자료구조", Code: "109829-01"}
	read := map[string]bool{}
	content := func() lms.Content {
		t.Helper()
		c, err := a.Content(ctx, course, func(k string) bool { return read[k] })
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range c.Read {
			read[k] = true
		}
		return c
	}

	first := content()
	if first.Notices[0].Body != "범위: 1~7주" || len(first.Files) != 1 {
		t.Fatalf("first read: %+v", first)
	}
	site.Reset()
	if again := content(); again.Notices[0].Body != "" || len(again.Files) != 0 || site.Count("POST", "/ilos/cls/st/notice/notice_view_pop.acl") != 0 {
		t.Errorf("a notice read before was opened again: %+v", again)
	}

	notice.Title, notice.Body = "중간고사 안내 (장소 변경)", `<div>범위: 1~7주</div><div>고사실: 미래관 101호</div>`
	courses[0].Notices = []lmstest.ILOSPost{notice}
	site.SetCourses(courses, nil)
	changed := content()
	if changed.Notices[0].Body != "범위: 1~7주\n고사실: 미래관 101호" || len(changed.Files) != 0 {
		t.Errorf("after the title changed: %+v", changed)
	}
}

func TestILOS(t *testing.T) {
	site := ilosSite()
	defer site.Close()
	ctx := context.Background()
	name, value := site.Cookie()
	c := newClient(t, site.URL+"/ilos/main/main_form.acl", lms.Session{Cookies: []lms.Cookie{{Name: name, Value: value}}}, nil)
	a := lms.NewILOS(c)

	if err := a.Check(ctx); err != nil {
		t.Fatalf("Check: %v", err)
	}
	courses, err := a.Courses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []lms.Course{
		{ID: "A20263109829011001", Name: "자료구조", Code: "109829-01", Professor: "김교수"},
		{ID: "A20263100001022002", Name: "운영체제", Code: "100001-02"},
	}
	if !slices.Equal(courses, want) {
		t.Fatalf("courses = %+v, want %+v", courses, want)
	}

	content, err := a.Content(ctx, courses[0], func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range content.Files {
		names = append(names, f.Name)
		if f.ID == "" || f.ViewURL == "" {
			t.Errorf("file %+v lacks an id or a view address", f)
		}
	}
	if !slices.Equal(names, []string{"1주차.pdf", "1주차 슬라이드.pptx", "교재 미리보기"}) {
		t.Errorf("files = %q", names)
	}
	if content.Files[2].URL != "" {
		t.Errorf("a preview-only file has a download address")
	}
	if len(content.Read) != 4 || !slices.Equal(content.Read[:2], []string{"post:8723729", "post:8723730"}) ||
		!strings.HasPrefix(content.Read[2], "notice_text:9618277:") || content.Read[3] != "notice:9618277" {
		t.Errorf("read = %q", content.Read)
	}
	if len(content.Notices) != 1 || content.Notices[0].Title != "중간고사 안내" || content.Notices[0].Posted.Format("2006-01-02") != "2026-04-15" ||
		content.Notices[0].Body != "중간고사는 4월 22일(수) 오후 3시입니다.\n고사실: 미래관 101호" {
		t.Errorf("notices = %+v", content.Notices)
	}
	if len(content.Deadlines) != 2 || content.Deadlines[0].Kind != lms.KindAssignment || content.Deadlines[1].Kind != lms.KindExam ||
		content.Deadlines[0].Due.Format("2006-01-02 15:04") != "2026-04-20 23:59" {
		t.Errorf("deadlines = %+v", content.Deadlines)
	}

	d, err := c.Download(ctx, content.Files[0].URL, 1<<20)
	if err != nil || d.Name != "1주차.pdf" || string(d.Data) != "%PDF-1.4 week1" {
		t.Errorf("Download = %+v, %v", d, err)
	}
	if _, err := c.Download(ctx, content.Files[0].URL, 4); !errors.Is(err, lms.ErrTooLarge) {
		t.Errorf("Download over the limit = %v", err)
	}

	// Posts read before are not opened again.
	site.Reset()
	again, err := a.Content(ctx, courses[0], func(key string) bool { return slices.Contains(content.Read, key) })
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Files) != 0 || site.Count("POST", "/ilos/cls/st/board/open_material_view_pop.acl") != 0 {
		t.Errorf("posts read before were read again: %d files", len(again.Files))
	}
	if n := site.Count("POST", "/ilos/cls/st/notice/notice_view_pop.acl"); n != 0 || again.Notices[0].Body != "" {
		t.Errorf("a notice read before was opened %d times: %+v", n, again.Notices)
	}

	for _, r := range site.Requests() {
		if strings.Contains(r, "online_view") || strings.Contains(r, "logout") {
			t.Errorf("request %q was sent", r)
		}
	}

	// A session the site ended.
	site.Session = "other"
	if err := a.Check(ctx); !errors.Is(err, lms.ErrSession) {
		t.Errorf("Check after the session ended = %v", err)
	}
	if _, err := a.Content(ctx, courses[0], func(string) bool { return false }); !errors.Is(err, lms.ErrSession) {
		t.Errorf("Content after the session ended = %v", err)
	}
}
