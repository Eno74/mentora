package study

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"

	"harness/internal/study/planner"
	"harness/internal/study/store"
)

// How much study a course's importance (1 to 5) asks for: minutes per unit
// of an exam's scope, and how many days before the exam the units are spread
// over. 1, 3 and 5 are 45 minutes from a week before, an hour from two weeks
// before and an hour and a half from three weeks before; 2 and 4 lie between.
// web/src/pages/Importance.tsx tells the student the same numbers.
type effort struct{ unit, window int }

var efforts = [6]effort{1: {45, 7}, 2: {50, 10}, 3: {60, 14}, 4: {75, 18}, 5: {90, 21}}

// When there is not time for every unit, a unit may be cut to a third of its
// minutes; an assignment's pieces are not cut.
const leastShare = 3

const (
	assignmentMinutes = 120 // an assignment without the student's estimate
	assignmentPiece   = 60  // an assignment is worked on in pieces of this
	assignmentWindow  = 7
	examDefaultUnits  = 3 // units of an exam whose scope is not known
)

// unit is a part of an exam's scope. Name is what it is known by from one
// plan to the next; Title adds the pages of the lecture PDFs its week went
// through (store.WeekPages), and Pages counts them, 0 when not known.
type unit struct {
	Name, Title string
	Pages       int
}

// unitsOf names the units of an exam's scope: the weeks of its range that
// have a topic or pages of a lecture PDF that runs over weeks, else the
// parts of its scope text, else a few review units.
func unitsOf(e store.Event, weeks []store.Week, pages []store.WeekPages, names map[int64]string) []unit {
	var units []unit
	if e.ScopeFrom > 0 {
		for _, w := range weeks {
			if w.Week < e.ScopeFrom || w.Week > e.ScopeTo {
				continue
			}
			u := unit{Name: fmt.Sprintf("%d주차", w.Week)}
			if w.Topic != "" {
				u.Name += " · " + w.Topic
			}
			var parts []string
			for _, p := range pages {
				if p.Week == w.Week {
					parts = append(parts, fmt.Sprintf("%s p.%d–%d", strings.TrimSuffix(names[p.MaterialID], ".pdf"), p.From, p.To))
					u.Pages += p.To - p.From + 1
				}
			}
			if w.Topic == "" && u.Pages == 0 {
				continue
			}
			u.Title = u.Name
			if len(parts) > 0 {
				u.Title += " · " + strings.Join(parts, ", ")
			}
			units = append(units, u)
		}
	}
	if len(units) == 0 && e.ScopeText != "" {
		for _, part := range strings.FieldsFunc(e.ScopeText, func(r rune) bool { return r == '\n' || r == ',' || r == ';' || r == '·' }) {
			if part = strings.TrimSpace(part); part != "" {
				units = append(units, unit{Name: part, Title: part})
			}
		}
	}
	if len(units) == 0 {
		n := examDefaultUnits
		if e.Kind == "quiz" {
			n = 1
		}
		for i := 1; i <= n; i++ {
			name := fmt.Sprintf("범위 복습 %d/%d", i, n)
			units = append(units, unit{Name: name, Title: name})
		}
	}
	return units
}

// unitMinutes is the study time of each unit: base minutes for an average
// unit, more for a week that went through more pages than the average of
// the units whose pages are known, less for one with fewer (half to twice
// base, in steps of 5 minutes).
func unitMinutes(units []unit, base int) []int {
	total, known := 0, 0
	for _, u := range units {
		if u.Pages > 0 {
			total += u.Pages
			known++
		}
	}
	out := make([]int, len(units))
	for i, u := range units {
		out[i] = base
		if u.Pages > 0 {
			share := min(max(float64(u.Pages)*float64(known)/float64(total), 0.5), 2)
			out[i] = max(5, int(math.Round(float64(base)*share/5))*5)
		}
	}
	return out
}

