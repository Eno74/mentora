package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/lms/lmstest"
	"harness/internal/semester"
	"harness/internal/study"
	"harness/internal/study/store"
)

// noticeCourses is a course with an exam notice, a notice of its results and
// a notice about something else (made-up notices, as an LMS writes them).
func noticeCourses(examBody string) []lmstest.ILOSCourse {
	return []lmstest.ILOSCourse{{KJ: "A20993109829011001", Name: "자료구조", Code: "109829-01", Notices: []lmstest.ILOSPost{
		{ID: "7001", Title: "중간시험 공지", Date: "2099-04-01", Body: examBody},
		{ID: "7002", Title: "중간시험 결과", Date: "2099-04-28", Body: `<p>중간시험 점수를 공개합니다. 평균 71점, 이의신청은 5월 2일까지.</p>`},
		{ID: "7003", Title: "휴강 안내", Date: "2099-03-20", Body: `<p>3월 24일은 휴강입니다.</p>`},
	}}}
}

const midtermNotice = `<p>중간시험 안내입니다.</p><p>시험 일시: 2099년 4월 22일 (수) 오후 3시</p><p>고사실: 미래관 101호</p><p>시험 범위: 1주~7주</p>`

// noticeSetup connects alice to a site with the courses, the LMS course
// matching her course 자료구조, which has a midterm from its syllabus, and
// syncs once. It returns the course.
func noticeSetup(t *testing.T, alice *client, site *lmstest.ILOS) int64 {
	t.Helper()
	ctx := context.Background()
	us := alice.e.svc.Store.ForUser(alice.userID)
	if _, err := us.ApplyTimetable(ctx, []store.TimetableCourse{{Name: "자료구조", Code: "109829 01"}}, semester.Term{}); err != nil {
		t.Fatal(err)
	}
	courses, _ := us.Courses(ctx)
	course := courses[0].ID
	if _, err := us.ApplySyllabus(ctx, course, store.Syllabus{CourseInfo: store.CourseInfo{Importance: 3},
		Events: []store.Event{{Kind: "exam", Title: "중간고사", Date: "2099-04-20", Time: "10:00", ScopeFrom: 1, ScopeTo: 8}}}, "강의계획서"); err != nil {
		t.Fatal(err)
	}
	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"name": "학교", "url": site.URL + "/ilos/main/main_form.acl",
		"username": site.User, "password": site.Password})
	ds := lmsCourseOf(t, st, "자료구조")
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{{"id": ds.ID, "selected": true, "course_id": 0}}})
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if got := lmsCourseOf(t, st, "자료구조").CourseID; got != course {
		t.Fatalf("the LMS course went to %d, not %d", got, course)
	}
	return course
}

