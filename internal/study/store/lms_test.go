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

// 017_hwp and 020_pptx let an HWP or PPTX upload wait (format 'hwp',
// 'pptx') and give back to the next sync the LMS files that stayed links only
// because their type was not read; 024_office_pdf has the HWP and PPTX
// materials converted to PDF.
func TestMigrationsTakeHWPAndPPTXLinksAgain(t *testing.T) {
	db, err := sqlitedb.Open(filepath.Join(t.TempDir(), "study.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// The database as it was before 017_hwp.
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	entries, _ := fs.ReadDir(migrations, "migrations")
	for _, e := range entries {
		if e.Name() >= "017_hwp" {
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
	if _, err := db.Exec(`INSERT INTO users (id, google_sub, email, created_at) VALUES (1, 'sub', 'u@example.com', 0)`); err != nil {
		t.Fatal(err)
	}
	items := []struct{ id, title, status, reason string }{
		{"f1", "3주차 강의자료.HWP", "link", "unsupported"},
		{"f2", "강의계획서.hwpx", "link", "unsupported"},
		{"f3", "1주차 슬라이드.pptx", "link", "unsupported"},
		{"f4", "첨부파일", "link", "unsupported_type"},
		{"f5", "스캔본.pdf", "link", "no_text"},
		{"f6", "교재 미리보기", "link", "view_only"},
		{"f7", "1주차.pdf", "imported", ""},
		{"f8", "옛 슬라이드.ppt", "link", "unsupported"},
		{"f9", "과제 양식.docx", "link", "unsupported"},
	}
	for _, it := range items {
		if _, err := db.Exec(`INSERT INTO lms_items (user_id, lms_course, kind, lms_id, title, status, reason, sha256, created_at)
			VALUES (1, 'c1', 'file', ?, ?, ?, ?, 'abc', 0)`, it.id, it.title, it.status, it.reason); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO inbox_items (user_id, name, format, file, size, sha256, text, created_at)
		VALUES (1, 'week1.pdf', 'pdf', 'aaa', 10, 'x', 'page text', 0)`); err != nil {
		t.Fatal(err)
	}
	// Materials as they were kept: an HWP document as text with pages, a
	// PDF, a text file.
	if _, err := db.Exec(`INSERT INTO courses (id, user_id, name, created_at) VALUES (1, 1, 'OS', 0);
		INSERT INTO materials (user_id, course_id, name, kind, file, size, pages, text_pages, chars, tokens, text, created_at) VALUES
			(1, 1, '3주차.hwp', 'text', 'm1', 10, 4, 4, 100, 30, 'x', 0),
			(1, 1, '1주차.pdf', 'pdf', 'm2', 10, 9, 9, 100, 30, 'x', 0),
			(1, 1, 'notes.txt', 'text', 'm3', 10, 0, 0, 100, 30, 'x', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(db); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT lms_id, status, reason, sha256 FROM lms_items ORDER BY lms_id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var id, status, reason, sum string
		if err := rows.Scan(&id, &status, &reason, &sum); err != nil {
			t.Fatal(err)
		}
		got = append(got, id+" "+status+" "+reason+" "+sum)
	}
	rows.Close()
	want := []string{"f1 new  ", "f2 new  ", "f3 new  ", "f4 new  ", "f5 link no_text abc", "f6 link view_only abc", "f7 imported  abc",
		"f8 link unsupported abc", "f9 link unsupported abc"}
	if !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q", got, want)
	}
	var text string
	if err := db.QueryRow(`SELECT text FROM inbox_items WHERE file = 'aaa'`).Scan(&text); err != nil || text != "page text" {
		t.Errorf("a waiting upload after 017: %q, %v", text, err)
	}
	if _, err := db.Exec(`INSERT INTO inbox_items (user_id, name, format, file, size, sha256, created_at) VALUES (1, 'a.hwp', 'hwp', 'bbb', 10, 'y', 0)`); err != nil {
		t.Errorf("an HWP upload after 017: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO inbox_items (user_id, name, format, file, size, sha256, created_at) VALUES (1, 'a.pptx', 'pptx', 'ccc', 10, 'z', 0)`); err != nil {
		t.Errorf("a PPTX upload after 020: %v", err)
	}
	// 024_office_pdf: the HWP document waits to be converted to PDF.
	var states []string
	rows, err = db.Query(`SELECT name || ' ' || pdf_state FROM materials ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		states = append(states, s)
	}
	rows.Close()
	if want := []string{"3주차.hwp pending", "1주차.pdf ", "notes.txt "}; !slices.Equal(states, want) {
		t.Errorf("materials = %q, want %q", states, want)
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
