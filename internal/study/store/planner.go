package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"harness/internal/semester"
	"harness/internal/tenant"
)

// The course information and the planner's rows. These types are also the
// JSON the page reads and sends: they hold nothing that is not the user's own
// and shown to them anyway.

// Grade is one part of a course's grade, such as the midterm at 30 percent.
type Grade struct {
	Name   string  `json:"name"`
	Weight float64 `json:"weight"`
}

// Meeting is a weekly class time. Weekday 0 is Sunday; times are "HH:MM".
type Meeting struct {
	Weekday int    `json:"weekday"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Place   string `json:"place"`
}

// CourseInfo is what a course's home shows above its week table. Code is the
// course number with its section (학수번호), by which a timetable imported
// again recognizes the course.
type CourseInfo struct {
	Code      string `json:"code"`
	Professor string `json:"professor"`
	Overview  string `json:"overview"`
	Textbook  string `json:"textbook"`
	// Importance is how much the course matters to the student, 1 to 5: the
	// planner's share of time for it.
	Importance int       `json:"importance"`
	Grading    []Grade   `json:"grading"`
	Meetings   []Meeting `json:"meetings"`
}

// Week is a row of the week table.
type Week struct {
	Week        int     `json:"week"`
	Date        string  `json:"date"`
	Topic       string  `json:"topic"`
	Question    string  `json:"question"`
	MaterialIDs []int64 `json:"material_ids"`
}

// Event is an exam, an assignment, a quiz or another dated thing of a course.
type Event struct {
	ID        int64  `json:"id"`
	CourseID  int64  `json:"course_id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Date      string `json:"date"`
	Time      string `json:"time"`
	ScopeFrom int    `json:"scope_from"`
	ScopeTo   int    `json:"scope_to"`
	ScopeText string `json:"scope_text"`
	Minutes   int    `json:"minutes"`
	// Place is the room, Format how the exam is taken (오픈북, 계산기,
	// 온라인, ...), Weight its percent of the grade (0 when not known).
	Place  string  `json:"place"`
	Format string  `json:"format"`
	Weight float64 `json:"weight"`
	// Source* name the LMS notice the values were taken from: its address,
	// title and 'YYYY-MM-DD HH:MM'. The store sets them; what a page sends
	// is not taken.
	SourceURL   string `json:"source_url"`
	SourceTitle string `json:"source_title"`
	SourceAt    string `json:"source_at"`
	// Edited says the student changed the event's values by hand (or added
	// it by hand): a notice then only proposes. The store keeps it.
	Edited bool `json:"edited"`
	// CreatedAt is when the event was added (Unix ms).
	CreatedAt int64 `json:"created_at"`
}

// handValues are what the student may change of an event that tells
// whether they did: everything but the kind, title and estimate.
func handValues(e Event) Event {
	return Event{Date: e.Date, Time: e.Time, ScopeFrom: e.ScopeFrom, ScopeTo: e.ScopeTo, ScopeText: e.ScopeText,
		Place: e.Place, Format: e.Format, Weight: e.Weight}
}

// Syllabus is everything known about a course at once: what an extraction
// proposes, what the confirm screen sends back, what the editor saves.
type Syllabus struct {
	CourseInfo
	Weeks  []Week  `json:"weeks"`
	Events []Event `json:"events"`
}

