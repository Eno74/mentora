package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"harness/internal/lms/lmstest"
	"harness/internal/study"
	"harness/internal/study/store"
)

// An assignment's handout the LMS posted goes with the assignment once its
// deadline is in the planner, and the LMS's word on the submission comes
// along; an older file of '기타' whose name names an exam is proposed by
// "자동 정리" (and can be undone); the ⋯ menu sets or takes it by hand, only
// to an event of the same course; a deleted event lets its files go.
func TestCourseTasks(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ctx := context.Background()
	us := e.svc.Store.ForUser(alice.userID)
	site := lmstest.NewILOS([]lmstest.ILOSCourse{{KJ: "A20993109829011001", Name: "자료구조", Code: "109829-01",
		Weeks: []lmstest.ILOSWeek{{Week: 2, Activities: []lmstest.ILOSActivity{
			{Menu: "report", ID: "501", Title: "과제 2", Info: "2099.03.09 ~ 2099.03.16 23:59 미제출",
				Files: []lmstest.ILOSFile{{Seq: "42", Name: "과제2 안내.txt", Data: longText("큐를 배열 하나로 만들어 보라.")}}},
		}}}}}, nil)
	defer site.Close()
	st := alice.lmsOK(http.MethodPost, "/api/lms/connect", map[string]any{"url": site.URL + "/ilos/main/main_form.acl", "username": site.User, "password": site.Password})
	alice.lmsOK(http.MethodPut, "/api/lms/courses", map[string]any{"courses": []map[string]any{{"id": lmsCourseOf(t, st, "자료구조").ID, "selected": true, "course_id": -1}}})
	st = alice.lmsOK(http.MethodPost, "/api/lms/sync", nil)
	course := lmsCourseOf(t, st, "자료구조").CourseID
	if len(st.Deadlines) != 1 {
		t.Fatalf("deadlines = %+v", st.Deadlines)
	}
	handout := alice.home(course)
	if len(handout.Events) != 0 {
		t.Fatalf("events before deciding: %+v", handout.Events)
	}
	materials, _ := us.Materials(ctx, course)
	if len(materials) != 1 || materials[0].EventID != 0 {
		t.Fatalf("materials = %+v", materials)
	}
	file := materials[0].ID

	// Into the planner: the handout goes with it, and the LMS says it is not handed in.
	expect[study.LMSStatus](t, alice.do(http.MethodPost, fmt.Sprintf("/api/lms/deadlines/%d/decide", st.Deadlines[0].ID), map[string]bool{"accept": true}), http.StatusOK)
	h := alice.home(course)
	if len(h.Events) != 1 {
		t.Fatalf("events = %+v", h.Events)
	}
	assignment := h.Events[0].ID
	if got, _ := us.Materials(ctx, course); got[0].EventID != assignment || got[0].EventBy != "" {
		t.Errorf("the handout = %+v, want with event %d", got[0], assignment)
	}
	if len(h.TaskLMS) != 1 || h.TaskLMS[0].EventID != assignment || h.TaskLMS[0].State != "missing" || h.TaskLMS[0].URL == "" {
		t.Errorf("task LMS = %+v", h.TaskLMS)
	}

	// An older file of '기타' named after the midterm.
	if err := us.SaveCourse(ctx, course, store.Syllabus{CourseInfo: store.CourseInfo{Importance: 3}, Weeks: []store.Week{},
		Events: []store.Event{h.Events[0], {Kind: "exam", Title: "중간고사", Date: "2099-04-20"}}}); err != nil {
		t.Fatal(err)
	}
	h = alice.home(course)
	midterm := h.Events[slices.IndexFunc(h.Events, func(e store.Event) bool { return e.Title == "중간고사" })].ID
	notice := alice.material(course, "중간고사 공지.txt", string(longText("시험 범위는 1주부터 7주까지.")))
	other := "other"
	expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", notice), map[string]any{"category": other}), http.StatusOK)
	got := expect[study.Organizing](t, alice.do(http.MethodGet, fmt.Sprintf("/api/organize?course=%d", course), nil), http.StatusOK)
	var proposals []study.Proposal
	for _, p := range got.Proposals {
		if p.ToEvent != 0 {
			proposals = append(proposals, p)
		}
	}
	if len(proposals) != 1 || proposals[0].MaterialID != notice || proposals[0].ToEvent != midterm || proposals[0].Locked {
		t.Fatalf("task proposals = %+v", got.Proposals)
	}
	if rec := alice.do(http.MethodPost, "/api/organize/apply", map[string]any{"moves": []map[string]any{
		{"material_id": notice, "course_id": course, "week": 0, "event_id": midterm}}, "transcripts": []any{}}); rec.Code != http.StatusNoContent {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	if m, _, _ := us.MaterialFile(ctx, notice); m.EventID != midterm {
		t.Errorf("after applying: %+v", m)
	}
	expect[map[string]int](t, alice.do(http.MethodPost, "/api/organize/undo", nil), http.StatusOK)
	if m, _, _ := us.MaterialFile(ctx, notice); m.EventID != 0 {
		t.Errorf("after undoing: %+v", m)
	}

	// By hand: only an event of its own course; "none" is the student's word too.
	elsewhere, err := us.AddEvent(ctx, alice.course("운영체제"), store.Event{Kind: "exam", Title: "중간고사", Date: "2099-04-21"})
	if err != nil {
		t.Fatal(err)
	}
	refused(t, "another course's event", alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", notice), map[string]any{"event_id": elsewhere.ID}),
		http.StatusNotFound, "not_found")
	if m := expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", notice), map[string]any{"event_id": midterm}), http.StatusOK); m.EventID != midterm || m.EventBy != "user" {
		t.Errorf("set by hand: %+v", m)
	}
	if m := expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", file), map[string]any{"event_id": 0}), http.StatusOK); m.EventID != 0 || m.EventBy != "user" {
		t.Errorf("taken off by hand: %+v", m)
	}
	got = expect[study.Organizing](t, alice.do(http.MethodGet, fmt.Sprintf("/api/organize?course=%d", course), nil), http.StatusOK)
	if i := slices.IndexFunc(got.Proposals, func(p study.Proposal) bool { return p.MaterialID == file }); i < 0 || !got.Proposals[i].Locked {
		t.Errorf("a handout taken off by hand is proposed unticked: %+v", got.Proposals)
	}

	// The midterm deleted: its file goes with nothing.
	h = alice.home(course)
	keep := slices.DeleteFunc(slices.Clone(h.Events), func(e store.Event) bool { return e.ID == midterm })
	if err := e.svc.SaveCourse(ctx, us, course, store.Syllabus{CourseInfo: h.Info, Weeks: h.Weeks, Events: keep}); err != nil {
		t.Fatal(err)
	}
	if m, _, _ := us.MaterialFile(ctx, notice); m.EventID != 0 || m.EventBy != "" {
		t.Errorf("a deleted event's file: %+v", m)
	}
}
