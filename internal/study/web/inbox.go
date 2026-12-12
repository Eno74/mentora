package web

import (
	"io"
	"mime"
	"net/http"
	"strconv"

	"harness/internal/study"
)

func (s *Server) inboxRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/inbox", s.authed(s.getInbox))
	mux.HandleFunc("POST /api/inbox", s.authed(s.uploadInbox))
	mux.HandleFunc("PUT /api/inbox/{id}/choice", s.authed(s.setInboxChoice))
	mux.HandleFunc("DELETE /api/inbox/{id}", s.authed(s.discardInbox))
	mux.HandleFunc("POST /api/inbox/apply", s.authed(s.applyInbox))
	mux.HandleFunc("POST /api/inbox/sort", s.authed(s.sortInbox))
}

type inboxView struct {
	study.Inbox
	// Job is the latest sorting job, which the page polls while it runs.
	Job *jobView `json:"job"`
}

func (s *Server) inbox(w http.ResponseWriter, r *http.Request, a account) (inboxView, bool) {
	in, err := s.svc.Inbox(r.Context(), a.us)
	if err != nil {
		fail(w, "read inbox", err)
		return inboxView{}, false
	}
	out := inboxView{Inbox: in}
	jobs, err := s.svc.Queue.ForUser(a.user.ID).List(r.Context(), study.InboxSubject, false, 1)
	if err != nil {
		fail(w, "list sorting jobs", err)
		return inboxView{}, false
	}
	if len(jobs) > 0 {
		v := viewJob(jobs[0], false)
		out.Job = &v
	}
	return out, true
}

func (s *Server) getInbox(w http.ResponseWriter, r *http.Request, a account) {
	if out, ok := s.inbox(w, r, a); ok {
		writeJSON(w, http.StatusOK, out)
	}
}

// uploadInbox takes one dropped file as multipart/form-data: the optional
// fields course_id (the course it was dropped on) and modified (the file's
// time, "YYYY-MM-DDTHH:MM"), then the field "file". The body is streamed to
// disk and never held in memory whole.
func (s *Server) uploadInbox(w http.ResponseWriter, r *http.Request, a account) {
	if ok, wait := s.inboxLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, study.MaxInboxBytes+1<<20)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "multipart/form-data" {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file as multipart/form-data.")
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file as multipart/form-data.")
		return
	}
	var courseID int64
	modified := ""
	for {
		part, err := reader.NextPart()
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "The form needs a field named file.")
			return
		}
		switch part.FormName() {
		case "file":
			up, err := s.svc.AddInboxFile(r.Context(), a.us, part.FileName(), modified, courseID, part)
			if err != nil {
				fail(w, "add upload", err)
				return
			}
			writeJSON(w, http.StatusCreated, up)
			return
		case "course_id", "modified":
			value, err := io.ReadAll(io.LimitReader(part, 64))
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid_request", "The form could not be read.")
				return
			}
			if part.FormName() == "modified" {
				modified = string(value)
			} else if courseID, err = strconv.ParseInt(string(value), 10, 64); err != nil || courseID < 0 {
				writeError(w, http.StatusBadRequest, "invalid_request", "course_id is not a course.")
				return
			}
		default:
			writeError(w, http.StatusBadRequest, "invalid_request", "Unknown form field.")
			return
		}
	}
}

func (s *Server) setInboxChoice(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in study.InboxChoice
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.SetInboxChoice(r.Context(), a.us, id, in); err != nil {
		fail(w, "set inbox choice", err)
		return
	}
	// One choice can move others: a syllabus's course lends its weeks.
	if out, ok := s.inbox(w, r, a); ok {
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *Server) discardInbox(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DiscardInbox(r.Context(), a.us, id); err != nil {
		fail(w, "discard upload", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) applyInbox(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		IDs      []int64 `json:"ids"`
		Provider string  `json:"provider"`
		Today    string  `json:"today"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	results, err := s.svc.ApplyInbox(r.Context(), a.us, in.IDs, in.Provider, in.Today)
	if err != nil {
		fail(w, "apply uploads", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Results []study.InboxResult `json:"results"`
	}{results})
}

func (s *Server) sortInbox(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Provider string `json:"provider"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	job, err := s.svc.StartInboxSort(r.Context(), a.us, in.Provider)
	if err != nil {
		fail(w, "start sorting", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewJob(job, false))
}