// Change is a date a syllabus uploaded again gives differently. EventID is
// set when it is about an event, Week when it is about a row of the table.
type Change struct {
	ID        int64  `json:"id"`
	CourseID  int64  `json:"course_id"`
	EventID   int64  `json:"event_id"`
	Week      int    `json:"week"`
	Title     string `json:"title"`
	OldDate   string `json:"old_date"`
	OldTime   string `json:"old_time"`
	NewDate   string `json:"new_date"`
	NewTime   string `json:"new_time"`
	Source    string `json:"source"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
}

// Applied says what applying an extracted syllabus did.
type Applied struct {
	EventsAdded int `json:"events_added"`
	WeeksAdded  int `json:"weeks_added"`
	Proposed    int `json:"proposed"` // date changes waiting for the student
}

func jsonList[T any](raw string) []T {
	out := []T{}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func jsonText(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// courseExists reads the course's own row: no row means it is not this user's.
func courseExists(ctx context.Context, db tenant.DB, courseID int64) error {
	var one int
	err := db.QueryRow(ctx, `SELECT 1 FROM courses WHERE user_id = ?1 AND id = ?2`, courseID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// CourseInfo returns the course's information; a course nobody described
// yet has empty information. The caller checks that the course exists.
func (u *UserStore) CourseInfo(ctx context.Context, courseID int64) (CourseInfo, error) {
	var info CourseInfo
	var grading, meetings string
	err := u.db.QueryRow(ctx, `SELECT code, professor, overview, textbook, importance, grading, meetings FROM course_info WHERE user_id = ?1 AND course_id = ?2`, courseID).
		Scan(&info.Code, &info.Professor, &info.Overview, &info.Textbook, &info.Importance, &grading, &meetings)
	if errors.Is(err, sql.ErrNoRows) {
		return CourseInfo{Importance: DefaultImportance, Grading: []Grade{}, Meetings: []Meeting{}}, nil
	}
	if err != nil {
		return CourseInfo{}, err
	}
	info.Grading, info.Meetings = jsonList[Grade](grading), jsonList[Meeting](meetings)
	return info, nil
}

// DefaultImportance is the importance of a course nobody rated: the middle
// of 1 to 5.
const DefaultImportance = 3

// CourseImportance is how much one course matters to the student, 1 to 5.
type CourseImportance struct {
	CourseID   int64 `json:"course_id"`
	Importance int   `json:"importance"`
}

// SetImportances records the importance of courses, all or none, and returns
// what each was before. ErrNotFound when a course is not the user's.
func (u *UserStore) SetImportances(ctx context.Context, list []CourseImportance) ([]CourseImportance, error) {
	before := make([]CourseImportance, 0, len(list))
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		for _, c := range list {
			if err := courseExists(ctx, tx, c.CourseID); err != nil {
				return err
			}
			old := CourseImportance{CourseID: c.CourseID, Importance: DefaultImportance}
			err := tx.QueryRow(ctx, `SELECT importance FROM course_info WHERE user_id = ?1 AND course_id = ?2`, c.CourseID).Scan(&old.Importance)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			before = append(before, old)
			if _, err := tx.Exec(ctx, `INSERT INTO course_info (user_id, course_id, importance, updated_at) VALUES (?1, ?2, ?3, ?4)
				ON CONFLICT (user_id, course_id) DO UPDATE SET importance = excluded.importance, updated_at = excluded.updated_at`,
				c.CourseID, c.Importance, now()); err != nil {
				return err
			}
		}
		return nil
	})
	return before, err
}

func putInfo(ctx context.Context, tx tenant.DB, courseID int64, info CourseInfo) error {
	_, err := tx.Exec(ctx, `INSERT INTO course_info (user_id, course_id, code, professor, overview, textbook, importance, grading, meetings, updated_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10)
		ON CONFLICT (user_id, course_id) DO UPDATE SET code = excluded.code, professor = excluded.professor, overview = excluded.overview,
		textbook = excluded.textbook, importance = excluded.importance, grading = excluded.grading, meetings = excluded.meetings,
		updated_at = excluded.updated_at`,
		courseID, info.Code, info.Professor, info.Overview, info.Textbook, info.Importance, jsonText(info.Grading), jsonText(info.Meetings), now())
	return err
}

// CodedCourse is a course that has a course number.
type CodedCourse struct {
	ID       int64
	Name     string
	Code     string
	Meetings []Meeting
}

// CodedCourses returns the user's courses that have a course number, newest first.
func (u *UserStore) CodedCourses(ctx context.Context) ([]CodedCourse, error) {
	rows, err := u.db.Query(ctx, `SELECT c.id, c.name, i.code, i.meetings FROM courses c
		JOIN course_info i ON i.user_id = c.user_id AND i.course_id = c.id
		WHERE c.user_id = ?1 AND i.code != '' ORDER BY c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CodedCourse{}
	for rows.Next() {
		var c CodedCourse
		var meetings string
		if err := rows.Scan(&c.ID, &c.Name, &c.Code, &meetings); err != nil {
			return nil, err
		}
		c.Meetings = jsonList[Meeting](meetings)
		out = append(out, c)
	}
	return out, rows.Err()
}

// TimetableCourse is a subject of an imported timetable the student
// confirmed: a new course when CourseID is 0, else the course it updates.
type TimetableCourse struct {
	CourseID  int64     `json:"course_id"`
	Name      string    `json:"name"`
	Code      string    `json:"code"`
	Professor string    `json:"professor"`
	Meetings  []Meeting `json:"meetings"`
}

// TimetableApplied says what saving a timetable did.
type TimetableApplied struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
}

