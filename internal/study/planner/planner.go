// Package planner places study tasks in a student's free time. It is plain
// date arithmetic: no model is called, and the same input always gives the
// same plan.
//
// A Deadline is something with a last day (an exam, an assignment) and the
// parts of work before it (units of the exam's scope, pieces of the
// assignment). Schedule spreads each deadline's parts over its window, the
// days before the last day, and fits them into the free stretches of those
// days. When deadlines crowd together (several exams in one week) there is
// not room for all of them in their windows, so their parts move earlier,
// before the window, rather than past the deadline; the more important
// deadline's parts are the ones that move. When even that is not enough, the
// parts that may shrink are cut, the less important deadlines' more.
package planner

import (
	"cmp"
	"slices"
	"time"
)

// Day is a calendar day, counted from 1970-01-01. The planner has no time
// zone: a day is the student's own day.
type Day int

const dayLayout = "2006-01-02"

// ParseDay reads "YYYY-MM-DD".
func ParseDay(s string) (Day, bool) {
	t, err := time.Parse(dayLayout, s)
	if err != nil {
		return 0, false
	}
	return Day(t.Unix() / 86400), true
}

func (d Day) String() string { return time.Unix(int64(d)*86400, 0).UTC().Format(dayLayout) }

// Weekday is 0 for Sunday.
func (d Day) Weekday() int { return int(time.Unix(int64(d)*86400, 0).UTC().Weekday()) }

// Span is a stretch of one day in minutes after midnight, End not included.
type Span struct{ Start, End int }

func (s Span) Len() int { return s.End - s.Start }

// Part is one piece of work before a deadline. Key stays the same from one
// run to the next, so a part checked off is known by it.
type Part struct {
	Key     string
	Title   string
	Minutes int
	// Least is the fewest minutes the part may be cut to when there is not
	// time enough before its deadline; 0 keeps the part whole.
	Least int
}

// Deadline is an exam, an assignment or anything else with parts of work to
// finish by Last.
type Deadline struct {
	CourseID int64
	EventID  int64
	Kind     string // what the caller calls the work, passed through to placements
	Title    string
	// Last is the last day work may be placed on.
	Last Day
	// Window is how many days up to Last the parts are spread over, if the
	// time allows.
	Window int
	// Importance, 1 to 5, is how much the deadline matters. Parts that may
	// shrink are cut in inverse proportion to it, and of deadlines due the
	// same day the more important one's parts are moved earlier. It must be
	// set for a deadline with parts that may shrink.
	Importance int
	Parts      []Part
}

// Task is one part of a deadline as the schedule sees it.
type Task struct {
	Deadline *Deadline
	// Part is the part as planned: its Minutes are less than Wanted when
	// time was short.
	Part Part
	// Wanted is the part's minutes as the deadline gave them.
	Wanted int
	index  int // of the part within its deadline
	order  int // in the input, to break ties the same way every time
	ideal  Day // where an even spread over the window puts it
	latest Day // the last day it fits on with everything due after it
}

// Placement is a task in the plan: a day and one or more stretches of that
// day adding up to the task's minutes.
type Placement struct {
	Task  *Task
	Day   Day
	Spans []Span
}

// Input is what one run plans with.
type Input struct {
	Today Day
	// Deadlines with parts not done yet. A deadline whose Last is before
	// Today cannot be planned and comes back unplaced.
	Deadlines []Deadline
	// Free returns the stretches of a day the student may study in, sorted
	// and not overlapping: the day minus sleep, work, classes and so on.
	Free func(Day) []Span
	// DailyMax caps the minutes of study placed on one day.
	DailyMax int
	// MinSpan is the shortest stretch worth placing study in; shorter gaps
	// are left alone. Zero means 30 minutes.
	MinSpan int
}

// Result is the plan. Unplaced are tasks no free time was found for before
// their deadline; the caller tells the student.
type Result struct {
	Placed   []Placement
	Unplaced []*Task
}

