package web

import (
	"errors"
	"net/http"
	"strconv"

	"harness/internal/study"
	"harness/internal/study/store"
)

// Memory: what the models are given about the student, for every course
// (course_id 0) or for one, what the AI changed of it, and whether the AI
// keeps it by itself. See internal/study/memory.go.

type memoryRefView struct {
	Kind     string `json:"kind"` // chat or exam
	ID       int64  `json:"id"`   // chat: the session; exam: the question
	Material int64  `json:"material,omitempty"`
	Page     int    `json:"page,omitempty"`
	Exam     int64  `json:"exam,omitempty"`
	Label    string `json:"label"`
	At       int64  `json:"at"`
}

type memoryView struct {
	ID        int64           `json:"id"`
	CourseID  int64           `json:"course_id"`
	Kind      string          `json:"kind"`
	Concept   string          `json:"concept"`
	Level     string          `json:"level"`
	Text      string          `json:"text"`
	Evidence  []memoryRefView `json:"evidence"`
	Source    string          `json:"source"`
	Locked    bool            `json:"locked"`
	Enabled   bool            `json:"enabled"`
	CreatedAt int64           `json:"created_at"`
	UpdatedAt int64           `json:"updated_at"`
}

func viewMemory(m store.Memory) memoryView {
	refs := make([]memoryRefView, len(m.Evidence))
	for i, r := range m.Evidence {
		refs[i] = memoryRefView(r)
	}
	return memoryView{m.ID, m.CourseID, m.Kind, m.Concept, m.Level, m.Text, refs, m.Source, m.Locked, m.Enabled, m.CreatedAt, m.UpdatedAt}
}

// memoryChangeView is a change the AI made to the memory.
type memoryChangeView struct {
	ID          int64  `json:"id"`
	CourseID    int64  `json:"course_id"`
	MemoryID    int64  `json:"memory_id"`
	Action      string `json:"action"` // add, update or delete
	Kind        string `json:"kind"`
	Concept     string `json:"concept"`
	Level       string `json:"level"`
	Text        string `json:"text"`
	Before      string `json:"before"`
	BeforeLevel string `json:"before_level"`
	Source      string `json:"source"`
	SessionID   int64  `json:"session_id"`
	MessageID   int64  `json:"message_id"`
	CreatedAt   int64  `json:"created_at"`
}

func viewMemoryChanges(list []store.MemoryChange) []memoryChangeView {
	out := make([]memoryChangeView, len(list))
	for i, c := range list {
		out[i] = memoryChangeView(c)
	}
	return out
}

// memoryBody is a memory as the page sends it.
type memoryBody struct {
	CourseID int64  `json:"course_id"`
	Kind     string `json:"kind"`
	Concept  string `json:"concept"`
	Level    string `json:"level"`
	Text     string `json:"text"`
	Enabled  bool   `json:"enabled"`
	Locked   bool   `json:"locked"`
}

func (b memoryBody) input() study.MemoryInput {
	return study.MemoryInput{CourseID: b.CourseID, Kind: b.Kind, Concept: b.Concept, Level: b.Level, Text: b.Text, Enabled: b.Enabled, Locked: b.Locked}
}

// listMemories lists the memories of one course (?course=ID) or, without it,
// those for every course, with the AI's latest changes to them and whether
// it keeps them by itself.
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
	view, err := s.svc.Memories(r.Context(), a.us, course)
	if err != nil {
		fail(w, "list memories", err)
		return
	}
	out := struct {
		Memories []memoryView       `json:"memories"`
		Auto     bool               `json:"auto"`
		Recent   []memoryChangeView `json:"recent"`
	}{make([]memoryView, len(view.Memories)), view.Auto, viewMemoryChanges(view.Recent)}
	for i, m := range view.Memories {
		out.Memories[i] = viewMemory(m)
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

// setMemoryAuto turns the AI's keeping of the memory on or off.
func (s *Server) setMemoryAuto(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Auto bool `json:"auto"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.SetMemoryAuto(r.Context(), a.us, in.Auto); err != nil {
		fail(w, "set memory auto", err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

// chatMemory lists what the AI changed of the memory from one conversation,
// for the marks under its messages.
func (s *Server) chatMemory(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := a.us.SessionMemoryLog(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "chat memory", err)
		return
	}
	writeJSON(w, http.StatusOK, viewMemoryChanges(list))
}