// ApplyTimetable saves the subjects of a timetable in one transaction. A new
// course gets its name, number, professor and class times; an existing one
// gets its number, professor and class times, and keeps its name and the rest
// of its information. Each takes the timetable's semester, when it is known
// (TermByEverytime). ErrNotFound when a course is not the user's, ErrLimit
// when the new courses do not fit under MaxCourses.
func (u *UserStore) ApplyTimetable(ctx context.Context, courses []TimetableCourse, term semester.Term) (TimetableApplied, error) {
	var out TimetableApplied
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		for _, c := range courses {
			id := c.CourseID
			if id == 0 {
				created, err := insertCourse(ctx, tx, c.Name)
				if err != nil {
					return err
				}
				id = created.ID
				out.Created++
			} else {
				if err := courseExists(ctx, tx, id); err != nil {
					return err
				}
				out.Updated++
			}
			if _, err := tx.Exec(ctx, `INSERT INTO course_info (user_id, course_id, code, professor, meetings, updated_at) VALUES (?1, ?2, ?3, ?4, ?5, ?6)
				ON CONFLICT (user_id, course_id) DO UPDATE SET code = excluded.code, professor = excluded.professor,
				meetings = excluded.meetings, updated_at = excluded.updated_at`,
				id, c.Code, c.Professor, jsonText(c.Meetings), now()); err != nil {
				return err
			}
			if term.Valid() {
				if err := setCourseTerm(ctx, tx, id, term, TermByEverytime); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return out, err
}

// Weeks returns the course's week table in order.
func (u *UserStore) Weeks(ctx context.Context, courseID int64) ([]Week, error) {
	return weeks(ctx, u.db, courseID)
}

func weeks(ctx context.Context, db tenant.DB, courseID int64) ([]Week, error) {
	rows, err := db.Query(ctx, `SELECT week, date, topic, question, material_ids FROM course_weeks WHERE user_id = ?1 AND course_id = ?2 ORDER BY week`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Week{}
	for rows.Next() {
		var w Week
		var ids string
		if err := rows.Scan(&w.Week, &w.Date, &w.Topic, &w.Question, &ids); err != nil {
			return nil, err
		}
		w.MaterialIDs = jsonList[int64](ids)
		out = append(out, w)
	}
	return out, rows.Err()
}

const eventColumns = `id, course_id, kind, title, date, time, scope_from, scope_to, scope_text, minutes, place, format, weight,
	source_url, source_title, source_at, edited, created_at`

func scanEvents(rows *sql.Rows, err error) ([]Event, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.CourseID, &e.Kind, &e.Title, &e.Date, &e.Time, &e.ScopeFrom, &e.ScopeTo, &e.ScopeText, &e.Minutes,
			&e.Place, &e.Format, &e.Weight, &e.SourceURL, &e.SourceTitle, &e.SourceAt, &e.Edited, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Events returns the course's events by date; undated ones last.
func (u *UserStore) Events(ctx context.Context, courseID int64) ([]Event, error) {
	return scanEvents(u.db.Query(ctx, `SELECT `+eventColumns+` FROM course_events WHERE user_id = ?1 AND course_id = ?2
		ORDER BY date = '', date, time, id`, courseID))
}

// AllEvents returns the events of every course of the user.
func (u *UserStore) AllEvents(ctx context.Context) ([]Event, error) {
	return scanEvents(u.db.Query(ctx, `SELECT `+eventColumns+` FROM course_events WHERE user_id = ?1 ORDER BY date = '', date, time, id`))
}

// AddEvent adds an event to the user's course and returns it with its ID.
// ErrNotFound when the course is not the user's.
func (u *UserStore) AddEvent(ctx context.Context, courseID int64, e Event) (Event, error) {
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := courseExists(ctx, tx, courseID); err != nil {
			return err
		}
		var err error
		e.ID, err = insertEvent(ctx, tx, courseID, e)
		return err
	})
	e.CourseID = courseID
	return e, err
}

// ProposeEventDate records a new date for the user's event for the student
// to accept or reject, as a syllabus uploaded again does; the event keeps its
// date until then. It returns whether a change waits: not when the event has
// that date already. ErrNotFound when there is no such event.
func (u *UserStore) ProposeEventDate(ctx context.Context, eventID int64, date, clock, source string) (bool, error) {
	waits := false
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var e Event
		err := tx.QueryRow(ctx, `SELECT course_id, title, date, time FROM course_events WHERE user_id = ?1 AND id = ?2`, eventID).
			Scan(&e.CourseID, &e.Title, &e.Date, &e.Time)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		waits = date != e.Date || clock != e.Time
		return propose(ctx, tx, e.CourseID, Change{Source: source, EventID: eventID, Title: e.Title, OldDate: e.Date, OldTime: e.Time, NewDate: date, NewTime: clock})
	})
	return waits, err
}

func insertEvent(ctx context.Context, tx tenant.DB, courseID int64, e Event) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO course_events (user_id, course_id, kind, title, date, time, scope_from, scope_to, scope_text, minutes,
		place, format, weight, source_url, source_title, source_at, edited, created_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18) RETURNING id`,
		courseID, e.Kind, e.Title, e.Date, e.Time, e.ScopeFrom, e.ScopeTo, e.ScopeText, e.Minutes,
		e.Place, e.Format, e.Weight, e.SourceURL, e.SourceTitle, e.SourceAt, e.Edited, now()).Scan(&id)
	return id, err
}

// AddWeekMaterial puts a material in a week of the course's table (1 to
// 30), adding the week when the table lacks it; one there already stays
// once.
func (u *UserStore) AddWeekMaterial(ctx context.Context, courseID int64, week int, materialID int64) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		var ids string
		err := tx.QueryRow(ctx, `SELECT material_ids FROM course_weeks WHERE user_id = ?1 AND course_id = ?2 AND week = ?3`, courseID, week).Scan(&ids)
		if errors.Is(err, sql.ErrNoRows) {
			if err := courseExists(ctx, tx, courseID); err != nil {
				return err
			}
			return putWeek(ctx, tx, courseID, Week{Week: week, MaterialIDs: []int64{materialID}})
		}
		if err != nil {
			return err
		}
		list := jsonList[int64](ids)
		if slices.Contains(list, materialID) {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE course_weeks SET material_ids = ?4 WHERE user_id = ?1 AND course_id = ?2 AND week = ?3`,
			courseID, week, jsonText(append(list, materialID)))
		return err
	})
}

