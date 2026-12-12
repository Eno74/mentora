package planner

import (
	"fmt"
	"testing"
)

func day(t *testing.T, s string) Day {
	t.Helper()
	d, ok := ParseDay(s)
	if !ok {
		t.Fatalf("bad day %q", s)
	}
	return d
}

func parts(prefix string, n, minutes int) []Part {
	out := make([]Part, n)
	for i := range out {
		out[i] = Part{Key: fmt.Sprintf("%s:%d", prefix, i), Title: fmt.Sprintf("%s unit %d", prefix, i+1), Minutes: minutes}
	}
	return out
}

// everyDay is free from 9:00 to 23:00, every day.
func everyDay(Day) []Span { return []Span{{9 * 60, 23 * 60}} }

// check holds for every plan: each task once, on or before its last day, not
// before today, inside the free time of its day, no two placements sharing a
// minute, and no day above the daily cap.
func check(t *testing.T, in Input, res Result) {
	t.Helper()
	seen := map[string]bool{}
	minutes := map[Day]int{}
	taken := map[Day][]Span{}
	for _, p := range res.Placed {
		key := p.Task.Part.Key
		if seen[key] {
			t.Errorf("%s placed twice", key)
		}
		seen[key] = true
		if p.Day < in.Today || p.Day > p.Task.Deadline.Last {
			t.Errorf("%s on %s, outside %s..%s", key, p.Day, in.Today, p.Task.Deadline.Last)
		}
		total := 0
		for _, s := range p.Spans {
			total += s.Len()
			inside := false
			for _, f := range in.Free(p.Day) {
				if s.Start >= f.Start && s.End <= f.End {
					inside = true
				}
			}
			if !inside {
				t.Errorf("%s at %v on %s is outside the free time %v", key, s, p.Day, in.Free(p.Day))
			}
			for _, o := range taken[p.Day] {
				if s.Start < o.End && o.Start < s.End {
					t.Errorf("%s at %v on %s overlaps %v", key, s, p.Day, o)
				}
			}
			taken[p.Day] = append(taken[p.Day], s)
		}
		if total != p.Task.Part.Minutes {
			t.Errorf("%s got %d minutes, wants %d", key, total, p.Task.Part.Minutes)
		}
		minutes[p.Day] += total
	}
	for d, m := range minutes {
		if m > in.DailyMax {
			t.Errorf("%s has %d minutes, more than %d", d, m, in.DailyMax)
		}
	}
	for _, u := range res.Unplaced {
		if seen[u.Part.Key] {
			t.Errorf("%s both placed and unplaced", u.Part.Key)
		}
		seen[u.Part.Key] = true
	}
	for _, d := range in.Deadlines {
		for _, p := range d.Parts {
			if !seen[p.Key] {
				t.Errorf("%s neither placed nor unplaced", p.Key)
			}
		}
	}
}

func placedOn(res Result) map[string]Day {
	out := map[string]Day{}
	for _, p := range res.Placed {
		out[p.Task.Part.Key] = p.Day
	}
	return out
}

// One exam with room to spare: its units are spread over the window, one a
// day, not piled up on the first days.
func TestOneExamIsSpreadOverItsWindow(t *testing.T) {
	today := day(t, "2026-04-01")
	in := Input{Today: today, Free: everyDay, DailyMax: 240, Deadlines: []Deadline{
		{EventID: 1, Title: "midterm", Last: day(t, "2026-04-20"), Window: 10, Parts: parts("m", 5, 60)},
	}}
	res := Schedule(in)
	check(t, in, res)
	if len(res.Unplaced) != 0 {
		t.Fatalf("unplaced: %d", len(res.Unplaced))
	}
	on := placedOn(res)
	for i, want := range []string{"2026-04-11", "2026-04-13", "2026-04-15", "2026-04-17", "2026-04-19"} {
		if got := on[fmt.Sprintf("m:%d", i)]; got != day(t, want) {
			t.Errorf("unit %d on %s, want %s", i+1, got, want)
		}
	}
}

