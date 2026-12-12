package store

import (
	"context"
	"testing"
)

// A course's goal becomes its importance: A+ 5, no goal 3, pass 1. A course
// with no information yet has the default, and the goal column goes.
func TestMigrationMakesImportanceOfGoals(t *testing.T) {
	ctx := context.Background()
	db := databaseBefore(t, "012")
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
	if err := alice.SetImportance(ctx, bare.ID, 6); err == nil {
		t.Error("importance 6 was stored")
	}
}
