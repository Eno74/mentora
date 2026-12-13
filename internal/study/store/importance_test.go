package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// A course's goal becomes its importance: A+ 5, no goal 3, pass 1. A course
// with no information yet has the default, and the goal column goes.
func TestMigrationMakesImportanceOfGoals(t *testing.T) {
	ctx := context.Background()
	// Only that migration: a later one needs 012_transcript_materials.sql.
	db := databaseBefore(t, "012_course_importance")
	old := &Store{db: db}
	alice := account(t, old, "alice@example.com")
	want := map[int64]int{}
	for _, c := range []struct {
		name, goal string
		importance int
	}{{"A+", "a_plus", 5}, {"none", "", 3}, {"pass", "pass", 1}} {
		course, err := alice.CreateCourse(ctx, c.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO course_info (user_id, course_id, overview, goal, updated_at) VALUES (?, ?, 'kept', ?, 7)`,
			alice.UserID(), course.ID, c.goal); err != nil {
			t.Fatal(err)
		}
		want[course.ID] = c.importance
	}
	bare, _ := alice.CreateCourse(ctx, "no information")
	want[bare.ID] = DefaultImportance

	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	alice = s.ForUser(alice.UserID())
	for id, importance := range want {
		info, err := alice.CourseInfo(ctx, id)
		if err != nil || info.Importance != importance || (id != bare.ID && info.Overview != "kept") {
			t.Errorf("course %d: %+v %v, want importance %d", id, info, err, importance)
		}
	}
	var goal int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('course_info') WHERE name = 'goal'`).Scan(&goal); err != nil || goal != 0 {
		t.Errorf("course_info still has goal: %d %v", goal, err)
	}
	if _, err := alice.SetImportances(ctx, []CourseImportance{{CourseID: bare.ID, Importance: 6}}); err == nil {
		t.Error("importance 6 was stored")
	}
}

// Undoing an importance change puts back the importance, the plan and what
// found no time, leaving out the stretches of an event deleted since; then
// there is nothing left to undo.
func TestUndoImportanceSkipsDeletedEvents(t *testing.T) {
	ctx := context.Background()
	alice := account(t, open(t), "alice@example.com")
	course, _ := alice.CreateCourse(ctx, "OS")
	exams := Syllabus{CourseInfo: CourseInfo{Importance: 3}, Events: []Event{
		{Kind: "exam", Title: "중간", Date: "2026-04-20"}, {Kind: "exam", Title: "기말", Date: "2026-06-20"},
	}}
	if err := alice.SaveCourse(ctx, course.ID, exams); err != nil {
		t.Fatal(err)
	}
	events, err := alice.AllEvents(ctx)
	if err != nil || len(events) != 2 {
		t.Fatalf("events: %+v %v", events, err)
	}
	item := func(e Event, task, date string) PlanItem {
		return PlanItem{CourseID: course.ID, EventID: e.ID, Task: task, Kind: "study", Title: task, Date: date, Start: 600, End: 660}
	}
	mid, final := events[0], events[1]
	old := []PlanItem{item(mid, "m1", "2026-04-10"), item(mid, "m1", "2026-04-11"), item(final, "f1", "2026-06-10")}
	if err := alice.ReplacePlan(ctx, "2026-04-01", old, []Unplaced{{CourseID: course.ID, Title: "m2"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.SetImportances(ctx, []CourseImportance{{CourseID: course.ID, Importance: 5}}); err != nil {
		t.Fatal(err)
	}
	if err := alice.ReplacePlanForImportance(ctx, "2026-04-02", []PlanItem{item(mid, "m1", "2026-04-03")}, nil,
		[]CourseImportance{{CourseID: course.ID, Importance: 3}}); err != nil {
		t.Fatal(err)
	}
	exams.Events = []Event{mid}
	if err := alice.SaveCourse(ctx, course.ID, exams); err != nil {
		t.Fatal(err)
	}
	if err := alice.UndoImportance(ctx); err != nil {
		t.Fatal(err)
	}
	info, _ := alice.CourseInfo(ctx, course.ID)
	items, _ := alice.PlanItems(ctx, "2026-01-01", "2026-12-31")
	state, _ := alice.PlanState(ctx, "2026-04-01")
	got := ""
	for _, i := range items {
		got += fmt.Sprintf("%s %s;", i.Task, i.Date)
	}
	if info.Importance != 3 || got != "m1 2026-04-10;m1 2026-04-11;" || state.BuiltOn != "2026-04-01" || len(state.Unplaced) != 1 {
		t.Fatalf("after undoing: importance %d, plan %q, state %+v", info.Importance, got, state)
	}
	if err := alice.UndoImportance(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("undo twice: %v", err)
	}
}