// Three exams on three days in a row, more work than their windows hold at
// the daily cap: the first exam's units move before its window instead of
// any unit going past its exam, and every unit is still placed.
func TestExamsCrowdedIntoOneWeekStartEarlier(t *testing.T) {
	today := day(t, "2026-06-01")
	a, b, c := day(t, "2026-06-19"), day(t, "2026-06-20"), day(t, "2026-06-21")
	in := Input{Today: today, Free: everyDay, DailyMax: 120, Deadlines: []Deadline{
		{EventID: 1, Title: "A", Last: a, Window: 10, Parts: parts("a", 10, 60)},
		{EventID: 2, Title: "B", Last: b, Window: 10, Parts: parts("b", 10, 60)},
		{EventID: 3, Title: "C", Last: c, Window: 10, Parts: parts("c", 10, 60)},
	}}
	res := Schedule(in)
	check(t, in, res)
	if len(res.Unplaced) != 0 {
		t.Fatalf("unplaced: %d of 30", len(res.Unplaced))
	}
	on := placedOn(res)
	windowStart := a - 10 + 1
	early := 0
	for i := range 10 {
		if on[fmt.Sprintf("a:%d", i)] < windowStart {
			early++
		}
	}
	if early == 0 {
		t.Errorf("no unit of A moved before its window (%s); placements %v", windowStart, on)
	}

	// The same exams a month apart fit their windows and start no earlier.
	in.Deadlines[1].Last, in.Deadlines[2].Last = a+30, a+60
	alone := placedOn(Schedule(in))
	for i := range 10 {
		if d := alone[fmt.Sprintf("a:%d", i)]; d < windowStart {
			t.Errorf("A unit %d on %s, before its window without a crowd", i, d)
		}
	}
}

// A missed day: what was planned for it and not done is planned again from
// the next day, inside the days left, and nothing is put on the day that
// passed.
func TestAMissedDayIsSpreadOverTheDaysLeft(t *testing.T) {
	start := day(t, "2026-05-01")
	exam := Deadline{EventID: 1, Title: "final", Last: day(t, "2026-05-08"), Window: 8, Parts: parts("f", 8, 60)}
	in := Input{Today: start, Free: everyDay, DailyMax: 120, Deadlines: []Deadline{exam}}
	first := Schedule(in)
	check(t, in, first)
	var missed []string
	done := map[string]bool{}
	for _, p := range first.Placed {
		if p.Day == start {
			missed = append(missed, p.Task.Part.Key)
		}
	}
	if len(missed) == 0 {
		t.Fatal("nothing was planned for the first day")
	}
	// The next day: the first day's work was not checked off; nothing else is done.
	var left []Part
	for _, p := range exam.Parts {
		if !done[p.Key] {
			left = append(left, p)
		}
	}
	exam.Parts = left
	next := Input{Today: start + 1, Free: everyDay, DailyMax: 120, Deadlines: []Deadline{exam}}
	res := Schedule(next)
	check(t, next, res)
	if len(res.Unplaced) != 0 {
		t.Fatalf("unplaced after a missed day: %d", len(res.Unplaced))
	}
	on := placedOn(res)
	for _, key := range missed {
		if d, ok := on[key]; !ok || d < start+1 {
			t.Errorf("missed %s now on %s", key, d)
		}
	}
	// Spread, not piled onto the next day: the 8 units use at least 4 days.
	used := map[Day]bool{}
	for _, d := range on {
		used[d] = true
	}
	if len(used) < 4 {
		t.Errorf("8 units over %d days: %v", len(used), on)
	}
}

// Blocked time (sleep, a job, classes) is never used, a day that is all
// blocked gets nothing, and a unit longer than any one free stretch is split
// across the stretches of a day.
func TestBlockedTimeIsLeftAlone(t *testing.T) {
	today := day(t, "2026-03-02") // a Monday
	free := func(d Day) []Span {
		day := []Span{{9 * 60, 23 * 60}}
		switch d.Weekday() {
		case 3: // Wednesday: work all day
			return nil
		default:
			// classes 10:00-12:00 and 13:00-15:00, work 18:00-22:00
			return Subtract(day, []Span{{18 * 60, 22 * 60}, {10 * 60, 12 * 60}, {13 * 60, 15 * 60}})
		}
	}
	in := Input{Today: today, Free: free, DailyMax: 300, Deadlines: []Deadline{
		{EventID: 1, Title: "quiz", Last: today + 6, Window: 7, Parts: parts("q", 7, 90)},
		{EventID: 2, Title: "report", Last: today + 6, Window: 7, Parts: parts("r", 2, 150)},
	}}
	res := Schedule(in)
	check(t, in, res)
	for _, p := range res.Placed {
		if p.Day.Weekday() == 3 {
			t.Errorf("%s placed on the blocked Wednesday", p.Task.Part.Key)
		}
	}
	split := false
	for _, p := range res.Placed {
		if len(p.Spans) > 1 {
			split = true
		}
	}
	if !split {
		t.Error("the 150-minute pieces never needed two stretches; the test lost its point")
	}
}

