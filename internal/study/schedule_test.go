package study

import (
	"testing"

	"harness/internal/study/planner"
	"harness/internal/study/store"
)

// A course's importance sets the minutes of a unit of an exam's scope and how
// long before the exam its units start: 45 minutes a week before at 1, an hour
// two weeks before at 3, an hour and a half three weeks before at 5. A unit
// may be cut to a third; an assignment's pieces may not be cut.
func TestImportanceSetsUnitMinutesAndStart(t *testing.T) {
	today, _ := planner.ParseDay("2026-04-01")
	want := map[int]struct{ unit, window int }{1: {45, 7}, 2: {50, 10}, 3: {60, 14}, 4: {75, 18}, 5: {90, 21}}
	for importance := 1; importance <= 5; importance++ {
		c := courseData{id: 1, info: store.CourseInfo{Importance: importance}, events: []store.Event{
			{ID: 1, Kind: "exam", Title: "중간", Date: "2026-05-01", ScopeText: "a, b"},
			{ID: 2, Kind: "assignment", Title: "과제", Date: "2026-05-01", Minutes: 90},
		}}
		ds := deadlines(today, []courseData{c}, nil)
		if len(ds) != 2 {
			t.Fatalf("importance %d: %+v", importance, ds)
		}
		exam, work := ds[0], ds[1]
		w := want[importance]
		if exam.Importance != importance || exam.Window != w.window || len(exam.Parts) != 2 ||
			exam.Parts[0].Minutes != w.unit || exam.Parts[0].Least != w.unit/3 {
			t.Errorf("importance %d: exam %+v, want %d minutes from %d days before", importance, exam, w.unit, w.window)
		}
		if work.Importance != importance || work.Window != 7 || work.Parts[0].Minutes != 60 || work.Parts[0].Least != 0 {
			t.Errorf("importance %d: assignment %+v", importance, work)
		}

		// With the whole month free, the first unit goes on the first day of the window.
		res := planner.Schedule(planner.Input{Today: today, Deadlines: ds[:1], DailyMax: 240,
			Free: func(planner.Day) []planner.Span { return []planner.Span{{Start: 9 * 60, End: 22 * 60}} }})
		exam = ds[0]
		if first := res.Placed[0].Day; first != exam.Last-planner.Day(w.window)+1 {
			t.Errorf("importance %d: first unit on %s, %d days before the exam", importance, first, int(exam.Last-first)+1)
		}
	}
}
