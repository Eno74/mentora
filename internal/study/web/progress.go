package web

import (
	"net/http"
	"strconv"
)

// The pages each week of a course went through of its lecture PDFs that run
// over several weeks (study/weekpages.go), and placing its transcripts one
// after another.
func (s *Server) progressRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/courses/{id}/progress", s.authed(s.getProgress))
	mux.HandleFunc("POST /api/courses/{id}/progress/redo", s.authed(s.redoProgress))
	mux.HandleFunc("PUT /api/materials/{id}/weeks/{week}", s.authed(s.setWeekPages))
	mux.HandleFunc("DELETE /api/materials/{id}/weeks/{week}", s.authed(s.clearWeekPages))
	mux.HandleFunc("PUT /api/materials/{id}/split", s.authed(s.splitMaterial))
	mux.HandleFunc("POST /api/materials/{id}/weeks/ask", s.authed(s.askWeekPages))
	mux.HandleFunc("POST /api/courses/{id}/transcripts/place", s.authed(s.placeTranscripts))
	mux.HandleFunc("DELETE /api/courses/{id}/transcripts/place", s.authed(s.stopPlacing))
}

func (s *Server) getProgress(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	out, err := s.svc.CourseProgress(r.Context(), a.us, id)
	if err != nil {
		fail(w, "read week pages", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) redoProgress(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	out, err := s.svc.RedoWeekPages(r.Context(), a.us, id)
	if err != nil {
		fail(w, "work out week pages", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// weekOf reads the week of the path, 1 to 30.
func weekOf(w http.ResponseWriter, r *http.Request) (int, bool) {
	week, err := strconv.Atoi(r.PathValue("week"))
	if err != nil || week < 1 || week > 30 {
		writeError(w, http.StatusBadRequest, "invalid_request", "The week is 1 to 30.")
		return 0, false
	}
	return week, true
}

func (s *Server) setWeekPages(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	week, ok := weekOf(w, r)
	if !ok {
		return
	}
	var in struct {
		From int `json:"from"`
		To   int `json:"to"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.svc.SetWeekPages(r.Context(), a.us, id, week, in.From, in.To)
	if err != nil {
		fail(w, "set week pages", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) clearWeekPages(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	week, ok := weekOf(w, r)
	if !ok {
		return
	}
	out, err := s.svc.ClearWeekPages(r.Context(), a.us, id, week)
	if err != nil {
		fail(w, "clear week pages", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// splitMaterial takes {"until": N}: over the material's weeks up to week N,
// -1 whole in its week, 0 as the clues say.
func (s *Server) splitMaterial(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Until int `json:"until"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.svc.SplitMaterial(r.Context(), a.us, id, in.Until)
	if err != nil {
		fail(w, "split material", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) askWeekPages(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.svc.AskWeekPages(r.Context(), a.us, id, in.Provider)
	if err != nil {
		fail(w, "ask week pages", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// placeTranscripts has the course's transcripts with paragraphs left for a
// model placed one after another by the provider's model.
func (s *Server) placeTranscripts(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	n, err := s.svc.PlaceTranscripts(r.Context(), a.us, id, in.Provider)
	if err != nil {
		fail(w, "place transcripts", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"waiting": n})
}

func (s *Server) stopPlacing(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.StopPlacing(r.Context(), a.us, id); err != nil {
		fail(w, "stop placing transcripts", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
