package web

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"harness/internal/study/store"
)

// Checks on the course's home: a material studied and an assignment done are
// kept, taken off again, refused for another user's items, and go with the
// item when it is deleted.
func TestStudyMarks(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	bob := e.signIn("bob@example.com")
	course := alice.course("OS")
	material := alice.material(course, "week1.txt", lecture)
	expect[any](t, alice.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/info", course), store.Syllabus{
		CourseInfo: store.CourseInfo{Importance: store.DefaultImportance},
		Events:     []store.Event{{Kind: "assignment", Title: "과제 1", Date: "2026-04-01"}},
	}), http.StatusNoContent)
	event := alice.courseHome(course).Events[0].ID

	studied := fmt.Sprintf("/api/materials/%d/studied", material)
	done := fmt.Sprintf("/api/events/%d/done", event)
	if m := alice.courseHome(course).Marks; len(m.Materials) != 0 || len(m.Events) != 0 {
		t.Fatalf("a new course has checks: %+v", m)
	}
	for range 2 { // Checking twice is checking once.
		expect[any](t, alice.do(http.MethodPost, studied, map[string]bool{"done": true}), http.StatusNoContent)
		expect[any](t, alice.do(http.MethodPost, done, map[string]bool{"done": true}), http.StatusNoContent)
	}
	if m := alice.courseHome(course).Marks; !slices.Equal(m.Materials, []int64{material}) || !slices.Equal(m.Events, []int64{event}) {
		t.Fatalf("checks: %+v", m)
	}

	refused(t, "bob checks alice's material", bob.do(http.MethodPost, studied, map[string]bool{"done": false}), http.StatusNotFound, "not_found")
	refused(t, "bob checks alice's event", bob.do(http.MethodPost, done, map[string]bool{"done": false}), http.StatusNotFound, "not_found")
	refused(t, "no such event", alice.do(http.MethodPost, "/api/events/999/done", map[string]bool{"done": true}), http.StatusNotFound, "not_found")

	expect[any](t, alice.do(http.MethodPost, done, map[string]bool{"done": false}), http.StatusNoContent)
	if m := alice.courseHome(course).Marks; len(m.Materials) != 1 || len(m.Events) != 0 {
		t.Fatalf("after taking the event's check off: %+v", m)
	}

	expect[any](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/materials/%d", material), nil), http.StatusNoContent)
	if m := alice.courseHome(course).Marks; len(m.Materials) != 0 {
		t.Fatalf("the check outlived its material: %+v", m)
	}
}

// Where the student left each material is kept for them alone; the course
// home gets the newest, and the material's own place comes with it.
func TestReadingPlaces(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	bob := e.signIn("bob@example.com")
	course := alice.course("OS")
	first := alice.material(course, "week1.txt", lecture)
	second := alice.material(course, "week2.txt", lecture)
	place := func(id int64) string { return fmt.Sprintf("/api/materials/%d/place", id) }
	type material struct {
		Place *store.ReadingPlace `json:"place"`
	}

	if h := alice.courseHome(course); h.LastPlace != nil {
		t.Fatalf("a course never read has a place: %+v", h.LastPlace)
	}
	expect[any](t, alice.do(http.MethodPut, place(first), map[string]any{"page": 3, "within": 0.4, "block": 1, "paragraph": 2, "view": "split"}), http.StatusNoContent)
	expect[any](t, alice.do(http.MethodPut, place(second), map[string]any{"page": 1, "within": 0, "block": -1, "paragraph": 0, "view": "pdf"}), http.StatusNoContent)
	// Read the first again: it is the newest.
	expect[any](t, alice.do(http.MethodPut, place(first), map[string]any{"page": 4, "within": 0.5, "block": 2, "paragraph": 0, "view": "note"}), http.StatusNoContent)

	got := expect[material](t, alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d", first), nil), http.StatusOK).Place
	if got == nil || got.Page != 4 || got.Within != 0.5 || got.Block != 2 || got.View != "note" {
		t.Fatalf("place of the first material: %+v", got)
	}
	if h := alice.courseHome(course); h.LastPlace == nil || h.LastPlace.MaterialID != first || h.LastPlace.Page != 4 {
		t.Fatalf("course's last place: %+v", h.LastPlace)
	}

	for _, bad := range []map[string]any{
		{"page": 0, "within": 0, "block": -1, "paragraph": 0, "view": "pdf"},
		{"page": 1, "within": 1.5, "block": -1, "paragraph": 0, "view": "pdf"},
		{"page": 1, "within": 0, "block": -2, "paragraph": 0, "view": "pdf"},
		{"page": 1, "within": 0, "block": -1, "paragraph": 0, "view": "tabs"},
	} {
		refused(t, fmt.Sprintf("place %v", bad), alice.do(http.MethodPut, place(first), bad), http.StatusBadRequest, "invalid_place")
	}
	refused(t, "bob keeps a place in alice's material", bob.do(http.MethodPut, place(first), map[string]any{"page": 1, "within": 0, "block": -1, "paragraph": 0, "view": "pdf"}), http.StatusNotFound, "not_found")

	expect[any](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/materials/%d", first), nil), http.StatusNoContent)
	if h := alice.courseHome(course); h.LastPlace == nil || h.LastPlace.MaterialID != second {
		t.Fatalf("after deleting the newest material: %+v", h.LastPlace)
	}
}
