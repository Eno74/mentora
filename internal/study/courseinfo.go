package study

import (
	"context"
	"math"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"harness/internal/semester"
	"harness/internal/study/planner"
	"harness/internal/study/store"
)

// Limits on what one course's information may hold.
const (
	maxWeeks    = 30
	maxEvents   = 60
	maxGrades   = 20
	maxMeetings = 14
	// maxCode and maxProfessor bound a course number (학수번호) and a
	// professor's name.
	maxCode      = 40
	maxProfessor = 60
)

var eventKinds = []string{"exam", "assignment", "quiz", "other"}

func validImportance(n int) bool { return n >= 1 && n <= 5 }

// cleanText is cleanName for text that may run over several lines.
func cleanText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > limit {
		s = strings.TrimSpace(string([]rune(s)[:limit]))
	}
	return s
}

func validDate(s string) bool {
	_, ok := planner.ParseDay(s)
	return ok
}

// clockMinutes reads "HH:MM" (24:00 allowed, as an end).
func clockMinutes(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	h, m := 0, 0
	for i, c := range s {
		if i == 2 {
			continue
		}
		if c < '0' || c > '9' {
			return 0, false
		}
		if i < 2 {
			h = h*10 + int(c-'0')
		} else {
			m = m*10 + int(c-'0')
		}
	}
	if m > 59 || h > 24 || (h == 24 && m > 0) {
		return 0, false
	}
	return h*60 + m, true
}

func invalidSyllabus(format string, args ...any) *Problem {
	return problem(http.StatusBadRequest, "invalid_syllabus", format, args...)
}