// deadlines turns the events of the user's courses into the planner's
// deadlines, leaving out every part whose key is in done.
func deadlines(today planner.Day, courses []courseData, done map[string]bool) []planner.Deadline {
	var out []planner.Deadline
	for _, c := range courses {
		eff := efforts[c.info.Importance]
		for _, e := range c.events {
			date, ok := planner.ParseDay(e.Date)
			if !ok || date < today {
				continue
			}
			d := planner.Deadline{CourseID: c.id, EventID: e.ID, Title: e.Title, Last: date - 1, Importance: c.info.Importance}
			prefix := fmt.Sprintf("e%d:", e.ID)
			switch e.Kind {
			case "exam", "quiz":
				if date == today {
					continue // the day of the exam itself is not for study units
				}
				d.Kind, d.Window = "study", eff.window
				seen := map[string]int{}
				units := unitsOf(e, c.weeks, c.pages, c.names)
				minutes := unitMinutes(units, eff.unit)
				for i, u := range units {
					key := prefix + u.Name
					if seen[u.Name]++; seen[u.Name] > 1 {
						key += fmt.Sprintf("#%d", seen[u.Name])
					}
					d.Parts = append(d.Parts, planner.Part{Key: key, Title: u.Title, Minutes: minutes[i], Least: minutes[i] / leastShare})
				}
			case "assignment":
				d.Kind, d.Window = "assignment", assignmentWindow
				if d.Last < today {
					d.Last = today // due today: today is all there is
				}
				total := e.Minutes
				if total <= 0 {
					total = assignmentMinutes
				}
				n := (total + assignmentPiece - 1) / assignmentPiece
				for i := range n {
					minutes := min(assignmentPiece, total-i*assignmentPiece)
					d.Parts = append(d.Parts, planner.Part{Key: fmt.Sprintf("%sp%d/%d", prefix, i+1, n), Title: fmt.Sprintf("%d/%d", i+1, n), Minutes: minutes})
				}
			default:
				continue
			}
			d.Parts = slices.DeleteFunc(d.Parts, func(p planner.Part) bool { return done[p.Key] })
			if len(d.Parts) > 0 {
				out = append(out, d)
			}
		}
	}
	return out
}

type courseData struct {
	id     int64
	name   string
	info   store.CourseInfo
	weeks  []store.Week
	events []store.Event
	// pages are the pages of lecture PDFs each week went through, and names
	// the names of the course's materials.
	pages []store.WeekPages
	names map[int64]string
}

// freeTime returns the planner's view of a day: the study window of the
// settings minus the blocked times, the classes and the stretches already
// done, and on today minus what has passed.
func freeTime(settings store.PlannerSettings, blocks []store.Block, courses []courseData, done []store.PlanItem, today planner.Day, now int) func(planner.Day) []planner.Span {
	busyOn := map[string][]planner.Span{}
	for _, p := range done {
		busyOn[p.Date] = append(busyOn[p.Date], planner.Span{Start: p.Start, End: p.End})
	}
	return func(d planner.Day) []planner.Span {
		wd := d.Weekday()
		busy := busyOn[d.String()]
		for _, b := range blocks {
			if b.End > b.Start {
				if b.Days&(1<<wd) != 0 {
					busy = append(busy, planner.Span{Start: b.Start, End: b.End})
				}
				continue
			}
			// Past midnight: the evening of its own days and the morning after.
			if b.Days&(1<<wd) != 0 {
				busy = append(busy, planner.Span{Start: b.Start, End: 24 * 60})
			}
			if b.Days&(1<<((wd+6)%7)) != 0 {
				busy = append(busy, planner.Span{Start: 0, End: b.End})
			}
		}
		for _, c := range courses {
			for _, m := range c.info.Meetings {
				if m.Weekday == wd {
					start, _ := clockMinutes(m.Start)
					end, _ := clockMinutes(m.End)
					busy = append(busy, planner.Span{Start: start, End: end})
				}
			}
		}
		if d == today {
			busy = append(busy, planner.Span{Start: 0, End: now})
		}
		return planner.Subtract([]planner.Span{{Start: settings.DayStart, End: settings.DayEnd}}, busy)
	}
}

// PlanProposal is a new plan before it is saved: every stretch from today,
// the stretches of the old plan that were missed, what found no time, and
// each course's share.
type PlanProposal struct {
	Today    string           `json:"today"`
	Items    []store.PlanItem `json:"items"`
	Missed   []store.PlanItem `json:"missed"`
	Unplaced []store.Unplaced `json:"unplaced"`
	Courses  []PlanCourse     `json:"courses"`
}

// PlanCourse is one course's share of a plan, in minutes of work not done
// yet: what its importance asks for, what the new plan gives it (less when
// time is short), and what the saved plan gave it.
type PlanCourse struct {
	CourseID   int64 `json:"course_id"`
	Importance int   `json:"importance"`
	Wanted     int   `json:"wanted"`
	Planned    int   `json:"planned"`
	Saved      int   `json:"saved"`
}