// Work due before today is reported, not placed in the past.
func TestAPassedDeadlineIsUnplaced(t *testing.T) {
	today := day(t, "2026-03-10")
	in := Input{Today: today, Free: everyDay, DailyMax: 120, Deadlines: []Deadline{
		{EventID: 1, Title: "late", Last: today - 1, Window: 3, Parts: parts("l", 2, 60)},
		{EventID: 2, Title: "too much", Last: today, Window: 1, Parts: parts("t", 3, 60)},
	}}
	res := Schedule(in)
	check(t, in, res)
	if len(res.Placed) != 2 || len(res.Unplaced) != 3 {
		t.Fatalf("placed %d, unplaced %d", len(res.Placed), len(res.Unplaced))
	}
}

func TestSubtract(t *testing.T) {
	got := Subtract([]Span{{0, 100}, {200, 300}}, []Span{{50, 250}, {280, 290}, {10, 5}})
	want := []Span{{0, 50}, {250, 280}, {290, 300}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func shrinkable(prefix string, n, minutes int) []Part {
	out := parts(prefix, n, minutes)
	for i := range out {
		out[i].Least = minutes / 3
	}
	return out
}

// planned sums the minutes placed and wanted for the deadline of each event.
func planned(res Result) (got, wanted map[int64]int) {
	got, wanted = map[int64]int{}, map[int64]int{}
	for _, p := range res.Placed {
		got[p.Task.Deadline.EventID] += p.Task.Part.Minutes
		wanted[p.Task.Deadline.EventID] += p.Task.Wanted
	}
	for _, t := range res.Unplaced {
		wanted[t.Deadline.EventID] += t.Wanted
	}
	return got, wanted
}

// Two exams the same day and not time for both: both are cut so that all of
// their units are placed, the less important one by a larger share, and the
// time there is gets used. With time enough nothing is cut.
func TestShortTimeIsSharedByImportance(t *testing.T) {
	today := day(t, "2026-06-01")
	// Five days of 120 minutes: 600, of which at most 480 can hold eight units
	// whole (three days of two units, two days of one).
	last := today + 4
	in := Input{Today: today, Free: everyDay, DailyMax: 120, Deadlines: []Deadline{
		{EventID: 1, Title: "major", Last: last, Window: 21, Importance: 5, Parts: shrinkable("a", 4, 90)},
		{EventID: 2, Title: "minor", Last: last, Window: 7, Importance: 1, Parts: shrinkable("b", 4, 90)},
	}}
	res := Schedule(in)
	check(t, in, res)
	if len(res.Unplaced) != 0 {
		t.Fatalf("unplaced: %d", len(res.Unplaced))
	}
	got, wanted := planned(res)
	if wanted[1] != 360 || wanted[2] != 360 {
		t.Fatalf("wanted %v", wanted)
	}
	if got[1]+got[2] > 600 || got[1]+got[2] < 450 {
		t.Errorf("planned %v of 600 free minutes", got)
	}
	if cut1, cut2 := wanted[1]-got[1], wanted[2]-got[2]; cut1 <= 0 || cut2 < 4*cut1 {
		t.Errorf("cuts %d (importance 5) and %d (importance 1): the less important should lose about 5 times as much", cut1, cut2)
	}

	// The same exams with the importance the other way round.
	in.Deadlines[0].Importance, in.Deadlines[1].Importance = 1, 5
	got, _ = planned(Schedule(in))
	if got[1] >= got[2] {
		t.Errorf("after swapping importance: %v", got)
	}

	// A week more: nothing is cut.
	in.Deadlines[0].Last, in.Deadlines[1].Last = last+7, last+7
	res = Schedule(in)
	check(t, in, res)
	if got, wanted = planned(res); got[1] != wanted[1] || got[2] != wanted[2] {
		t.Errorf("cut with time to spare: planned %v, wanted %v", got, wanted)
	}
}

// Units are not cut below their Least, and parts that may not shrink (an
// assignment's) keep their minutes; what still does not fit is unplaced.
func TestShortTimeCutsNoFurtherThanAllowed(t *testing.T) {
	today := day(t, "2026-06-01")
	in := Input{Today: today, Free: everyDay, DailyMax: 120, Deadlines: []Deadline{
		{EventID: 1, Title: "exam", Last: today + 1, Window: 7, Importance: 3, Parts: shrinkable("e", 9, 60)},
		{EventID: 2, Title: "report", Last: today + 1, Window: 7, Importance: 3, Parts: parts("r", 2, 60)},
	}}
	res := Schedule(in)
	check(t, in, res)
	for _, p := range res.Placed {
		if p.Task.Deadline.EventID == 2 && p.Task.Part.Minutes != 60 {
			t.Errorf("an assignment piece was cut: %+v", p.Task.Part)
		}
		if p.Task.Part.Minutes < p.Task.Part.Least {
			t.Errorf("%s cut to %d, below %d", p.Task.Part.Key, p.Task.Part.Minutes, p.Task.Part.Least)
		}
	}
	got, _ := planned(res)
	if got[1]+got[2] > 240 || len(res.Unplaced) == 0 {
		t.Errorf("planned %v, unplaced %d: 660 minutes of work cannot fit in 240 even cut", got, len(res.Unplaced))
	}
}

// Two exams due the same day and crowded: the more important one's units are
// the ones moved earlier, whichever comes first in the input.
func TestCrowdedImportantExamStartsEarlier(t *testing.T) {
	today := day(t, "2026-06-01")
	last := day(t, "2026-06-20")
	for _, flip := range []bool{false, true} {
		major := Deadline{EventID: 1, Title: "major", Last: last, Window: 7, Importance: 5, Parts: parts("a", 7, 60)}
		minor := Deadline{EventID: 2, Title: "minor", Last: last, Window: 7, Importance: 1, Parts: parts("b", 7, 60)}
		in := Input{Today: today, Free: everyDay, DailyMax: 120, Deadlines: []Deadline{major, minor}}
		if flip {
			in.Deadlines = []Deadline{minor, major}
		}
		res := Schedule(in)
		check(t, in, res)
		first := map[int64]Day{}
		for _, p := range res.Placed {
			if f, ok := first[p.Task.Deadline.EventID]; !ok || p.Day < f {
				first[p.Task.Deadline.EventID] = p.Day
			}
		}
		if first[1] >= first[2] {
			t.Errorf("flip %v: the important exam starts %s, the other %s", flip, first[1], first[2])
		}
	}
}

// The same input gives the same plan, cut minutes and all.
func TestSchedulingIsDeterministic(t *testing.T) {
	today := day(t, "2026-06-01")
	input := func() Input {
		return Input{Today: today, Free: func(d Day) []Span {
			return Subtract([]Span{{9 * 60, 23 * 60}}, []Span{{12 * 60, 13*60 + 10*(int(d)%5)}})
		}, DailyMax: 150, Deadlines: []Deadline{
			{EventID: 1, Title: "A", Last: today + 6, Window: 21, Importance: 5, Parts: shrinkable("a", 5, 90)},
			{EventID: 2, Title: "B", Last: today + 6, Window: 10, Importance: 2, Parts: shrinkable("b", 4, 50)},
			{EventID: 3, Title: "C", Last: today + 8, Window: 14, Importance: 3, Parts: shrinkable("c", 6, 60)},
			{EventID: 4, Title: "report", Last: today + 3, Window: 7, Importance: 4, Parts: parts("r", 2, 60)},
		}}
	}
	text := func(res Result) string {
		s := ""
		for _, p := range res.Placed {
			s += fmt.Sprintf("%s %s %d %v\n", p.Task.Part.Key, p.Day, p.Task.Part.Minutes, p.Spans)
		}
		for _, u := range res.Unplaced {
			s += fmt.Sprintf("unplaced %s %d\n", u.Part.Key, u.Part.Minutes)
		}
		return s
	}
	in := input()
	first := Schedule(in)
	check(t, in, first)
	want := text(first)
	for range 20 {
		if got := text(Schedule(input())); got != want {
			t.Fatalf("a second run differs:\n%s\nfirst:\n%s", got, want)
		}
	}
}