func putWeek(ctx context.Context, tx tenant.DB, courseID int64, w Week) error {
	ids := w.MaterialIDs
	if ids == nil {
		ids = []int64{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO course_weeks (user_id, course_id, week, date, topic, question, material_ids) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)
		ON CONFLICT (user_id, course_id, week) DO UPDATE SET date = excluded.date, topic = excluded.topic,
		question = excluded.question, material_ids = excluded.material_ids`,
		courseID, w.Week, w.Date, w.Topic, w.Question, jsonText(ids))
	return err
}

// SaveCourse replaces the course's information, week table and events with
// what the student edited: events with an ID are updated, those without are
// added, and those left out are deleted with their part of the plan. An
// event added here, or one whose values the student changed, is marked as
// edited by hand; the notice an event's values came from stays named.
func (u *UserStore) SaveCourse(ctx context.Context, courseID int64, s Syllabus) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := courseExists(ctx, tx, courseID); err != nil {
			return err
		}
		if err := putInfo(ctx, tx, courseID, s.CourseInfo); err != nil {
			return err
		}
		weekNumbers := []int{}
		for _, w := range s.Weeks {
			if err := putWeek(ctx, tx, courseID, w); err != nil {
				return err
			}
			weekNumbers = append(weekNumbers, w.Week)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM course_weeks WHERE user_id = ?1 AND course_id = ?2 AND week NOT IN (SELECT value FROM json_each(?3))`,
			courseID, jsonText(weekNumbers)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM course_changes WHERE user_id = ?1 AND course_id = ?2 AND event_id IS NULL AND status = 'pending'
			AND week NOT IN (SELECT value FROM json_each(?3))`, courseID, jsonText(weekNumbers)); err != nil {
			return err
		}
		keep := []int64{}
		for _, e := range s.Events {
			if e.ID > 0 {
				keep = append(keep, e.ID)
			}
		}
		saved, err := scanEvents(tx.Query(ctx, `SELECT `+eventColumns+` FROM course_events WHERE user_id = ?1 AND course_id = ?2`, courseID))
		if err != nil {
			return err
		}
		old := map[int64]Event{}
		for _, e := range saved {
			old[e.ID] = e
		}
		if _, err := tx.Exec(ctx, `DELETE FROM course_events WHERE user_id = ?1 AND course_id = ?2 AND id NOT IN (SELECT value FROM json_each(?3))`,
			courseID, jsonText(keep)); err != nil {
			return err
		}
		// The materials of a deleted event go with none.
		if _, err := tx.Exec(ctx, `UPDATE materials SET event_id = 0, event_by = '' WHERE user_id = ?1 AND course_id = ?2 AND event_id != 0
			AND event_id NOT IN (SELECT value FROM json_each(?3))`, courseID, jsonText(keep)); err != nil {
			return err
		}
		for _, e := range s.Events {
			was, ok := old[e.ID]
			if e.ID == 0 {
				e.Edited, e.SourceURL, e.SourceTitle, e.SourceAt = true, "", "", ""
				if _, err := insertEvent(ctx, tx, courseID, e); err != nil {
					return err
				}
				continue
			}
			if !ok {
				return ErrNotFound
			}
			edited := was.Edited || handValues(e) != handValues(was)
			if _, err := tx.Exec(ctx, `UPDATE course_events SET kind = ?4, title = ?5, date = ?6, time = ?7, scope_from = ?8, scope_to = ?9, scope_text = ?10, minutes = ?11,
				place = ?12, format = ?13, weight = ?14, edited = ?15 WHERE user_id = ?1 AND course_id = ?2 AND id = ?3`,
				courseID, e.ID, e.Kind, e.Title, e.Date, e.Time, e.ScopeFrom, e.ScopeTo, e.ScopeText, e.Minutes, e.Place, e.Format, e.Weight, edited); err != nil {
				return err
			}
		}
		return nil
	})
}

// matchKey is how an extracted event is recognized as one the course already
// has: the same kind and the same title, ignoring case and spaces.
func matchKey(kind, title string) string {
	return kind + "\x00" + strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, title)
}

// propose records a date change for the student to decide on, replacing a
// change still pending for the same target.
func propose(ctx context.Context, tx tenant.DB, courseID int64, c Change) error {
	var event any
	if c.EventID > 0 {
		event = c.EventID
	}
	if _, err := tx.Exec(ctx, `DELETE FROM course_changes WHERE user_id = ?1 AND course_id = ?2 AND status = 'pending'
		AND event_id IS ?3 AND week = ?4`, courseID, event, c.Week); err != nil {
		return err
	}
	if c.NewDate == c.OldDate && c.NewTime == c.OldTime {
		return nil // the same date again: nothing to decide
	}
	_, err := tx.Exec(ctx, `INSERT INTO course_changes (user_id, course_id, event_id, week, title, old_date, old_time, new_date, new_time, source, created_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)`, courseID, event, c.Week, c.Title, c.OldDate, c.OldTime, c.NewDate, c.NewTime, c.Source, now())
	return err
}

// ApplySyllabus saves an extracted syllabus the student confirmed. The
// course information (with the importance the student chose on the confirm
// screen) and the texts of the week table are taken as they are.
// A date is never overwritten: where the course already has a different date
// for an event or a week, a change waits for the student instead. Events not
// in s stay.
func (u *UserStore) ApplySyllabus(ctx context.Context, courseID int64, s Syllabus, source string) (Applied, error) {
	var out Applied
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := courseExists(ctx, tx, courseID); err != nil {
			return err
		}
		if err := putInfo(ctx, tx, courseID, s.CourseInfo); err != nil {
			return err
		}
		existing, err := weeks(ctx, tx, courseID)
		if err != nil {
			return err
		}
		byWeek := map[int]Week{}
		for _, w := range existing {
			byWeek[w.Week] = w
		}
		for _, w := range s.Weeks {
			old, ok := byWeek[w.Week]
			if !ok {
				if err := putWeek(ctx, tx, courseID, w); err != nil {
					return err
				}
				out.WeeksAdded++
				continue
			}
			next := old
			if w.Topic != "" {
				next.Topic = w.Topic
			}
			if w.Question != "" {
				next.Question = w.Question
			}
			if old.Date == "" {
				next.Date = w.Date
			} else if w.Date != "" {
				if w.Date != old.Date {
					out.Proposed++
				}
				if err := propose(ctx, tx, courseID, Change{Source: source, Week: w.Week, Title: weekTitle(w.Week, next.Topic), OldDate: old.Date, NewDate: w.Date}); err != nil {
					return err
				}
			}
			if err := putWeek(ctx, tx, courseID, next); err != nil {
				return err
			}
		}

		events, err := scanEvents(tx.Query(ctx, `SELECT `+eventColumns+` FROM course_events WHERE user_id = ?1 AND course_id = ?2 ORDER BY id`, courseID))
		if err != nil {
			return err
		}
		used := map[int64]bool{}
		for _, e := range s.Events {
			key := matchKey(e.Kind, e.Title)
			var old *Event
			for i := range events {
				if !used[events[i].ID] && matchKey(events[i].Kind, events[i].Title) == key {
					old = &events[i]
					break
				}
			}
			if old == nil {
				e.Edited, e.SourceURL, e.SourceTitle, e.SourceAt = false, "", "", ""
				if _, err := insertEvent(ctx, tx, courseID, e); err != nil {
					return err
				}
				out.EventsAdded++
				continue
			}
			used[old.ID] = true
			date, clock := old.Date, old.Time
			if old.Date == "" {
				date, clock = e.Date, e.Time
			} else if e.Date != "" {
				newTime := e.Time
				if newTime == "" {
					newTime = old.Time
				}
				if e.Date != old.Date || newTime != old.Time {
					out.Proposed++
				}
				if err := propose(ctx, tx, courseID, Change{Source: source, EventID: old.ID, Title: old.Title, OldDate: old.Date, OldTime: old.Time, NewDate: e.Date, NewTime: newTime}); err != nil {
					return err
				}
			}
			scopeFrom, scopeTo, scopeText, minutes := old.ScopeFrom, old.ScopeTo, old.ScopeText, old.Minutes
			if e.ScopeFrom > 0 {
				scopeFrom, scopeTo = e.ScopeFrom, e.ScopeTo
			}
			if e.ScopeText != "" {
				scopeText = e.ScopeText
			}
			if e.Minutes > 0 {
				minutes = e.Minutes
			}
			if _, err := tx.Exec(ctx, `UPDATE course_events SET date = ?4, time = ?5, scope_from = ?6, scope_to = ?7, scope_text = ?8, minutes = ?9
				WHERE user_id = ?1 AND course_id = ?2 AND id = ?3`, courseID, old.ID, date, clock, scopeFrom, scopeTo, scopeText, minutes); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func weekTitle(week int, topic string) string {
	title := strings.TrimSpace(topic)
	if title == "" {
		title = "주차"
	}
	return strconv.Itoa(week) + "주차 · " + title
}

// Changes returns the course's date changes still waiting for the student.
func (u *UserStore) Changes(ctx context.Context, courseID int64) ([]Change, error) {
	rows, err := u.db.Query(ctx, `SELECT id, course_id, COALESCE(event_id, 0), week, title, old_date, old_time, new_date, new_time, source, status, created_at
		FROM course_changes WHERE user_id = ?1 AND course_id = ?2 AND status = 'pending' ORDER BY id`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		var c Change
		if err := rows.Scan(&c.ID, &c.CourseID, &c.EventID, &c.Week, &c.Title, &c.OldDate, &c.OldTime, &c.NewDate, &c.NewTime, &c.Source, &c.Status, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DecideChange accepts a pending change, which moves the date of its event
// or week, or rejects it, which leaves the date as it is. ErrNotFound when
// there is no such pending change of the user. It returns the course.
func (u *UserStore) DecideChange(ctx context.Context, id int64, accept bool) (int64, error) {
	var courseID int64
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var c Change
		err := tx.QueryRow(ctx, `SELECT course_id, COALESCE(event_id, 0), week, new_date, new_time FROM course_changes
			WHERE user_id = ?1 AND id = ?2 AND status = 'pending'`, id).Scan(&c.CourseID, &c.EventID, &c.Week, &c.NewDate, &c.NewTime)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		courseID = c.CourseID
		status := "rejected"
		if accept {
			status = "accepted"
			if c.EventID > 0 {
				_, err = tx.Exec(ctx, `UPDATE course_events SET date = ?3, time = ?4 WHERE user_id = ?1 AND id = ?2`, c.EventID, c.NewDate, c.NewTime)
			} else {
				_, err = tx.Exec(ctx, `UPDATE course_weeks SET date = ?4 WHERE user_id = ?1 AND course_id = ?2 AND week = ?3`, c.CourseID, c.Week, c.NewDate)
			}
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE course_changes SET status = ?3, decided_at = ?4 WHERE user_id = ?1 AND id = ?2`, id, status, now())
		return err
	})
	return courseID, err
}