// Schedule makes the plan.
func Schedule(in Input) Result {
	if in.MinSpan <= 0 {
		in.MinSpan = 30
	}
	var tasks []*Task
	var out Result
	last := in.Today
	for i := range in.Deadlines {
		d := &in.Deadlines[i]
		n := len(d.Parts)
		if n == 0 {
			continue
		}
		from := max(in.Today, d.Last-Day(max(d.Window, 1))+1)
		days := int(d.Last-from) + 1
		for j, p := range d.Parts {
			t := &Task{Deadline: d, Part: p, Wanted: p.Minutes, index: j, order: len(tasks)}
			if d.Last < in.Today {
				out.Unplaced = append(out.Unplaced, t)
				continue
			}
			// Part j of n gets day floor(j*days/n) of the window: evenly spread,
			// the first part on the window's first day.
			t.ideal = from + Day(j*days/n)
			tasks = append(tasks, t)
		}
		last = max(last, d.Last)
	}

	// Parts are cut to the free time there is (shrink). Free time in pieces
	// that the parts do not fill exactly can still leave some out: then, for
	// the earliest deadline with a part left out that could be cut, the least
	// time held back from the days up to it that gets all of its parts in is
	// searched for, which cuts the parts due by then further.
	held := map[Day]int{}
	run := func() ([]Placement, []*Task) {
		for _, t := range tasks {
			t.Part.Minutes = t.Wanted
		}
		day := newDays(in)
		shrink(tasks, in.Today, func(d Day) int { return day(d).capacity() - held[d] })
		return place(in, tasks, day, last)
	}
	// outBy reports whether a part that may shrink and is due by d was left out.
	outBy := func(left []*Task, d Day) bool {
		return slices.ContainsFunc(left, func(t *Task) bool { return t.Part.Least > 0 && t.Deadline.Last <= d })
	}
	placed, left := run()
	searched := map[Day]bool{}
	for {
		due, found := last+1, false
		for _, t := range left {
			if t.Part.Least > 0 && !searched[t.Deadline.Last] && t.Deadline.Last < due {
				due, found = t.Deadline.Last, true
			}
		}
		if !found {
			break
		}
		searched[due] = true
		// Holding back all the work due by then cuts every part to its Least.
		lo, hi := held[due], held[due]
		for _, t := range tasks {
			if t.Deadline.Last <= due {
				hi += t.Wanted
			}
		}
		for lo < hi {
			held[due] = (lo + hi) / 2
			if _, l := run(); outBy(l, due) {
				lo = held[due] + 1
			} else {
				hi = held[due]
			}
		}
		held[due] = hi
		placed, left = run()
	}
	out.Placed = placed
	out.Unplaced = append(out.Unplaced, left...)
	slices.SortStableFunc(out.Unplaced, func(a, b *Task) int { return cmp.Compare(a.order, b.order) })
	return out
}

// place puts tasks on days through last, and returns those it found no time
// for before their deadline.
func place(in Input, tasks []*Task, day func(Day) *dayState, last Day) (placed []Placement, left []*Task) {
	// Backward: the latest day each task can go on, filling from the last
	// deadline back, so that what is due later never needs room that
	// something due earlier took. Crowded deadlines push each other back
	// here, which is what moves their parts earlier; of deadlines due the
	// same day the less important one fills first, so the more important
	// one is moved earlier.
	backward := slices.Clone(tasks)
	slices.SortStableFunc(backward, func(a, b *Task) int {
		return cmp.Or(cmp.Compare(b.Deadline.Last, a.Deadline.Last), cmp.Compare(a.Deadline.Importance, b.Deadline.Importance),
			cmp.Compare(b.index, a.index), cmp.Compare(b.order, a.order))
	})
	room := map[Day]int{}
	for _, t := range backward {
		t.latest = t.Deadline.Last
		for d := t.Deadline.Last; d >= in.Today; d-- {
			if _, ok := room[d]; !ok {
				room[d] = day(d).capacity()
			}
			if room[d] >= t.Part.Minutes {
				room[d] -= t.Part.Minutes
				t.latest = d
				break
			}
		}
	}

	// Forward: day by day, place each task that is due to start (its ideal
	// day, or its latest day if that is earlier), most urgent first. A task
	// that does not fit waits for the next day, until its deadline passes.
	pending := slices.Clone(tasks)
	for d := in.Today; d <= last && len(pending) > 0; d++ {
		ready := pending[:0:0]
		var waiting []*Task
		for _, t := range pending {
			switch {
			case d > t.Deadline.Last:
				left = append(left, t)
			case min(t.ideal, t.latest) <= d:
				ready = append(ready, t)
			default:
				waiting = append(waiting, t)
			}
		}
		slices.SortStableFunc(ready, func(a, b *Task) int {
			return cmp.Or(cmp.Compare(a.latest, b.latest), cmp.Compare(a.Deadline.Last, b.Deadline.Last),
				cmp.Compare(b.Deadline.Importance, a.Deadline.Importance), cmp.Compare(a.ideal, b.ideal), cmp.Compare(a.order, b.order))
		})
		today := day(d)
		for _, t := range ready {
			if spans, ok := today.take(t.Part.Minutes); ok {
				placed = append(placed, Placement{Task: t, Day: d, Spans: spans})
			} else {
				waiting = append(waiting, t)
			}
		}
		pending = waiting
	}
	return placed, append(left, pending...)
}

