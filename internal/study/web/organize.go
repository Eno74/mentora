package web

import (
	"net/http"
	"strconv"

	"harness/internal/study"
)

func (s *Server) organizeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PATCH /api/materials/{id}", s.authed(s.editMaterial))
	mux.HandleFunc("GET /api/materials/{id}/dependents", s.authed(s.materialDependents))
	mux.HandleFunc("GET /api/organize", s.authed(s.getOrganize))
	mux.HandleFunc("POST /api/organize/apply", s.authed(s.applyOrganize))
	mux.HandleFunc("POST /api/organize/undo", s.authed(s.undoOrganize))
}

func (s *Server) editMaterial(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in study.MaterialEdit
	if !readJSON(w, r, &in) {
		return
	}
	m, err := s.svc.EditMaterial(r.Context(), a.us, id, in)
	if err != nil {
		fail(w, "edit material", err)
		return
	}
	writeJSON(w, http.StatusOK, viewMaterial(m))
}

func (s *Server) materialDependents(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	d, err := s.svc.MaterialDependents(r.Context(), a.us, id)
	if err != nil {
		fail(w, "count material dependents", err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// getOrganize proposes where the materials of ?course= (or every material)
// belong.
func (s *Server) getOrganize(w http.ResponseWriter, r *http.Request, a account) {
	var course int64
	if raw := r.URL.Query().Get("course"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "course is not a course.")
			return
		}
		course = n
	}
	out, err := s.svc.OrganizeMaterials(r.Context(), a.us, course)
	if err != nil {
		fail(w, "organize materials", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) applyOrganize(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Moves       []study.OrganizeMove     `json:"moves"`
		Transcripts []study.TranscriptRelink `json:"transcripts"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.ApplyOrganizing(r.Context(), a.us, in.Moves, in.Transcripts); err != nil {
		fail(w, "apply organizing", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) undoOrganize(w http.ResponseWriter, r *http.Request, a account) {
	n, err := s.svc.UndoOrganizing(r.Context(), a.us)
	if err != nil {
		fail(w, "undo organizing", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Restored int `json:"restored"`
	}{n})
}
