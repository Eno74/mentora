package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"

	"harness/internal/lms"
	"harness/internal/study"
	"harness/internal/study/store"
)

// School LMS sync: see internal/study/lms.go. Every answer is the
// connection's status, as the settings screen shows it.

func (s *Server) lmsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/lms", s.authed(s.lmsStatus))
	mux.HandleFunc("GET /api/lms/runs", s.authed(s.lmsRuns))
	mux.HandleFunc("POST /api/lms/connect", s.authed(s.lmsConnect))
	mux.HandleFunc("POST /api/lms/login", s.authed(s.lmsLogin))
	mux.HandleFunc("POST /api/lms/cancel", s.authed(s.lmsDo(s.svc.CancelLMS)))
	mux.HandleFunc("POST /api/lms/scan", s.authed(s.lmsDo(s.svc.ScanLMS)))
	mux.HandleFunc("POST /api/lms/sync", s.authed(s.lmsDo(s.svc.SyncLMS)))
	mux.HandleFunc("POST /api/lms/disconnect", s.authed(s.lmsDo(s.svc.DisconnectLMS)))
	mux.HandleFunc("PUT /api/lms/courses", s.authed(s.lmsCourses))
	mux.HandleFunc("PUT /api/lms/settings", s.authed(s.lmsSettings))
	mux.HandleFunc("POST /api/lms/learn", s.authed(s.lmsLearn))
	mux.HandleFunc("POST /api/lms/deadlines/{id}/decide", s.authed(s.lmsDecide))
	mux.HandleFunc("POST /api/lms/captions/{id}/transcript", s.authed(s.lmsCaption))
}

// lmsFail answers a refusal, or logs a failure by its code only: an LMS
// failure may carry a page's words, and never goes to the log whole.
func lmsFail(w http.ResponseWriter, what string, err error) {
	var p *study.Problem
	if errors.As(err, &p) {
		writeError(w, p.Status, p.Code, p.Message)
		return
	}
	log.Printf("web: lms %s: %s", what, study.LMSCode(err))
	writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
}

func (s *Server) lmsStatus(w http.ResponseWriter, r *http.Request, a account) {
	st, err := s.svc.LMSStatusOf(r.Context(), a.us)
	if err != nil {
		lmsFail(w, "status", err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// lmsRuns answers the log of the last runs of the LMS's read, the newest
// first: {"runs": [...]}.
func (s *Server) lmsRuns(w http.ResponseWriter, r *http.Request, a account) {
	runs, err := s.svc.LMSRuns(r.Context(), a.us)
	if err != nil {
		lmsFail(w, "runs", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

// lmsDo runs an action that takes nothing, then answers the status.
func (s *Server) lmsDo(action func(ctx context.Context, us *store.UserStore) error) func(http.ResponseWriter, *http.Request, account) {
	return func(w http.ResponseWriter, r *http.Request, a account) {
		if err := action(r.Context(), a.us); err != nil {
			lmsFail(w, "action", err)
			return
		}
		s.lmsStatus(w, r, a)
	}
}

// lmsAccount is the school account as the page sends it. It is used for one
// sign-in and dropped; only Remember keeps it, sealed.
type lmsAccount struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Kind     string `json:"kind"`
	Username string `json:"username"`
	Password string `json:"password"`
	Token    string `json:"token"`
	Remember bool   `json:"remember"`
}

func (in lmsAccount) input() study.LMSConnectInput {
	return study.LMSConnectInput{Name: in.Name, URL: in.URL, Kind: in.Kind, Token: in.Token, Remember: in.Remember,
		Account: lms.Account{User: in.Username, Password: in.Password}}
}

func (s *Server) lmsConnect(w http.ResponseWriter, r *http.Request, a account) {
	var in lmsAccount
	if !readJSONUpTo(w, r, &in, 16<<10) {
		return
	}
	if err := s.svc.ConnectLMS(r.Context(), a.us, in.input()); err != nil {
		lmsFail(w, "connect", err)
		return
	}
	s.lmsStatus(w, r, a)
}

func (s *Server) lmsLogin(w http.ResponseWriter, r *http.Request, a account) {
	var in lmsAccount
	if !readJSONUpTo(w, r, &in, 16<<10) {
		return
	}
	if err := s.svc.LoginLMS(r.Context(), a.us, in.input()); err != nil {
		lmsFail(w, "login", err)
		return
	}
	s.lmsStatus(w, r, a)
}

func (s *Server) lmsCourses(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Courses []struct {
			ID       string `json:"id"`
			Selected bool   `json:"selected"`
			CourseID int64  `json:"course_id"`
		} `json:"courses"`
	}
	if !readJSONUpTo(w, r, &in, 64<<10) {
		return
	}
	choices := make([]store.LMSCourse, len(in.Courses))
	for i, c := range in.Courses {
		choices[i] = store.LMSCourse{ID: c.ID, Selected: c.Selected, CourseID: c.CourseID}
	}
	if err := s.svc.ChooseLMSCourses(r.Context(), a.us, choices); err != nil {
		lmsFail(w, "courses", err)
		return
	}
	s.lmsStatus(w, r, a)
}

func (s *Server) lmsSettings(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		// SyncWeekday is -1 for every day, else 0 (Sunday) to 6.
		SyncWeekday int    `json:"sync_weekday"`
		SyncTime    string `json:"sync_time"` // "HH:MM"
		TimeZone    string `json:"time_zone"` // IANA; "" is Asia/Seoul
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.SetLMSSchedule(r.Context(), a.us, in.SyncWeekday, in.SyncTime, in.TimeZone); err != nil {
		lmsFail(w, "settings", err)
		return
	}
	s.lmsStatus(w, r, a)
}

func (s *Server) lmsLearn(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Provider string `json:"provider"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.LearnLMS(r.Context(), a.us, in.Provider); err != nil {
		lmsFail(w, "learn", err)
		return
	}
	s.lmsStatus(w, r, a)
}

func lmsItemID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return 0, false
	}
	return id, true
}

func (s *Server) lmsDecide(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := lmsItemID(w, r)
	if !ok {
		return
	}
	var in struct {
		Accept bool `json:"accept"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.DecideLMSDeadline(r.Context(), a.us, id, in.Accept); err != nil {
		lmsFail(w, "deadline", err)
		return
	}
	s.lmsStatus(w, r, a)
}

func (s *Server) lmsCaption(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := lmsItemID(w, r)
	if !ok {
		return
	}
	var in struct {
		MaterialID int64 `json:"material_id"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.AttachLMSCaption(r.Context(), a.us, id, in.MaterialID, false); err != nil {
		lmsFail(w, "caption", err)
		return
	}
	s.lmsStatus(w, r, a)
}
