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