// ProposePlan makes the plan from today on without saving it. today is the
// student's date and now the minutes of the day already gone. Parts checked
// off stay done; everything else, including what was planned for a day that
// passed without being checked off, is placed again in the days left.
func (s *Service) ProposePlan(ctx context.Context, us *store.UserStore, today string, now int) (PlanProposal, error) {
	day, ok := planner.ParseDay(today)
	if !ok || now < 0 || now > 24*60 {
		return PlanProposal{}, problem(http.StatusBadRequest, "invalid_request", "today must be YYYY-MM-DD and now the minutes of the day.")
	}
	courses, err := us.Courses(ctx)
	if err != nil {
		return PlanProposal{}, err
	}
	all, err := us.AllEvents(ctx)
	if err != nil {
		return PlanProposal{}, err
	}
	data := make([]courseData, 0, len(courses))
	for _, c := range courses {
		cd := courseData{id: c.ID, name: c.Name}
		if cd.info, err = us.CourseInfo(ctx, c.ID); err != nil {
			return PlanProposal{}, err
		}
		if cd.weeks, err = us.Weeks(ctx, c.ID); err != nil {
			return PlanProposal{}, err
		}
		if cd.pages, err = us.CourseWeekPages(ctx, c.ID); err != nil {
			return PlanProposal{}, err
		}
		if len(cd.pages) > 0 {
			materials, err := us.Materials(ctx, c.ID)
			if err != nil {
				return PlanProposal{}, err
			}
			cd.names = map[int64]string{}
			for _, m := range materials {
				cd.names[m.ID] = m.Name
			}
		}
		for _, e := range all {
			if e.CourseID == c.ID {
				cd.events = append(cd.events, e)
			}
		}
		data = append(data, cd)
	}
	settings, err := us.PlannerSettings(ctx)
	if err != nil {
		return PlanProposal{}, err
	}
	blocks, err := us.Blocks(ctx)
	if err != nil {
		return PlanProposal{}, err
	}
	done, err := us.DoneItems(ctx)
	if err != nil {
		return PlanProposal{}, err
	}
	doneKeys := map[string]bool{}
	for _, p := range done {
		doneKeys[p.Task] = true
	}
	res := planner.Schedule(planner.Input{
		Today:     day,
		Deadlines: deadlines(day, data, doneKeys),
		Free:      freeTime(settings, blocks, data, done, day, now),
		DailyMax:  settings.DailyMax,
	})
	out := PlanProposal{Today: today, Items: []store.PlanItem{}, Unplaced: []store.Unplaced{}, Courses: make([]PlanCourse, len(data))}
	share := map[int64]*PlanCourse{}
	for i, c := range data {
		out.Courses[i] = PlanCourse{CourseID: c.id, Importance: c.info.Importance}
		share[c.id] = &out.Courses[i]
	}
	for _, p := range res.Placed {
		d := p.Task.Deadline
		share[d.CourseID].Wanted += p.Task.Wanted
		share[d.CourseID].Planned += p.Task.Part.Minutes
		for _, span := range p.Spans {
			out.Items = append(out.Items, store.PlanItem{
				CourseID: d.CourseID, EventID: d.EventID, Task: p.Task.Part.Key, Kind: d.Kind,
				Title: d.Title + " · " + p.Task.Part.Title, Date: p.Day.String(), Start: span.Start, End: span.End,
			})
		}
	}
	slices.SortStableFunc(out.Items, func(a, b store.PlanItem) int {
		return strings.Compare(fmt.Sprintf("%s %04d", a.Date, a.Start), fmt.Sprintf("%s %04d", b.Date, b.Start))
	})
	for _, t := range res.Unplaced {
		d := t.Deadline
		share[d.CourseID].Wanted += t.Wanted
		out.Unplaced = append(out.Unplaced, store.Unplaced{CourseID: d.CourseID, EventID: d.EventID, Title: d.Title + " · " + t.Part.Title, Minutes: t.Part.Minutes, Due: d.Last.String()})
	}
	saved, err := us.PlanItems(ctx, "0000-01-01", "9999-12-31")
	if err != nil {
		return PlanProposal{}, err
	}
	out.Missed = []store.PlanItem{}
	for _, p := range saved {
		if p.Done {
			continue
		}
		if p.Date < today {
			out.Missed = append(out.Missed, p)
		}
		if c := share[p.CourseID]; c != nil {
			c.Saved += p.End - p.Start
		}
	}
	return out, nil
}

// ApplyPlan makes the plan again and saves it in place of everything not yet
// done. It is the plan ProposePlan showed, as long as nothing changed between.
func (s *Service) ApplyPlan(ctx context.Context, us *store.UserStore, today string, now int) (PlanProposal, error) {
	p, err := s.ProposePlan(ctx, us, today, now)
	if err != nil {
		return p, err
	}
	if err := us.ReplacePlan(ctx, today, p.Items, p.Unplaced); err != nil {
		return p, err
	}
	// The saved rows, with their IDs.
	saved, err := us.PlanItems(ctx, today, "9999-12-31")
	p.Items = slices.DeleteFunc(saved, func(i store.PlanItem) bool { return i.Done })
	return p, err
}

// ImportanceResult is what changing the importance of courses did to the
// plan: whether it was made again, and the courses whose minutes of work not
// done yet moved.
type ImportanceResult struct {
	Replanned bool              `json:"replanned"`
	Courses   []ImportanceShift `json:"courses"`
}

