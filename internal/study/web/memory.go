package web

import (
	"net/http"
	"strconv"

	"harness/internal/study"
	"harness/internal/study/store"
)

// Memory: what the student wants the models to keep in mind, for every course
// (course_id 0) or for one, and what the app proposes to remember. See
// internal/study/memory.go.

type memoryView struct {
	ID        int64  `json:"id"`
	CourseID  int64  `json:"course_id"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	Source    string `json:"source"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

func viewMemory(m store.Memory) memoryView {
	return memoryView{m.ID, m.CourseID, m.Kind, m.Text, m.Source, m.Enabled, m.CreatedAt, m.UpdatedAt}
}

type memorySuggestionView struct {
	ID        int64  `json:"id"`
	CourseID  int64  `json:"course_id"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	Source    string `json:"source"`
	Origin    string `json:"origin"`
	CreatedAt int64  `json:"created_at"`
}

func viewSuggestion(s store.MemorySuggestion) memorySuggestionView {
	return memorySuggestionView{s.ID, s.CourseID, s.Kind, s.Text, s.Source, s.Origin, s.CreatedAt}
}

// memoryBody is a memory as the page sends it.
type memoryBody struct {
	CourseID int64  `json:"course_id"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
	Enabled  bool   `json:"enabled"`
}

func (b memoryBody) input() study.MemoryInput {
	return study.MemoryInput{CourseID: b.CourseID, Kind: b.Kind, Text: b.Text, Enabled: b.Enabled}
}

// listMemories lists the memories and suggestions of one course (?course=ID)
// or, without it, those for every course.
func (s *Server) listMemories(w http.ResponseWriter, r *http.Request, a account) {
	var course int64
	if raw := r.URL.Query().Get("course"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			writeError(w, http.StatusNotFound, "not_found", "No such item.")
			return
		}
		course = n
	}
	memories, suggestions, err := s.svc.Memories(r.Context(), a.us, course)
	if err != nil {
		fail(w, "list memories", err)
		return
	}
	out := struct {
		Memories    []memoryView           `json:"memories"`
		Suggestions []memorySuggestionView `json:"suggestions"`
	}{make([]memoryView, len(memories)), make([]memorySuggestionView, len(suggestions))}
	for i, m := range memories {
		out.Memories[i] = viewMemory(m)
	}
	for i, sg := range suggestions {
		out.Suggestions[i] = viewSuggestion(sg)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) addMemory(w http.ResponseWriter, r *http.Request, a account) {
	var in memoryBody
	if !readJSON(w, r, &in) {
		return
	}
	m, err := s.svc.AddMemory(r.Context(), a.us, in.input())
	if err != nil {
		fail(w, "add memory", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewMemory(m))
}

func (s *Server) updateMemory(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in memoryBody
	if !readJSON(w, r, &in) {
		return
	}
	m, err := s.svc.UpdateMemory(r.Context(), a.us, id, in.input())
	if err != nil {
		fail(w, "update memory", err)
		return
	}
	writeJSON(w, http.StatusOK, viewMemory(m))
}

func (s *Server) deleteMemory(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DeleteMemory(r.Context(), a.us, id); err != nil {
		fail(w, "delete memory", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// acceptSuggestion makes a suggestion a memory, with the course, kind and
// text the student settled on.
func (s *Server) acceptSuggestion(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in memoryBody
	if !readJSON(w, r, &in) {
		return
	}
	m, err := s.svc.AcceptSuggestion(r.Context(), a.us, id, in.input())
	if err != nil {
		fail(w, "accept memory suggestion", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewMemory(m))
}

func (s *Server) dismissSuggestion(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DismissSuggestion(r.Context(), a.us, id); err != nil {
		fail(w, "dismiss memory suggestion", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