// Import is an uploaded syllabus or timetable waiting to be read.
type Import struct {
	ID        int64
	CourseID  int64
	Name      string
	Kind      string // "pdf", "text" or "image"
	MediaType string
	Text      string
	Data      []byte
	Tokens    int
	CreatedAt int64
}

// MaxImportsPerCourse is how many uploads of a course are kept; adding one
// more drops the oldest.
const MaxImportsPerCourse = 5

// AddImport keeps an upload for extraction. ErrNotFound when the course is not the user's.
func (u *UserStore) AddImport(ctx context.Context, courseID int64, in Import) (Import, error) {
	in.CourseID = courseID
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := courseExists(ctx, tx, courseID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO course_imports (user_id, course_id, name, kind, media_type, text, data, tokens, created_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9) RETURNING id, created_at`,
			courseID, in.Name, in.Kind, in.MediaType, in.Text, in.Data, in.Tokens, now()).Scan(&in.ID, &in.CreatedAt); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM course_imports WHERE user_id = ?1 AND course_id = ?2 AND id NOT IN
			(SELECT id FROM course_imports WHERE user_id = ?1 AND course_id = ?2 ORDER BY id DESC LIMIT ?3)`, courseID, MaxImportsPerCourse)
		return err
	})
	if err != nil {
		return Import{}, err
	}
	in.Text, in.Data = "", nil
	return in, nil
}