// ImportanceShift is one course's minutes of work not done yet in the plan
// before and after an importance change.
type ImportanceShift struct {
	CourseID int64  `json:"course_id"`
	Name     string `json:"name"`
	Before   int    `json:"before"`
	After    int    `json:"after"`
}

// SetImportance records how much courses matter, 1 to 5, and when the
// student has a plan, makes it again from today at once so the time follows
// (what is checked off stays done, as in any replan). The plan it replaced
// can be put back once with UndoImportance. Changes that leave every course
// as it was do not touch the plan. today and now are as for ProposePlan.
func (s *Service) SetImportance(ctx context.Context, us *store.UserStore, changes []store.CourseImportance, today string, now int) (ImportanceResult, error) {
	out := ImportanceResult{Courses: []ImportanceShift{}}
	if len(changes) == 0 || len(changes) > store.MaxCourses {
		return out, invalidSyllabus("Give the importance of 1 to %d courses.", store.MaxCourses)
	}
	if _, ok := planner.ParseDay(today); !ok || now < 0 || now > 24*60 {
		return out, problem(http.StatusBadRequest, "invalid_request", "today must be YYYY-MM-DD and now the minutes of the day.")
	}
	seen := map[int64]bool{}
	for _, c := range changes {
		if !validImportance(c.Importance) {
			return out, invalidSyllabus("Importance is 1 to 5.")
		}
		if seen[c.CourseID] {
			return out, invalidSyllabus("A course is given twice.")
		}
		seen[c.CourseID] = true
	}
	before, err := us.SetImportances(ctx, changes)
	if err != nil {
		return out, storeError(err)
	}
	if slices.Equal(before, changes) {
		return out, nil
	}
	return s.replan(ctx, us, today, now, func(p PlanProposal) error {
		return us.ReplacePlanForImportance(ctx, today, p.Items, p.Unplaced, before)
	})
}

// replan makes the plan again from today, when the student has one, and
// saves it with replace; it says how each course's minutes of work not done
// yet moved. Without a plan nothing happens: the planner screen shows the
// first one before saving it.
func (s *Service) replan(ctx context.Context, us *store.UserStore, today string, now int, replace func(PlanProposal) error) (ImportanceResult, error) {
	out := ImportanceResult{Courses: []ImportanceShift{}}
	state, err := us.PlanState(ctx, today)
	if err != nil || state.BuiltOn == "" {
		return out, err
	}
	p, err := s.ProposePlan(ctx, us, today, now)
	if err != nil {
		return out, err
	}
	if err := replace(p); err != nil {
		return out, err
	}
	out.Replanned = true
	courses, err := us.Courses(ctx)
	if err != nil {
		return out, err
	}
	names := map[int64]string{}
	for _, c := range courses {
		names[c.ID] = c.Name
	}
	for _, c := range p.Courses {
		if c.Saved != c.Planned {
			out.Courses = append(out.Courses, ImportanceShift{CourseID: c.CourseID, Name: names[c.CourseID], Before: c.Saved, After: c.Planned})
		}
	}
	return out, nil
}

// UndoImportance puts back the importance of the courses and the plan from
// before the last importance change, once; see store.UserStore.UndoImportance.
func (s *Service) UndoImportance(ctx context.Context, us *store.UserStore) error {
	return storeError(us.UndoImportance(ctx))
}

// SaveTime stores the student's planner settings and blocked times.
func (s *Service) SaveTime(ctx context.Context, us *store.UserStore, settings store.PlannerSettings, blocks []store.Block) error {
	if settings.DayStart < 0 || settings.DayEnd > 24*60 || settings.DayEnd-settings.DayStart < 60 || settings.DailyMax < 30 || settings.DailyMax > 16*60 {
		return problem(http.StatusBadRequest, "invalid_time", "The day must be at least an hour long and the daily study between 30 minutes and 16 hours.")
	}
	if len(blocks) > store.MaxBlocks {
		return problem(http.StatusBadRequest, "invalid_time", "At most %d blocked times.", store.MaxBlocks)
	}
	kinds := []string{"sleep", "work", "other"}
	for i, b := range blocks {
		if !slices.Contains(kinds, b.Kind) || b.Days < 1 || b.Days > 127 || b.Start < 0 || b.Start > 1439 || b.End < 1 || b.End > 1440 || b.Start == b.End {
			return problem(http.StatusBadRequest, "invalid_time", "A blocked time needs a kind, at least one weekday and a start and end.")
		}
		blocks[i].Label = cleanName(b.Label, 60)
	}
	return storeError(us.SaveTime(ctx, settings, blocks))
}

// SetDone checks off or reopens the task of a plan item.
func (s *Service) SetDone(ctx context.Context, us *store.UserStore, itemID int64, done bool) error {
	return storeError(us.SetDone(ctx, itemID, done))
}