// shrink cuts the parts that may shrink when there is not time for them.
// Deadline by deadline, from the earliest, the work due by its last day must
// fit in the free time from today to then. Where it does not, every part
// due by then is cut to
//
//	Wanted − level × Wanted ÷ importance
//
// with one level for all of them, the least that makes the work fit: a
// deadline twice as important loses half the share. A part cut further for an
// earlier deadline keeps that cut, none goes below its Least, and minutes are
// rounded down to 5. What still does not fit is left to come back unplaced.
// capacity is the minutes a day can take.
func shrink(tasks []*Task, today Day, capacity func(Day) int) {
	byLast := slices.Clone(tasks)
	slices.SortStableFunc(byLast, func(a, b *Task) int { return cmp.Compare(a.Deadline.Last, b.Deadline.Last) })
	room, through, demand := 0, today-1, 0
	for k, t := range byLast {
		demand += t.Part.Minutes
		if k+1 < len(byLast) && byLast[k+1].Deadline.Last == t.Deadline.Last {
			continue // the horizon is the last task due that day
		}
		for ; through < t.Deadline.Last; through++ {
			room += capacity(through + 1)
		}
		if demand <= room {
			continue
		}
		due := byLast[:k+1]
		cut := func(t *Task, level float64) int {
			if t.Part.Least <= 0 {
				return t.Part.Minutes
			}
			want := float64(t.Wanted) * (1 - level/float64(t.Deadline.Importance))
			return max(t.Part.Least, min(t.Part.Minutes, int(want)/5*5))
		}
		total := func(level float64) int {
			sum := 0
			for _, t := range due {
				sum += cut(t, level)
			}
			return sum
		}
		// At level 5 every part that may shrink is down to its Least.
		lo, hi := 0.0, 5.0
		for range 40 {
			if mid := (lo + hi) / 2; total(mid) <= room {
				hi = mid
			} else {
				lo = mid
			}
		}
		demand = 0
		for _, t := range due {
			t.Part.Minutes = cut(t, hi)
			demand += t.Part.Minutes
		}
	}
}

// dayState is the free time of one day as the plan fills it.
type dayState struct {
	free []Span // what is left
	used int    // minutes placed
	max  int
	min  int
}

func newDays(in Input) func(Day) *dayState {
	days := map[Day]*dayState{}
	return func(d Day) *dayState {
		s, ok := days[d]
		if !ok {
			s = &dayState{max: in.DailyMax, min: in.MinSpan}
			for _, span := range in.Free(d) {
				if span.Len() >= in.MinSpan {
					s.free = append(s.free, span)
				}
			}
			days[d] = s
		}
		return s
	}
}

// capacity is how many minutes the day can still take.
func (s *dayState) capacity() int {
	total := 0
	for _, f := range s.free {
		total += f.Len()
	}
	return max(0, min(total, s.max-s.used))
}

// take finds room for minutes: the earliest stretch that holds them whole,
// or else the earliest stretches that hold them together, none shorter than
// the shortest worth using. ok is false when the day cannot take them.
func (s *dayState) take(minutes int) ([]Span, bool) {
	if minutes <= 0 || s.used+minutes > s.max {
		return nil, false
	}
	for i, f := range s.free {
		if f.Len() >= minutes {
			s.cut(i, minutes)
			s.used += minutes
			return []Span{{f.Start, f.Start + minutes}}, true
		}
	}
	total := 0
	for _, f := range s.free {
		total += f.Len()
	}
	if total < minutes {
		return nil, false
	}
	var spans []Span
	left := minutes
	for i := 0; left > 0 && i < len(s.free); {
		f := s.free[i]
		n := min(f.Len(), left)
		// A tail shorter than the shortest stretch would be a useless sliver;
		// take a little less here so the rest goes to the next stretch whole.
		if left-n > 0 && left-n < s.min && n-(s.min-(left-n)) >= s.min {
			n -= s.min - (left - n)
		}
		spans = append(spans, Span{f.Start, f.Start + n})
		left -= n
		if s.cut(i, n) {
			continue // the stretch is gone; i now names the next one
		}
		i++
	}
	s.used += minutes
	return spans, true
}

// cut removes the first n minutes of free stretch i and reports whether the
// whole stretch went, or what is left of it is too short to use.
func (s *dayState) cut(i, n int) bool {
	s.free[i].Start += n
	if s.free[i].Len() < s.min {
		s.free = slices.Delete(s.free, i, i+1)
		return true
	}
	return false
}

// Subtract returns the stretches of free not covered by any of busy. free
// must be sorted and not overlapping; busy may be in any order.
func Subtract(free []Span, busy []Span) []Span {
	out := slices.Clone(free)
	for _, b := range busy {
		if b.End <= b.Start {
			continue
		}
		next := out[:0:0]
		for _, f := range out {
			if b.End <= f.Start || b.Start >= f.End {
				next = append(next, f)
				continue
			}
			if b.Start > f.Start {
				next = append(next, Span{f.Start, b.Start})
			}
			if b.End < f.End {
				next = append(next, Span{b.End, f.End})
			}
		}
		out = next
	}
	return out
}
