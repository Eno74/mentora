package study

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"harness/internal/everytime"
	"harness/internal/semester"
	"harness/internal/study/store"
)

// Timetable is a timetable shared from Everytime as the confirm screen shows
// it. Nothing of it is stored until the student saves the subjects they
// checked (ApplyTimetable). Whose timetable it is is not read at all.
type Timetable struct {
	Year     int                `json:"year"`     // 0 when not given
	Semester string             `json:"semester"` // as Everytime gives it, such as "1" or "2"
	Subjects []TimetableSubject `json:"subjects"`
}

// TimetableSubject is a subject of the timetable. Match is the student's
// course with the same course number, which saving would update; nil when
// there is none.
type TimetableSubject struct {
	Name      string          `json:"name"`
	Code      string          `json:"code"`
	Professor string          `json:"professor"`
	Meetings  []store.Meeting `json:"meetings"`
	Match     *TimetableMatch `json:"match"`
}

// TimetableMatch is a course of the student's that a subject would update.
type TimetableMatch struct {
	ID       int64           `json:"id"`
	Name     string          `json:"name"`
	Meetings []store.Meeting `json:"meetings"`
}

// codeKey is how two course numbers are compared: without spaces, in upper case.
func codeKey(code string) string {
	return strings.ToUpper(strings.Join(strings.Fields(code), ""))
}

func clock(minutes int) string {
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

// EverytimeTimetable reads the timetable an Everytime share link points to.
// Only the link's identifier leaves the service, and only for Everytime's
// own host; neither it nor the answer is logged or stored.
func (s *Service) EverytimeTimetable(ctx context.Context, us *store.UserStore, link string) (Timetable, error) {
	id, ok := everytime.ParseLink(link)
	if !ok {
		return Timetable{}, problem(http.StatusBadRequest, "invalid_timetable_link", "This is not the share link of an Everytime timetable.")
	}
	got, err := s.Everytime.Fetch(ctx, id)
	switch {
	case errors.Is(err, everytime.ErrNotFound):
		return Timetable{}, problem(http.StatusUnprocessableEntity, "timetable_not_found", "No timetable has this link.")
	case errors.Is(err, everytime.ErrPrivate):
		return Timetable{}, problem(http.StatusUnprocessableEntity, "timetable_private", "This timetable is shown to friends only.")
	case err != nil:
		// The endpoint is not a public API: this is how a change of it shows.
		// The error says what failed, never whose timetable it was.
		log.Printf("study: %v", err)
		return Timetable{}, problem(http.StatusBadGateway, "timetable_unavailable", "The timetable could not be read from Everytime.")
	}
	coded, err := us.CodedCourses(ctx)
	if err != nil {
		return Timetable{}, err
	}
	byCode := map[string]store.CodedCourse{}
	for _, c := range coded {
		if _, ok := byCode[codeKey(c.Code)]; !ok { // the newest of two with one number
			byCode[codeKey(c.Code)] = c
		}
	}
	out := Timetable{Year: got.Year, Semester: cleanName(got.Semester, 10), Subjects: []TimetableSubject{}}
	for _, sub := range got.Subjects {
		t := TimetableSubject{
			Name:      cleanName(sub.Name, 100),
			Code:      cleanName(sub.Code, maxCode),
			Professor: cleanName(sub.Professor, maxProfessor),
			Meetings:  []store.Meeting{},
		}
		if t.Name == "" {
			continue
		}
		for _, slot := range sub.Slots {
			t.Meetings = append(t.Meetings, store.Meeting{Weekday: slot.Weekday, Start: clock(slot.Start), End: clock(slot.End), Place: cleanName(slot.Place, 60)})
		}
		if c, ok := byCode[codeKey(t.Code)]; ok && t.Code != "" {
			t.Match = &TimetableMatch{ID: c.ID, Name: c.Name, Meetings: c.Meetings}
		}
		out.Subjects = append(out.Subjects, t)
	}
	if len(out.Subjects) == 0 {
		return Timetable{}, problem(http.StatusUnprocessableEntity, "timetable_empty", "The timetable has no subjects.")
	}
	return out, nil
}

// ApplyTimetable saves the subjects of a timetable the student checked and
// corrected on the confirm screen, all or none. year and semester are the
// timetable's as Everytime gave them (Timetable); its courses are put in
// that semester when it is known.
func (s *Service) ApplyTimetable(ctx context.Context, us *store.UserStore, in []store.TimetableCourse, year int, sem string) (store.TimetableApplied, error) {
	invalid := func(format string, args ...any) error {
		return problem(http.StatusBadRequest, "invalid_timetable", format, args...)
	}
	if len(in) == 0 || len(in) > everytime.MaxSubjects {
		return store.TimetableApplied{}, invalid("Send 1 to %d subjects.", everytime.MaxSubjects)
	}
	clean := make([]store.TimetableCourse, 0, len(in))
	updates := map[int64]bool{}
	for _, c := range in {
		c.Name = cleanName(c.Name, 100)
		c.Code = cleanName(c.Code, maxCode)
		c.Professor = cleanName(c.Professor, maxProfessor)
		switch {
		case c.CourseID < 0:
			return store.TimetableApplied{}, invalid("Unknown course.")
		case c.CourseID == 0 && c.Name == "":
			return store.TimetableApplied{}, problem(http.StatusBadRequest, "invalid_name", "A course needs a name.")
		case c.CourseID > 0 && updates[c.CourseID]:
			return store.TimetableApplied{}, invalid("Two subjects update the same course.")
		}
		updates[c.CourseID] = true
		meetings, err := normalizeMeetings(c.Meetings, true)
		if err != nil {
			return store.TimetableApplied{}, err
		}
		c.Meetings = meetings
		clean = append(clean, c)
	}
	term, _ := semester.Everytime(year, sem)
	out, err := us.ApplyTimetable(ctx, clean, term)
	return out, storeError(err)
}
