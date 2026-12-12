package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"harness/internal/extract/pdftest"
	"harness/internal/study"
	"harness/internal/study/store"
)

func weekOfMaterial(h courseContents, id int64) int {
	for _, w := range h.Weeks {
		for _, m := range w.MaterialIDs {
			if m == id {
				return w.Week
			}
		}
	}
	return 0
}

// The ⋯ menu renames, recategorizes and moves a material; what the student
// sets by hand is marked so, and what a move takes along goes with it.
func TestEditMaterialMarksHandChoices(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, os := twoCourses(t, alice)
	id := alice.pdf(ds, "slides.pdf", dsSlides("2주차", "배열과 연결 리스트"))

	name, cat, week := "배열 정리.pdf", "other", 2
	m := expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", id), study.MaterialEdit{Name: &name, Category: &cat, Week: &week}), http.StatusOK)
	if m.Name != name || m.Category != "other" || m.WeekBy != "user" || m.CourseBy != "" {
		t.Fatalf("after edit: %+v", m)
	}
	if w := weekOfMaterial(alice.contents(ds), id); w != 2 {
		t.Errorf("week %d, want 2", w)
	}
	bad := "nonsense"
	refused(t, "unknown category", alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", id), study.MaterialEdit{Category: &bad}), http.StatusBadRequest, "invalid_request")

	// Moving to another course drops the week of the first one.
	m = expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", id), study.MaterialEdit{CourseID: &os}), http.StatusOK)
	if m.CourseBy != "user" || m.WeekBy != "" {
		t.Fatalf("after move: %+v", m)
	}
	if len(alice.contents(ds).MaterialList) != 0 || len(alice.contents(os).MaterialList) != 1 || weekOfMaterial(alice.contents(ds), id) != 0 {
		t.Error("the material did not move")
	}

	// What a delete takes with it, counted for the confirmation.
	alice.uploadTranscript(id, "class.srt", transcriptFile(t, "class.srt"))
	d := expect[store.Dependents](t, alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d/dependents", id), nil), http.StatusOK)
	if d.Transcripts != 1 || d.Notes != 0 || d.Chats != 0 {
		t.Errorf("dependents: %+v", d)
	}

	bob := e.signIn("bob@example.com")
	bobCourse := bob.course("Bob's")
	refused(t, "bob renames", bob.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", id), study.MaterialEdit{Name: &name}), http.StatusNotFound, "not_found")
	refused(t, "bob counts", bob.do(http.MethodGet, fmt.Sprintf("/api/materials/%d/dependents", id), nil), http.StatusNotFound, "not_found")
	refused(t, "alice moves into bob's course", alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", id), study.MaterialEdit{CourseID: &bobCourse}), http.StatusNotFound, "not_found")
}

// "자동 정리" proposes moves for the materials already uploaded, leaves those
// placed by hand unticked, marks weeks read off a file without a week table
// as estimates, applies what the student keeps and undoes it once.
func TestOrganizeProposesAppliesAndUndoes(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, os := twoCourses(t, alice)
	// In the wrong course: its name says 자료구조, week 3.
	misplaced := alice.pdf(os, "자료구조_3주차.pdf", dsSlides("3주차", "스택과 큐: push와 pop"))
	// In its course, no week yet: its first page talks about week 4's topic.
	unplaced := alice.pdf(ds, "lecture.pdf", pdftest.Text("자료구조 - 트리와 이진 탐색 트리", "이진 탐색 트리에서 찾기와 넣기를 예제로 본다."))
	// 운영체제 has no week table: the week comes from the name, as an estimate.
	estimated := alice.pdf(os, "운영체제 5주차 교착상태.pdf", pdftest.Text("교착 상태", "교착 상태의 네 가지 조건을 차례로 본다."))
	// Placed by hand in week 1: proposed, but not ticked.
	byHand := alice.pdf(ds, "자료구조_2주차.pdf", dsSlides("2주차", "배열과 연결 리스트 정리"))
	one := 1
	expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", byHand), study.MaterialEdit{Week: &one}), http.StatusOK)

	all := expect[study.Organizing](t, alice.do(http.MethodGet, "/api/organize", nil), http.StatusOK)
	got := map[int64]study.Proposal{}
	for _, p := range all.Proposals {
		got[p.MaterialID] = p
	}
	if p := got[misplaced]; p.ToCourse != ds || p.ToWeek != 3 || p.Locked || !strings.Contains(p.Reason, "자료구조") {
		t.Errorf("misplaced: %+v", p)
	}
	if p := got[unplaced]; p.ToCourse != ds || p.ToWeek != 4 || p.Locked {
		t.Errorf("unplaced: %+v", p)
	}
	if p := got[estimated]; p.ToCourse != os || p.ToWeek != 5 || !p.Estimated || !strings.Contains(p.Reason, "추정") {
		t.Errorf("estimated: %+v", p)
	}
	if p := got[byHand]; p.ToWeek != 2 || !p.Locked {
		t.Errorf("by hand: %+v", p)
	}
	// One course only: no moves to another course.
	for _, p := range expect[study.Organizing](t, alice.do(http.MethodGet, fmt.Sprintf("/api/organize?course=%d", os), nil), http.StatusOK).Proposals {
		if p.ToCourse != os {
			t.Errorf("a course's own sorting moves %+v away", p)
		}
	}

	moves := []study.OrganizeMove{{MaterialID: misplaced, CourseID: ds, Week: 3}, {MaterialID: unplaced, CourseID: ds, Week: 4}, {MaterialID: estimated, CourseID: os, Week: 5}}
	expect[any](t, alice.do(http.MethodPost, "/api/organize/apply", map[string]any{"moves": moves}), http.StatusNoContent)
	h := alice.contents(ds)
	if weekOfMaterial(h, misplaced) != 3 || weekOfMaterial(h, unplaced) != 4 || weekOfMaterial(h, byHand) != 1 {
		t.Fatalf("after applying: %+v", h.Weeks)
	}
	if weekOfMaterial(alice.contents(os), estimated) != 5 {
		t.Error("the estimated week was not applied")
	}
	if all := expect[study.Organizing](t, alice.do(http.MethodGet, "/api/organize", nil), http.StatusOK); all.UndoAt == 0 {
		t.Error("no undo offered")
	}

	bob := e.signIn("bob@example.com")
	refused(t, "bob undoes", bob.do(http.MethodPost, "/api/organize/undo", nil), http.StatusNotFound, "not_found")
	refused(t, "bob moves alice's", bob.do(http.MethodPost, "/api/organize/apply", map[string]any{"moves": moves[:1]}), http.StatusNotFound, "not_found")

	undone := expect[struct {
		Restored int `json:"restored"`
	}](t, alice.do(http.MethodPost, "/api/organize/undo", nil), http.StatusOK)
	if undone.Restored != 3 {
		t.Errorf("restored %d", undone.Restored)
	}
	h = alice.contents(ds)
	if len(h.MaterialList) != 2 || weekOfMaterial(h, unplaced) != 0 || weekOfMaterial(h, byHand) != 1 {
		t.Errorf("after undo: %+v %+v", h.MaterialList, h.Weeks)
	}
	if o := alice.contents(os); len(o.MaterialList) != 2 || weekOfMaterial(o, estimated) != 0 {
		t.Errorf("운영체제 after undo: %+v", o.Weeks)
	}
	refused(t, "a second undo", alice.do(http.MethodPost, "/api/organize/undo", nil), http.StatusNotFound, "not_found")
}