// Import returns an upload of the user's course with its content.
func (u *UserStore) Import(ctx context.Context, courseID, id int64) (Import, error) {
	im := Import{ID: id, CourseID: courseID}
	err := u.db.QueryRow(ctx, `SELECT name, kind, media_type, text, data, tokens, created_at FROM course_imports
		WHERE user_id = ?1 AND course_id = ?2 AND id = ?3`, courseID, id).
		Scan(&im.Name, &im.Kind, &im.MediaType, &im.Text, &im.Data, &im.Tokens, &im.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Import{}, ErrNotFound
	}
	return im, err
}

// Block is a weekly time the planner leaves free of study. Days is a bit set
// of weekdays, bit 0 Sunday; times are minutes after midnight, and an End
// before Start runs past midnight.
type Block struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"` // "sleep", "work" or "other"
	Days  int    `json:"days"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// PlannerSettings bound the day the planner fills.
type PlannerSettings struct {
	DayStart int `json:"day_start"` // minutes after midnight
	DayEnd   int `json:"day_end"`
	DailyMax int `json:"daily_max"` // minutes of study a day at most
}

// DefaultPlannerSettings hold until the student saves their own.
var DefaultPlannerSettings = PlannerSettings{DayStart: 9 * 60, DayEnd: 23 * 60, DailyMax: 240}

// PlannerSettings returns the user's settings.
func (u *UserStore) PlannerSettings(ctx context.Context) (PlannerSettings, error) {
	s := DefaultPlannerSettings
	err := u.db.QueryRow(ctx, `SELECT day_start, day_end, daily_max FROM planner_settings WHERE user_id = ?1`).Scan(&s.DayStart, &s.DayEnd, &s.DailyMax)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultPlannerSettings, nil
	}
	return s, err
}

// Blocks returns the user's blocked times.
func (u *UserStore) Blocks(ctx context.Context) ([]Block, error) {
	rows, err := u.db.Query(ctx, `SELECT id, label, kind, days, start_min, end_min FROM blocked_times WHERE user_id = ?1 ORDER BY start_min, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Block{}
	for rows.Next() {
		var b Block
		if err := rows.Scan(&b.ID, &b.Label, &b.Kind, &b.Days, &b.Start, &b.End); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// MaxBlocks is how many blocked times one account may have.
const MaxBlocks = 50

// SaveTime replaces the user's settings and blocked times.
func (u *UserStore) SaveTime(ctx context.Context, s PlannerSettings, blocks []Block) error {
	if len(blocks) > MaxBlocks {
		return ErrLimit
	}
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		if _, err := tx.Exec(ctx, `INSERT INTO planner_settings (user_id, day_start, day_end, daily_max, updated_at) VALUES (?1, ?2, ?3, ?4, ?5)
			ON CONFLICT (user_id) DO UPDATE SET day_start = excluded.day_start, day_end = excluded.day_end,
			daily_max = excluded.daily_max, updated_at = excluded.updated_at`, s.DayStart, s.DayEnd, s.DailyMax, now()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM blocked_times WHERE user_id = ?1`); err != nil {
			return err
		}
		for _, b := range blocks {
			if _, err := tx.Exec(ctx, `INSERT INTO blocked_times (user_id, label, kind, days, start_min, end_min, created_at) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`,
				b.Label, b.Kind, b.Days, b.Start, b.End, now()); err != nil {
				return err
			}
		}
		return nil
	})
}

// PlanItem is one stretch of the plan.
type PlanItem struct {
	ID       int64  `json:"id"`
	CourseID int64  `json:"course_id"`
	EventID  int64  `json:"event_id"`
	Task     string `json:"task"`
	Kind     string `json:"kind"` // "study" or "assignment"
	Title    string `json:"title"`
	Date     string `json:"date"`
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Done     bool   `json:"done"`
}

// Unplaced is a task the last run of the planner found no time for.
type Unplaced struct {
	CourseID int64  `json:"course_id"`
	EventID  int64  `json:"event_id"`
	Title    string `json:"title"`
	Minutes  int    `json:"minutes"`
	Due      string `json:"due"`
}

const itemColumns = `id, course_id, event_id, task, kind, title, date, start_min, end_min, done`

func scanItems(rows *sql.Rows, err error) ([]PlanItem, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanItem{}
	for rows.Next() {
		var p PlanItem
		if err := rows.Scan(&p.ID, &p.CourseID, &p.EventID, &p.Task, &p.Kind, &p.Title, &p.Date, &p.Start, &p.End, &p.Done); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PlanItems returns the plan from one day to another, both included.
func (u *UserStore) PlanItems(ctx context.Context, from, to string) ([]PlanItem, error) {
	return scanItems(u.db.Query(ctx, `SELECT `+itemColumns+` FROM plan_items
		WHERE user_id = ?1 AND date BETWEEN ?2 AND ?3 ORDER BY date, start_min, id`, from, to))
}

// DoneItems returns every stretch of the plan that was checked off.
func (u *UserStore) DoneItems(ctx context.Context) ([]PlanItem, error) {
	return scanItems(u.db.Query(ctx, `SELECT `+itemColumns+` FROM plan_items WHERE user_id = ?1 AND done = 1 ORDER BY date, start_min, id`))
}

// PlanState is what the last run of the planner left besides the plan.
type PlanState struct {
	BuiltOn  string     `json:"built_on"`
	Unplaced []Unplaced `json:"unplaced"`
	// Missed counts stretches before today that were not checked off and are
	// waiting to be planned again.
	Missed int `json:"missed"`
}

// PlanState reports the state of the plan as of today.
func (u *UserStore) PlanState(ctx context.Context, today string) (PlanState, error) {
	st := PlanState{Unplaced: []Unplaced{}}
	var unplaced string
	err := u.db.QueryRow(ctx, `SELECT built_on, unplaced FROM planner_settings WHERE user_id = ?1`).Scan(&st.BuiltOn, &unplaced)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PlanState{}, err
	}
	if err == nil {
		st.Unplaced = jsonList[Unplaced](unplaced)
	}
	err = u.db.QueryRow(ctx, `SELECT COUNT(DISTINCT task) FROM plan_items WHERE user_id = ?1 AND done = 0 AND date < ?2`, today).Scan(&st.Missed)
	return st, err
}

// ReplacePlan swaps every stretch not yet done for items, in one
// transaction, and records what could not be placed. A replan after an
// importance change can no longer be undone.
func (u *UserStore) ReplacePlan(ctx context.Context, today string, items []PlanItem, unplaced []Unplaced) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		if _, err := tx.Exec(ctx, `DELETE FROM plan_undo WHERE user_id = ?1`); err != nil {
			return err
		}
		return replacePlan(ctx, tx, today, items, unplaced)
	})
}

// planUndo is the plan a replan after an importance change replaced, with
// the importance of the courses before the change.
type planUndo struct {
	Importance []CourseImportance `json:"importance"`
	Items      []PlanItem         `json:"items"`
	Unplaced   []Unplaced         `json:"unplaced"`
	BuiltOn    string             `json:"built_on"`
}

// ReplacePlanForImportance is ReplacePlan after the importance of courses
// changed from before: it keeps the plan it replaces so that UndoImportance
// can put it back once.
func (u *UserStore) ReplacePlanForImportance(ctx context.Context, today string, items []PlanItem, unplaced []Unplaced, before []CourseImportance) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		old := planUndo{Importance: before}
		var err error
		if old.Items, err = scanItems(tx.Query(ctx, `SELECT `+itemColumns+` FROM plan_items WHERE user_id = ?1 AND done = 0 ORDER BY date, start_min, id`)); err != nil {
			return err
		}
		var unplacedText string
		err = tx.QueryRow(ctx, `SELECT built_on, unplaced FROM planner_settings WHERE user_id = ?1`).Scan(&old.BuiltOn, &unplacedText)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		old.Unplaced = jsonList[Unplaced](unplacedText)
		if _, err := tx.Exec(ctx, `INSERT INTO plan_undo (user_id, before, created_at) VALUES (?1, ?2, ?3)
			ON CONFLICT (user_id) DO UPDATE SET before = excluded.before, created_at = excluded.created_at`, jsonText(old), now()); err != nil {
			return err
		}
		return replacePlan(ctx, tx, today, items, unplaced)
	})
}

// UndoImportance puts back the importance of the courses and the plan from
// before the last replan after an importance change, once. What was checked
// off since stays done and is not planned again, and the stretches of an
// event or a course deleted since are left out. ErrNotFound when there is
// nothing to undo: no such replan, or the plan was made again since.
func (u *UserStore) UndoImportance(ctx context.Context) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		var raw string
		err := tx.QueryRow(ctx, `SELECT before FROM plan_undo WHERE user_id = ?1`).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var old planUndo
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return err
		}
		for _, c := range old.Importance {
			if _, err := tx.Exec(ctx, `UPDATE course_info SET importance = ?3, updated_at = ?4 WHERE user_id = ?1 AND course_id = ?2`,
				c.CourseID, c.Importance, now()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM plan_items WHERE user_id = ?1 AND done = 0`); err != nil {
			return err
		}
		for _, p := range old.Items {
			if _, err := tx.Exec(ctx, `INSERT INTO plan_items (user_id, course_id, event_id, task, kind, title, date, start_min, end_min)
				SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9
				WHERE EXISTS (SELECT 1 FROM course_events WHERE user_id = ?1 AND course_id = ?2 AND id = ?3)
				AND NOT EXISTS (SELECT 1 FROM plan_items WHERE user_id = ?1 AND task = ?4 AND done = 1)`,
				p.CourseID, p.EventID, p.Task, p.Kind, p.Title, p.Date, p.Start, p.End); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE planner_settings SET unplaced = ?2, built_on = ?3 WHERE user_id = ?1`,
			jsonText(old.Unplaced), old.BuiltOn); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM plan_undo WHERE user_id = ?1`)
		return err
	})
}

