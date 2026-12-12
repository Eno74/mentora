package web

import (
	"net/http"
	"strconv"

	"harness/internal/study/store"
)

// everytimeTimetable reads the timetable of an Everytime share link for the
// confirm screen. It stores nothing. Each call is a request to Everytime, so
// an account may make only a few.
func (s *Server) everytimeTimetable(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Link string `json:"link"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if ok, wait := s.timetableLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return
	}
	out, err := s.svc.EverytimeTimetable(r.Context(), a.us, in.Link)
	if err != nil {
		fail(w, "everytime timetable", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// applyTimetable saves the subjects the student confirmed: new courses, and
// the class times of courses they already had.
func (s *Server) applyTimetable(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Courses []store.TimetableCourse `json:"courses"`
		// The timetable's semester as Everytime gave it.
		Year     int    `json:"year"`
		Semester string `json:"semester"`
	}
	if !readLarge(w, r, &in) {
		return
	}
	out, err := s.svc.ApplyTimetable(r.Context(), a.us, in.Courses, in.Year, in.Semester)
	if err != nil {
		fail(w, "apply timetable", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
