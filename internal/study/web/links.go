package web

import "net/http"

// Which lecture notes each class transcript of a course goes with
// (study/transcript_links.go), and placing its transcripts one after another.
func (s *Server) linkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/courses/{id}/transcript-links", s.authed(s.getTranscriptLinks))
	mux.HandleFunc("POST /api/courses/{id}/transcript-links/relink", s.authed(s.relinkTranscripts))
	mux.HandleFunc("PUT /api/transcripts/{id}/notes", s.authed(s.setTranscriptNotes))
	mux.HandleFunc("POST /api/transcripts/{id}/notes/ask", s.authed(s.askTranscriptNotes))
	mux.HandleFunc("POST /api/courses/{id}/transcripts/place", s.authed(s.placeTranscripts))
	mux.HandleFunc("DELETE /api/courses/{id}/transcripts/place", s.authed(s.stopPlacing))
}

func (s *Server) getTranscriptLinks(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	out, err := s.svc.CourseTranscriptLinks(r.Context(), a.us, id)
	if err != nil {
		fail(w, "read transcript links", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) relinkTranscripts(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	out, err := s.svc.RelinkTranscripts(r.Context(), a.us, id)
	if err != nil {
		fail(w, "relink transcripts", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// setTranscriptNotes takes {"material_ids": [...]}: the notes the student
// chose, in order; or {"auto": true}: linking by the words again.
func (s *Server) setTranscriptNotes(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		MaterialIDs []int64 `json:"material_ids"`
		Auto        bool    `json:"auto"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.svc.SetTranscriptNotes(r.Context(), a.us, id, in.MaterialIDs, in.Auto)
	if err != nil {
		fail(w, "set transcript notes", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// askTranscriptNotes takes {"provider": ...} and answers which notes the
// provider's model would have the transcript cover, as a proposal.
func (s *Server) askTranscriptNotes(w http.ResponseWriter, r *http.Request, a account) {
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
	out, err := s.svc.AskTranscriptNotes(r.Context(), a.us, id, in.Provider)
	if err != nil {
		fail(w, "ask transcript notes", err)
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