// A sync reads the course's exam notice (by rules, without a key: an
// estimate) into a proposal against the syllabus's midterm, and leaves the
// notice of results and the other notice out. Applying it moves the exam,
// names the notice and makes the plan again; it is read once, read again when
// it changes, and an event the student edited by hand only gets a proposal.
func TestNoticeExamsFromTheLMS(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	site := lmstest.NewILOS(noticeCourses(midtermNotice), nil)
	defer site.Close()
	course := noticeSetup(t, alice, site)

	if _, lines := alice.runLines(); !slices.Contains(lines, "자료구조 notice_exams 1 rules") {
		t.Errorf("the sync's log: %q", lines)
	}
	h := alice.home(course)
	midterm := h.Events[0]
	if len(h.NoticeExams) != 1 {
		t.Fatalf("notice exams = %+v", h.NoticeExams)
	}
	n := h.NoticeExams[0]
	if n.EventID != midterm.ID || !n.Estimated || n.Date != "2099-04-22" || n.Time != "15:00" || n.Place != "미래관 101호" ||
		n.ScopeFrom != 1 || n.ScopeTo != 7 || n.NoticeTitle != "중간시험 공지" || n.Posted != "2099-04-01 00:00" ||
		!strings.HasPrefix(n.NoticeURL, site.URL) || !n.Recommend || n.Why != "newer" {
		t.Errorf("notice exam = %+v", n)
	}
	if h.Events[0].Date != "2099-04-20" {
		t.Errorf("the notice moved the exam before the student applied it: %+v", h.Events[0])
	}

	// A saved plan is made again when the notice is applied.
	expect[study.PlanProposal](t, alice.do(http.MethodPost, "/api/planner/apply", map[string]any{"today": "2099-04-10", "now": 540}), http.StatusOK)
	bob := e.signIn("bob@example.com")
	refused(t, "another user's notice", bob.do(http.MethodPost, fmt.Sprintf("/api/notice-exams/%d/apply", n.ID),
		map[string]any{"event": midterm, "today": "2099-04-10", "now": 540}), http.StatusNotFound, "not_found")
	chosen := midterm
	chosen.Date, chosen.Time, chosen.Place, chosen.ScopeFrom, chosen.ScopeTo = n.Date, n.Time, n.Place, n.ScopeFrom, n.ScopeTo
	chosen.SourceURL = "javascript:alert(1)" // not the page's to say
	out := expect[study.NoticeApplied](t, alice.do(http.MethodPost, fmt.Sprintf("/api/notice-exams/%d/apply", n.ID),
		map[string]any{"event": chosen, "today": "2099-04-10", "now": 540}), http.StatusOK)
	if !out.Replan.Replanned || out.Event.ID != midterm.ID {
		t.Errorf("applied = %+v", out)
	}
	h = alice.home(course)
	if got := h.Events[0]; got.Date != "2099-04-22" || got.Time != "15:00" || got.Place != "미래관 101호" || got.ScopeTo != 7 ||
		got.SourceTitle != "중간시험 공지" || got.SourceURL != n.NoticeURL || got.SourceAt != "2099-04-01 00:00" || got.Edited || len(h.NoticeExams) != 0 {
		t.Errorf("after applying: %+v, waiting %+v", got, h.NoticeExams)
	}
	planner := expect[struct {
		Items []store.PlanItem `json:"items"`
	}](t, alice.do(http.MethodGet, "/api/planner?from=2099-04-10&to=2099-04-30&today=2099-04-10", nil), http.StatusOK)
	if len(planner.Items) == 0 || slices.ContainsFunc(planner.Items, func(i store.PlanItem) bool { return i.EventID == midterm.ID && i.Date >= "2099-04-22" }) {
		t.Errorf("the plan does not follow the exam's new date: %+v", planner.Items)
	}
	refused(t, "a notice applied already", alice.do(http.MethodPost, fmt.Sprintf("/api/notice-exams/%d/dismiss", n.ID), nil), http.StatusNotFound, "not_found")

	// A notice read before is not read again.
	alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if _, lines := alice.runLines(); slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "notice_exams") }) {
		t.Errorf("unchanged notices were read again: %q", lines)
	}

	// The notice changes the room: what is new waits again. The student then
	// edits the exam by hand: the notice no longer is the one to follow.
	courses := noticeCourses(strings.ReplaceAll(midtermNotice, "미래관 101호", "미래관 202호"))
	courses[0].Notices[0].Title = "중간시험 공지 (고사실 변경)"
	site.SetCourses(courses, nil)
	alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	h = alice.home(course)
	if len(h.NoticeExams) != 1 || h.NoticeExams[0].Place != "미래관 202호" || h.NoticeExams[0].EventID != midterm.ID || !h.NoticeExams[0].Recommend {
		t.Fatalf("after the notice changed: %+v", h.NoticeExams)
	}
	ctx := context.Background()
	edited := h.Events[0]
	edited.Time = "15:30"
	if err := e.svc.SaveCourse(ctx, e.svc.Store.ForUser(alice.userID), course, store.Syllabus{CourseInfo: h.Info, Weeks: h.Weeks, Events: []store.Event{edited}}); err != nil {
		t.Fatal(err)
	}
	h = alice.home(course)
	if got := h.NoticeExams[0]; got.Recommend || got.Why != "edited" || !h.Events[0].Edited || h.Events[0].SourceTitle != "중간시험 공지" {
		t.Errorf("after editing by hand: %+v, event %+v", got, h.Events[0])
	}
	if rec := alice.do(http.MethodPost, fmt.Sprintf("/api/notice-exams/%d/dismiss", h.NoticeExams[0].ID), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("dismiss: %d %s", rec.Code, rec.Body)
	}
	if h = alice.home(course); len(h.NoticeExams) != 0 || h.Events[0].Place != "미래관 101호" || h.Events[0].Time != "15:30" {
		t.Errorf("after dismissing: %+v, %+v", h.NoticeExams, h.Events[0])
	}
}

