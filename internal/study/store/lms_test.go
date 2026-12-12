package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	"harness/internal/sqlitedb"
)

// The scheduler looks only at connections that are signed in and have a
// course to sync.
func TestScheduledLMS(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	daily := LMSSchedule{Weekday: -1, Minute: 360, Zone: "Asia/Seoul"}
	connect := func(email string, session []byte, selected bool) int64 {
		u := account(t, s, email)
		if err := u.CreateLMSConnection(ctx, LMSConnection{Name: "x", URL: "https://eclass.example/", Kind: "ilos", DataKey: []byte{1}, Session: session, Schedule: daily}); err != nil {
			t.Fatal(err)
		}
		if err := u.ListLMSCourses(ctx, []LMSCourse{{ID: "c1", Name: "자료구조"}}); err != nil {
			t.Fatal(err)
		}
		if err := u.ChooseLMSCourses(ctx, []LMSCourse{{ID: "c1", Selected: selected}}); err != nil {
			t.Fatal(err)
		}
		return u.UserID()
	}
	want := connect("on@example.com", []byte{2}, true)
	connect("signed-out@example.com", nil, true)
	connect("nothing-chosen@example.com", []byte{2}, false)
	weekly := LMSSchedule{Weekday: 3, Minute: 23*60 + 50, Zone: "America/New_York"}
	if err := s.ForUser(want).SetLMSSchedule(ctx, weekly); err != nil {
		t.Fatal(err)
	}
	got, err := s.ScheduledLMS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].UserID != want || got[0].Schedule != weekly || got[0].CreatedAt == 0 {
		t.Errorf("scheduled = %+v, want user %d on %+v", got, want, weekly)
	}
	if err := account(t, s, "on@example.com").CreateLMSConnection(ctx, LMSConnection{Name: "y", URL: "https://b.example/", Kind: "ilos", DataKey: []byte{1}, Schedule: daily}); err != ErrExists {
		t.Errorf("a second connection: %v", err)
	}
	if err := account(t, s, "none@example.com").SetLMSSchedule(ctx, daily); err != ErrNotFound {
		t.Errorf("a schedule without a connection: %v", err)
	}
}

// 011_lms_schedule turns the old interval into a schedule: a week or more is weekly on
// Monday, anything shorter daily, both at 06:00 Seoul time; the interval
// column goes.
func TestMigrationMovesTheIntervalToASchedule(t *testing.T) {
	db, err := sqlitedb.Open(filepath.Join(t.TempDir(), "study.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// The database as it was before 011_lms_schedule.
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	entries, _ := fs.ReadDir(migrations, "migrations")
	for _, e := range entries {
		if e.Name() >= "011_lms" {
			break
		}
		body, _ := migrations.ReadFile("migrations/" + e.Name())
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations VALUES (?, 0)`, e.Name()); err != nil {
			t.Fatal(err)
		}
	}
	for i, hours := range []int{6, 24, 168, 200} {
		if _, err := db.Exec(`INSERT INTO users (id, google_sub, email, created_at) VALUES (?, ?, 'u@example.com', 0)`, i+1, fmt.Sprint("sub", i)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO lms_connections (user_id, name, url, kind, data_key, interval_hours, created_at) VALUES (?, 'x', 'https://e.example/', 'ilos', x'01', ?, 0)`,
			i+1, hours); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO lms_items (user_id, lms_course, kind, lms_id, title, status, week, created_at)
		VALUES (1, 'c1', 'file', 'f1', '1주.pdf', 'imported', 1, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(db); err != nil {
		t.Fatal(err)
	}
	// 013 makes lms_items again to allow videos; what it held stays.
	var title string
	if err := db.QueryRow(`SELECT title FROM lms_items WHERE kind = 'file' AND lms_id = 'f1' AND week = 1`).Scan(&title); err != nil || title != "1주.pdf" {
		t.Errorf("an item after 013: %q, %v", title, err)
	}
	if _, err := db.Exec(`INSERT INTO lms_items (user_id, lms_course, kind, lms_id, status, created_at) VALUES (1, 'c1', 'video', 'v1', 'new', 0)`); err != nil {
		t.Errorf("a video after 013: %v", err)
	}
	rows, err := db.Query(`SELECT sync_weekday, sync_minute, time_zone FROM lms_connections ORDER BY user_id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var wd, minute int
		var zone string
		if err := rows.Scan(&wd, &minute, &zone); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprint(wd, " ", minute, " ", zone))
	}
	rows.Close()
	want := []string{"-1 360 Asia/Seoul", "-1 360 Asia/Seoul", "1 360 Asia/Seoul", "1 360 Asia/Seoul"}
	if !slices.Equal(got, want) {
		t.Errorf("schedules = %q, want %q", got, want)
	}
	if err := db.QueryRow(`SELECT interval_hours FROM lms_connections`).Scan(new(int)); err == nil || err == sql.ErrNoRows {
		t.Errorf("interval_hours is still there: %v", err)
	}
}