// normalize checks and tidies course information. strict is for what a
// person sent, which is refused with a reason when a value is wrong; a
// model's extraction is not strict, and a wrong value is dropped instead so
// the student sees a blank to fill in. materials are the IDs a week may link.
func normalize(in store.Syllabus, strict bool, materials map[int64]bool) (store.Syllabus, error) {
	out := store.Syllabus{CourseInfo: store.CourseInfo{
		Code:       cleanName(in.Code, maxCode),
		Professor:  cleanName(in.Professor, maxProfessor),
		Overview:   cleanText(in.Overview, 2000),
		Textbook:   cleanText(in.Textbook, 300),
		Importance: in.Importance,
		Grading:    []store.Grade{},
		Meetings:   []store.Meeting{},
	}, Weeks: []store.Week{}, Events: []store.Event{}}
	if !validImportance(out.Importance) {
		if strict {
			return out, invalidSyllabus("Importance is 1 to 5.")
		}
		out.Importance = store.DefaultImportance
	}
	if strict && (len(in.Grading) > maxGrades || len(in.Meetings) > maxMeetings || len(in.Weeks) > maxWeeks || len(in.Events) > maxEvents) {
		return out, invalidSyllabus("Too many rows.")
	}
	for _, g := range in.Grading {
		g.Name = cleanName(g.Name, 60)
		if g.Name == "" || math.IsNaN(g.Weight) || g.Weight < 0 || g.Weight > 100 {
			if strict {
				return out, invalidSyllabus("A grade part needs a name and a weight from 0 to 100.")
			}
			continue
		}
		if len(out.Grading) < maxGrades {
			out.Grading = append(out.Grading, g)
		}
	}
	meetings, err := normalizeMeetings(in.Meetings, strict)
	if err != nil {
		return out, err
	}
	out.Meetings = meetings
	seen := map[int]bool{}
	for _, w := range in.Weeks {
		if w.Week < 1 || w.Week > maxWeeks || seen[w.Week] {
			if strict {
				return out, invalidSyllabus("Weeks are numbered 1 to %d, each once.", maxWeeks)
			}
			continue
		}
		seen[w.Week] = true
		if w.Date != "" && !validDate(w.Date) {
			if strict {
				return out, invalidSyllabus("A date is not YYYY-MM-DD.")
			}
			w.Date = ""
		}
		w.Topic, w.Question = cleanText(w.Topic, 300), cleanText(w.Question, 300)
		ids := []int64{}
		for _, id := range w.MaterialIDs {
			// A material deleted since the page loaded is simply left out.
			if materials[id] && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		w.MaterialIDs = ids
		out.Weeks = append(out.Weeks, w)
	}
	slices.SortFunc(out.Weeks, func(a, b store.Week) int { return a.Week - b.Week })
	for _, e := range in.Events {
		e, err := normalizeEvent(e, strict)
		if err != nil {
			return out, err
		}
		if e.Title != "" && len(out.Events) < maxEvents {
			out.Events = append(out.Events, e)
		}
	}
	return out, nil
}

// normalizeEvent checks and tidies one event as normalize does; a lenient
// one without a title comes back without one, to be left out. What the store
// keeps of an event by itself (its notice, whether it was edited by hand,
// when it was added) is not taken from in.
func normalizeEvent(e store.Event, strict bool) (store.Event, error) {
	e.CourseID, e.SourceURL, e.SourceTitle, e.SourceAt, e.Edited, e.CreatedAt = 0, "", "", "", false, 0
	e.Title = cleanName(e.Title, 120)
	if !slices.Contains(eventKinds, e.Kind) {
		if strict {
			return e, invalidSyllabus("Unknown kind of event.")
		}
		e.Kind = "other"
	}
	if e.Title == "" && strict {
		return e, invalidSyllabus("An event needs a title.")
	}
	if e.Date != "" && !validDate(e.Date) {
		if strict {
			return e, invalidSyllabus("A date is not YYYY-MM-DD.")
		}
		e.Date = ""
	}
	if _, ok := clockMinutes(e.Time); e.Time != "" && (!ok || e.Time == "24:00") {
		if strict {
			return e, invalidSyllabus("A time is not HH:MM.")
		}
		e.Time = ""
	}
	if e.ScopeFrom < 0 || e.ScopeTo < e.ScopeFrom || e.ScopeTo > maxWeeks || (e.ScopeFrom == 0) != (e.ScopeTo == 0) {
		if strict {
			return e, invalidSyllabus("The scope runs from one week to a later one.")
		}
		e.ScopeFrom, e.ScopeTo = 0, 0
	}
	e.ScopeText = cleanText(e.ScopeText, 500)
	if e.Minutes < 0 || e.Minutes > 100*60 {
		if strict {
			return e, invalidSyllabus("An estimate is at most 100 hours.")
		}
		e.Minutes = 0
	}
	e.Place, e.Format = cleanName(e.Place, 100), cleanName(e.Format, 200)
	if math.IsNaN(e.Weight) || e.Weight < 0 || e.Weight > 100 {
		if strict {
			return e, invalidSyllabus("A weight is a percent from 0 to 100.")
		}
		e.Weight = 0
	}
	return e, nil
}

// normalizeMeetings checks and tidies class times the way normalize does.
func normalizeMeetings(in []store.Meeting, strict bool) ([]store.Meeting, error) {
	out := []store.Meeting{}
	if strict && len(in) > maxMeetings {
		return out, invalidSyllabus("Too many rows.")
	}
	for _, m := range in {
		start, ok1 := clockMinutes(m.Start)
		end, ok2 := clockMinutes(m.End)
		if m.Weekday < 0 || m.Weekday > 6 || !ok1 || !ok2 || end <= start {
			if strict {
				return out, invalidSyllabus("A class time needs a weekday and a start before its end.")
			}
			continue
		}
		m.Place = cleanName(m.Place, 60)
		if len(out) < maxMeetings {
			out = append(out, m)
		}
	}
	return out, nil
}

// courseMaterials returns the IDs of the course's materials.
func courseMaterials(ctx context.Context, us *store.UserStore, courseID int64) (map[int64]bool, error) {
	list, err := us.Materials(ctx, courseID)
	if err != nil {
		return nil, err
	}
	ids := map[int64]bool{}
	for _, m := range list {
		ids[m.ID] = true
	}
	return ids, nil
}

// CourseHome is everything the course's home shows besides materials and jobs.
type CourseHome struct {
	Info    store.CourseInfo `json:"info"`
	Weeks   []store.Week     `json:"weeks"`
	Events  []store.Event    `json:"events"`
	Changes []store.Change   `json:"changes"`
	Marks   store.Marks      `json:"marks"`
	// LastPlace is where the student read the course last; nil before any reading.
	LastPlace *store.ReadingPlace `json:"last_place"`
	// LMSVideos are the online lectures of the course's weeks in the
	// school's LMS (title and week only).
	LMSVideos []store.LMSVideo `json:"lms_videos"`
	// WeekPages are the pages each week went through of the lecture PDFs
	// that run over several weeks.
	WeekPages []store.WeekPages `json:"week_pages"`
	// NoticeExams are what the LMS's notices announce that waits for the
	// student.
	NoticeExams []NoticeExamView `json:"notice_exams"`
	// TaskLMS is what the school's LMS says of the events that came from its
	// deadlines: the submission's state and where it is opened.
	TaskLMS []store.TaskLMS `json:"task_lms"`
}

// CourseHome reads the course's information. The caller checked the course.
func (s *Service) CourseHome(ctx context.Context, us *store.UserStore, courseID int64) (CourseHome, error) {
	var h CourseHome
	var err error
	if h.Info, err = us.CourseInfo(ctx, courseID); err != nil {
		return h, err
	}
	if h.Weeks, err = us.Weeks(ctx, courseID); err != nil {
		return h, err
	}
	if h.Events, err = us.Events(ctx, courseID); err != nil {
		return h, err
	}
	if h.Changes, err = us.Changes(ctx, courseID); err != nil {
		return h, err
	}
	if h.Marks, err = us.Marks(ctx, courseID); err != nil {
		return h, err
	}
	if h.LMSVideos, err = us.LMSVideos(ctx, courseID); err != nil {
		return h, err
	}
	if h.WeekPages, err = us.CourseWeekPages(ctx, courseID); err != nil {
		return h, err
	}
	notices, err := us.NoticeExams(ctx, courseID)
	if err != nil {
		return h, err
	}
	h.NoticeExams = noticeExamViews(notices, h.Events)
	if h.TaskLMS, err = us.TaskLMS(ctx, courseID); err != nil {
		return h, err
	}
	h.LastPlace, err = us.LastPlace(ctx, courseID)
	return h, err
}

// SetPlace keeps where the student is in a material: a page of the PDF, a
// paragraph of its note, and the view.
func (s *Service) SetPlace(ctx context.Context, us *store.UserStore, p store.ReadingPlace) error {
	if p.Page < 1 || p.Page > 100_000 || p.Within < 0 || p.Within > 1 || p.Block < -1 || p.Block > 100_000 ||
		p.Paragraph < 0 || p.Paragraph > 100_000 || (p.View != "pdf" && p.View != "note" && p.View != "split") {
		return problem(http.StatusBadRequest, "invalid_place", "The reading place is not valid.")
	}
	return storeError(us.SetPlace(ctx, p))
}

// MarkMaterial checks a material of the user as studied, or takes the check off.
func (s *Service) MarkMaterial(ctx context.Context, us *store.UserStore, id int64, done bool) error {
	return storeError(us.MarkMaterial(ctx, id, done))
}

// MarkEvent checks an exam or assignment of the user as over, or takes the check off.
func (s *Service) MarkEvent(ctx context.Context, us *store.UserStore, id int64, done bool) error {
	return storeError(us.MarkEvent(ctx, id, done))
}

// SaveCourse stores what the student wrote in the course editor, as it is.
func (s *Service) SaveCourse(ctx context.Context, us *store.UserStore, courseID int64, in store.Syllabus) error {
	materials, err := courseMaterials(ctx, us, courseID)
	if err != nil {
		return err
	}
	clean, err := normalize(in, true, materials)
	if err != nil {
		return err
	}
	if err := us.SaveCourse(ctx, courseID, clean); err != nil {
		return storeError(err)
	}
	s.RefreshWeekPages(ctx, us, courseID)
	return nil
}

// ApplySyllabus stores an extraction the student checked and corrected on
// the confirm screen. Nothing reaches the course before this call, and a
// date the course already has is not overwritten: it becomes a change for
// the student to accept or reject (store.ApplySyllabus).
func (s *Service) ApplySyllabus(ctx context.Context, us *store.UserStore, courseID int64, in store.Syllabus, source string) (store.Applied, error) {
	materials, err := courseMaterials(ctx, us, courseID)
	if err != nil {
		return store.Applied{}, err
	}
	clean, err := normalize(in, true, materials)
	if err != nil {
		return store.Applied{}, err
	}
	out, err := us.ApplySyllabus(ctx, courseID, clean, cleanName(source, 200))
	if err != nil {
		return out, storeError(err)
	}
	if term, ok := syllabusTerm(clean); ok {
		err = us.SetCourseTerm(ctx, courseID, term, store.TermBySyllabus)
	}
	s.RefreshWeekPages(ctx, us, courseID)
	return out, storeError(err)
}

// syllabusTerm is the semester of a syllabus: that of the days of its weeks,
// else of its exams and assignments.
func syllabusTerm(s store.Syllabus) (semester.Term, bool) {
	days := make([]string, 0, max(len(s.Weeks), len(s.Events)))
	for _, w := range s.Weeks {
		days = append(days, w.Date)
	}
	if t, ok := semester.OfDates(days); ok {
		return t, true
	}
	days = days[:0]
	for _, e := range s.Events {
		days = append(days, e.Date)
	}
	return semester.OfDates(days)
}

// DecideChange accepts or rejects a date change.
func (s *Service) DecideChange(ctx context.Context, us *store.UserStore, id int64, accept bool) error {
	_, err := us.DecideChange(ctx, id, accept)
	return storeError(err)
}