// With a key, the notices that may announce an exam are read by the
// student's model (the notice of results and the other notice are not sent);
// what it finds is no estimate, and a new exam waits as a new event. A
// failure of the model is logged, and the notices are read at the next sync.
func TestNoticeExamsReadWithTheModel(t *testing.T) {
	var mu sync.Mutex
	var tasks []string
	fail := true
	seen := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(tasks)
	}
	model := func(string, string) (llm.Provider, error) {
		return fake.Func(func(_ context.Context, req llm.Request) (*llm.Response, error) {
			if !strings.Contains(req.System, "notices") {
				return nil, fmt.Errorf("unexpected call")
			}
			mu.Lock()
			defer mu.Unlock()
			tasks = append(tasks, req.Messages[0].Text)
			if fail {
				return nil, &llm.Error{Kind: llm.KindRateLimit}
			}
			return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{"exams": []map[string]any{
				{"notice": 1, "kind": "exam", "title": "중간고사", "date": "2099-04-22", "time": "15:00", "place": "미래관 101호",
					"scope_from": 1, "scope_to": 7, "scope_text": "강의노트 1~120쪽", "format": "오픈북", "weight": 30},
				{"notice": 1, "kind": "other", "title": "기말 프로젝트 발표", "date": "2099-06-10", "time": "", "place": "",
					"scope_from": 0, "scope_to": 0, "scope_text": "", "format": "", "weight": 0},
			}})), nil
		}), nil
	}
	e := newEnv(t, func(o *options) { o.provider = model })
	alice := e.signIn("alice@example.com")
	alice.key("anthropic", testKey("alice"))
	site := lmstest.NewILOS(noticeCourses(midtermNotice+`<p>기말 프로젝트 발표는 6월 10일입니다.</p>`), nil)
	defer site.Close()
	course := noticeSetup(t, alice, site)

	if _, lines := alice.runLines(); !slices.Contains(lines, "자료구조 notice_exams_failed 0 provider_rate_limit") {
		t.Errorf("the log of a failed reading: %q", lines)
	}
	if h := alice.home(course); len(h.NoticeExams) != 0 {
		t.Errorf("a failed reading kept %+v", h.NoticeExams)
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if _, lines := alice.runLines(); !slices.Contains(lines, "자료구조 notice_exams 2 model") {
		t.Errorf("the log: %q", lines)
	}
	last := seen()[len(seen())-1]
	if !strings.Contains(last, "고사실: 미래관 101호") || strings.Contains(last, "평균 71점") || strings.Contains(last, "휴강") {
		t.Errorf("the model was given %q", last)
	}
	h := alice.home(course)
	raw, _ := json.Marshal(h.NoticeExams)
	if len(h.NoticeExams) != 2 {
		t.Fatalf("notice exams = %s", raw)
	}
	byTitle := map[string]study.NoticeExamView{}
	for _, n := range h.NoticeExams {
		byTitle[n.Title] = n
	}
	if mid := byTitle["중간고사"]; mid.Estimated || mid.EventID != h.Events[0].ID || mid.Format != "오픈북" || mid.Weight != 30 || mid.ScopeText != "강의노트 1~120쪽" {
		t.Errorf("midterm = %+v", mid)
	}
	talk := byTitle["기말 프로젝트 발표"]
	if talk.EventID != 0 || talk.Why != "new" || talk.Kind != "other" {
		t.Errorf("presentation = %+v", talk)
	}
	planner := expect[struct {
		NoticeExams []study.NoticeExamView `json:"notice_exams"`
	}](t, alice.do(http.MethodGet, "/api/planner?from=2099-04-01&to=2099-04-30&today=2099-04-01", nil), http.StatusOK)
	if len(planner.NoticeExams) != 2 {
		t.Errorf("the planner's notice exams = %+v", planner.NoticeExams)
	}

	// The new one becomes an event of the course.
	added := expect[study.NoticeApplied](t, alice.do(http.MethodPost, fmt.Sprintf("/api/notice-exams/%d/apply", talk.ID),
		map[string]any{"event": store.Event{Kind: "other", Title: "기말 프로젝트 발표", Date: "2099-06-10"}, "today": "2099-04-01", "now": 540}), http.StatusOK)
	if added.Replan.Replanned || added.Event.ID == 0 {
		t.Errorf("added = %+v (no plan was saved, so none is made)", added)
	}
	h = alice.home(course)
	if !slices.ContainsFunc(h.Events, func(e store.Event) bool {
		return e.ID == added.Event.ID && e.SourceTitle == "중간시험 공지" && !e.Edited
	}) {
		t.Errorf("events = %+v", h.Events)
	}
	if calls := len(seen()); calls != 2 {
		t.Errorf("%d model calls, want 2", calls)
	}
	alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	if len(seen()) != 2 {
		t.Errorf("unchanged notices were read again by the model")
	}
}