func replacePlan(ctx context.Context, tx tenant.DB, today string, items []PlanItem, unplaced []Unplaced) error {
	if unplaced == nil {
		unplaced = []Unplaced{}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM plan_items WHERE user_id = ?1 AND done = 0`); err != nil {
		return err
	}
	for _, p := range items {
		if _, err := tx.Exec(ctx, `INSERT INTO plan_items (user_id, course_id, event_id, task, kind, title, date, start_min, end_min) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`,
			p.CourseID, p.EventID, p.Task, p.Kind, p.Title, p.Date, p.Start, p.End); err != nil {
			return err
		}
	}
	d := DefaultPlannerSettings
	_, err := tx.Exec(ctx, `INSERT INTO planner_settings (user_id, day_start, day_end, daily_max, unplaced, built_on, updated_at) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)
		ON CONFLICT (user_id) DO UPDATE SET unplaced = excluded.unplaced, built_on = excluded.built_on`,
		d.DayStart, d.DayEnd, d.DailyMax, jsonText(unplaced), today, now())
	return err
}

// SetDone checks off or reopens the task of a plan item: every stretch of
// that task changes together. ErrNotFound when the item is not the user's.
func (u *UserStore) SetDone(ctx context.Context, itemID int64, done bool) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		var task string
		err := tx.QueryRow(ctx, `SELECT task FROM plan_items WHERE user_id = ?1 AND id = ?2`, itemID).Scan(&task)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		doneAt := int64(0)
		if done {
			doneAt = now()
		}
		_, err = tx.Exec(ctx, `UPDATE plan_items SET done = ?3, done_at = ?4 WHERE user_id = ?1 AND task = ?2`, task, done, doneAt)
		return err
	})
}
