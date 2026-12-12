package web

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"strconv"

	"harness/internal/study"
	"harness/internal/study/planner"
	"harness/internal/study/store"
)

// Course information and the planner. All of it is the signed-in user's own:
// every handler goes through a.us, and an ID of anything else is a 404.

// readLarge decodes a JSON body of up to 512 KB: a whole course (weeks with
// topics, events with scopes) is larger than readJSON takes.
func readLarge(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request body is not the expected JSON.")
		return false
	}
	return true
}

func (s *Server) saveCourseInfo(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in store.Syllabus
	if !readLarge(w, r, &in) {
		return
	}
	if err := s.svc.SaveCourse(r.Context(), a.us, id, in); err != nil {
		fail(w, "save course", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// applySyllabus saves an extraction the student confirmed; changed dates
// become changes to decide on.
func (s *Server) applySyllabus(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Source   string         `json:"source"`
		Syllabus store.Syllabus `json:"syllabus"`
	}
	if !readLarge(w, r, &in) {
		return
	}
	out, err := s.svc.ApplySyllabus(r.Context(), a.us, id, in.Syllabus, in.Source)
	if err != nil {
		fail(w, "apply syllabus", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// setImportance records the importance of courses and, when there is a plan,
// makes it again at once.
func (s *Server) setImportance(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Courses []store.CourseImportance `json:"courses"`
		Today   string                   `json:"today"`
		Now     int                      `json:"now"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.svc.SetImportance(r.Context(), a.us, in.Courses, in.Today, in.Now)
	if err != nil {
		fail(w, "set importance", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) undoImportance(w http.ResponseWriter, r *http.Request, a account) {
	if err := s.svc.UndoImportance(r.Context(), a.us); err != nil {
		fail(w, "undo importance", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// applyNoticeExam puts the values the student chose for what a notice
// announced in the course's event, and makes the plan again.
func (s *Server) applyNoticeExam(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Event store.Event `json:"event"`
		Today string      `json:"today"`
		Now   int         `json:"now"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.svc.ApplyNoticeExam(r.Context(), a.us, id, in.Event, in.Today, in.Now)
	if err != nil {
		fail(w, "apply notice exam", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) dismissNoticeExam(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DismissNoticeExam(r.Context(), a.us, id); err != nil {
		fail(w, "dismiss notice exam", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) decideChange(accept bool) func(http.ResponseWriter, *http.Request, account) {
	return func(w http.ResponseWriter, r *http.Request, a account) {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		if err := s.svc.DecideChange(r.Context(), a.us, id, accept); err != nil {
			fail(w, "decide change", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// uploadImport takes a syllabus or timetable picture as multipart/form-data,
// field "file". No model reads it until the student starts the extraction.
func (s *Server) uploadImport(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if ok, wait := s.uploadLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, study.MaxUploadBytes+1<<20)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	reader, err := r.MultipartReader()
	if mediaType != "multipart/form-data" || err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file as multipart/form-data.")
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		writeError(w, http.StatusBadRequest, "invalid_request", "The form needs one field named file.")
		return
	}
	im, err := s.svc.AddImport(r.Context(), a.us, id, part.FileName(), part)
	if err != nil {
		fail(w, "add import", err)
		return
	}
	writeJSON(w, http.StatusCreated, im)
}

func (s *Server) startExtract(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	importID, ok := pathID(w, r, "import")
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
		Today    string `json:"today"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	job, err := s.svc.StartExtract(r.Context(), a.us, id, importID, in.Provider, in.Today)
	if err != nil {
		fail(w, "start extract", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewJob(job, false))
}

// planRange reads ?from=&to= (at most 62 days) and ?today=.
func planRange(w http.ResponseWriter, r *http.Request) (from, to, today string, ok bool) {
	q := r.URL.Query()
	from, to, today = q.Get("from"), q.Get("to"), q.Get("today")
	f, ok1 := planner.ParseDay(from)
	t, ok2 := planner.ParseDay(to)
	_, ok3 := planner.ParseDay(today)
	if !ok1 || !ok2 || !ok3 || t < f || t-f > 62 {
		writeError(w, http.StatusBadRequest, "invalid_request", "from, to and today are YYYY-MM-DD, from before to, at most 62 days apart.")
		return "", "", "", false
	}
	return from, to, today, true
}

type plannerCourse struct {
	ID         int64           `json:"id"`
	Name       string          `json:"name"`
	Importance int             `json:"importance"`
	Meetings   []store.Meeting `json:"meetings"`
}

// getPlanner returns what the today, calendar and time screens show for a
// range of days.
func (s *Server) getPlanner(w http.ResponseWriter, r *http.Request, a account) {
	from, to, today, ok := planRange(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	out := struct {
		Settings store.PlannerSettings `json:"settings"`
		Blocks   []store.Block         `json:"blocks"`
		Courses  []plannerCourse       `json:"courses"`
		Events   []store.Event         `json:"events"`
		Items    []store.PlanItem      `json:"items"`
		State    store.PlanState       `json:"state"`
		// NoticeExams are what the LMS's notices announce that waits for
		// the student, of every course.
		NoticeExams []study.NoticeExamView `json:"notice_exams"`
	}{Courses: []plannerCourse{}, Events: []store.Event{}}
	var err error
	defer func() {
		if err != nil {
			fail(w, "read planner", err)
		}
	}()
	if out.Settings, err = a.us.PlannerSettings(ctx); err != nil {
		return
	}
	if out.Blocks, err = a.us.Blocks(ctx); err != nil {
		return
	}
	courses, err := a.us.Courses(ctx)
	if err != nil {
		return
	}
	for _, c := range courses {
		info, e := a.us.CourseInfo(ctx, c.ID)
		if err = e; err != nil {
			return
		}
		out.Courses = append(out.Courses, plannerCourse{ID: c.ID, Name: c.Name, Importance: info.Importance, Meetings: info.Meetings})
	}
	events, err := a.us.AllEvents(ctx)
	if err != nil {
		return
	}
	for _, e := range events {
		if e.Date >= from && e.Date <= to {
			out.Events = append(out.Events, e)
		}
	}
	if out.Items, err = a.us.PlanItems(ctx, from, to); err != nil {
		return
	}
	if out.State, err = a.us.PlanState(ctx, today); err != nil {
		return
	}
	if out.NoticeExams, err = s.svc.NoticeExamsOf(ctx, a.us, 0); err != nil {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) saveTime(w http.ResponseWriter, r *http.Request, a account) {
	var in struct {
		Settings store.PlannerSettings `json:"settings"`
		Blocks   []store.Block         `json:"blocks"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.SaveTime(r.Context(), a.us, in.Settings, in.Blocks); err != nil {
		fail(w, "save time", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// planFor runs the planner: propose shows the new plan, apply saves it.
func (s *Server) planFor(apply bool) func(http.ResponseWriter, *http.Request, account) {
	return func(w http.ResponseWriter, r *http.Request, a account) {
		var in struct {
			Today string `json:"today"`
			Now   int    `json:"now"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		run := s.svc.ProposePlan
		if apply {
			run = s.svc.ApplyPlan
		}
		out, err := run(r.Context(), a.us, in.Today, in.Now)
		if err != nil {
			fail(w, "plan", err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *Server) setItemDone(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Done bool `json:"done"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.SetDone(r.Context(), a.us, id, in.Done); err != nil {
		fail(w, "check off", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mark checks an item of the course's home (a material studied, an event
// over) or takes the check off, with set.
func (s *Server) mark(set func(context.Context, *store.UserStore, int64, bool) error) func(http.ResponseWriter, *http.Request, account) {
	return func(w http.ResponseWriter, r *http.Request, a account) {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		var in struct {
			Done bool `json:"done"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if err := set(r.Context(), a.us, id, in.Done); err != nil {
			fail(w, "check off", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// calendarFile downloads the plan and the dated events as an .ics file.
func (s *Server) calendarFile(w http.ResponseWriter, r *http.Request, a account) {
	ics, err := s.svc.Calendar(r.Context(), a.us)
	if err != nil {
		fail(w, "calendar", err)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="mentora.ics"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(ics))
}
