package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"harness/internal/sqlitedb"
	"harness/internal/tenant"
)

// databaseBefore returns a database as it was before the migration whose
// name starts with prefix: the schema and every other migration.
func databaseBefore(t *testing.T, prefix string) *sql.DB {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(t.TempDir(), "study.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	entries, _ := fs.ReadDir(migrations, "migrations")
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			// The migrations after it are applied: the code that fills the database in writes their tables and columns.
			continue
		}
		body, _ := migrations.ReadFile("migrations/" + e.Name())
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatal(e.Name(), err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations VALUES (?, 1)`, e.Name()); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// The note rules and the off-material note of a course become memories of
// the course, one a line, and course_settings goes. A lecture note keeps the
// rules it was started with, in the form the model now reads.
func TestMigrationMakesMemoriesOfCourseSettings(t *testing.T) {
	ctx := context.Background()
	db := databaseBefore(t, "007")
	old := &Store{db: db}
	alice, bob := account(t, old, "alice@example.com"), account(t, old, "bob@example.com")
	stats, _ := alice.CreateCourse(ctx, "Statistics")
	empty, _ := alice.CreateCourse(ctx, "Empty")
	bobs, _ := bob.CreateCourse(ctx, "Bob's")
	m := add(t, alice, stats.ID, "f1", "text")
	note, err := alice.CreateLectureNote(ctx, m.ID, 1, "anthropic", "Use 반말.", NoteFormatPages, func(tenant.DB, int64) (int64, error) { return 0, nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		user, course int64
		rules, off   string
	}{
		{alice.UserID(), stats.ID, "- 용어는 영어 병기\n\n  * 시험에 나온다고 한 곳 표시  \n-\n", "자료 밖 내용도 출제됨"},
		{alice.UserID(), empty.ID, "", ""},
		{bob.UserID(), bobs.ID, "", "자료에서만 나옴"},
	} {
		if _, err := db.Exec(`INSERT INTO course_settings (user_id, course_id, note_rules, off_material, updated_at) VALUES (?, ?, ?, ?, 7)`,
			row.user, row.course, row.rules, row.off); err != nil {
			t.Fatal(err)
		}
	}

	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	alice, bob = s.ForUser(alice.UserID()), s.ForUser(bob.UserID())
	list, err := alice.Memories(ctx, stats.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range list {
		got[m.Text] = m.Kind
		if m.Source != "user" || !m.Enabled || m.CreatedAt != 7 || m.UpdatedAt != 7 || m.CourseID != stats.ID {
			t.Errorf("memory: %+v", m)
		}
	}
	if want := map[string]string{"용어는 영어 병기": "note_rule", "시험에 나온다고 한 곳 표시": "note_rule", "자료 밖 내용도 출제됨": "exam"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("alice's Statistics: %v, want %v", got, want)
	}
	for _, c := range []struct {
		us     *UserStore
		course int64
		want   int
	}{{alice, empty.ID, 0}, {alice, 0, 0}, {bob, bobs.ID, 1}} {
		if list, err := c.us.Memories(ctx, c.course); err != nil || len(list) != c.want {
			t.Errorf("course %d: %+v %v", c.course, list, err)
		}
	}
	var tables int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'course_settings'`).Scan(&tables); err != nil || tables != 0 {
		t.Errorf("course_settings is still there: %d %v", tables, err)
	}
	if n, err := alice.LectureNote(ctx, note.ID); err != nil || n.Rules != "=== memory ===\nThis course:\nUse 반말.\n=== end of memory ===" {
		t.Errorf("the note's rules: %q %v", n.Rules, err)
	}
}

// What a model of a course is given: the memories that are on, of the course
// first, then those for every course; never those of another course.
func TestActiveMemoriesPutTheCourseFirst(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice := account(t, s, "alice@example.com")
	stats, _ := alice.CreateCourse(ctx, "Statistics")
	os, _ := alice.CreateCourse(ctx, "OS")
	for _, m := range []Memory{
		{Kind: "other", Text: "every 1", Enabled: true},
		{CourseID: stats.ID, Kind: "exam", Text: "stats 1", Enabled: true},
		{CourseID: os.ID, Kind: "exam", Text: "os 1", Enabled: true},
		{Kind: "other", Text: "every off", Enabled: false},
		{CourseID: stats.ID, Kind: "note_rule", Text: "stats 2", Enabled: true},
	} {
		m.Source = "user"
		if _, err := alice.AddMemory(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	list, err := alice.ActiveMemories(ctx, stats.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range list {
		got = append(got, m.Text)
	}
	if fmt.Sprint(got) != "[stats 1 stats 2 every 1]" {
		t.Fatalf("active for Statistics: %v", got)
	}
	if _, err := alice.AddMemory(ctx, Memory{CourseID: 999, Kind: "other", Text: "x", Source: "user"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a course that is not hers: %v", err)
	}
}

// A suggestion is not a memory until it is accepted; the same words are not
// proposed twice for a course, and the waiting ones are capped.
func TestSuggestionsBecomeMemoriesOnlyWhenAccepted(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice := account(t, s, "alice@example.com")
	stats, _ := alice.CreateCourse(ctx, "Statistics")
	os, _ := alice.CreateCourse(ctx, "OS")
	if _, err := alice.AddMemory(ctx, Memory{CourseID: stats.ID, Kind: "exam", Text: "remembered", Source: "user", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	suggest := func(course int64, text string) (MemorySuggestion, bool) {
		t.Helper()
		sg, added, err := alice.AddSuggestion(ctx, MemorySuggestion{CourseID: course, Kind: "exam", Text: text, Source: "transcript", Origin: "1주차.srt"})
		if err != nil {
			t.Fatal(err)
		}
		return sg, added
	}
	first, added := suggest(stats.ID, "new")
	if !added || first.Origin != "1주차.srt" {
		t.Fatalf("first: %+v %v", first, added)
	}
	for _, c := range []struct {
		course int64
		text   string
		want   bool
	}{{stats.ID, "new", false}, {stats.ID, "remembered", false}, {os.ID, "new", true}, {0, "new", true}} {
		if _, added := suggest(c.course, c.text); added != c.want {
			t.Errorf("course %d %q: added %v", c.course, c.text, added)
		}
	}
	if list, _ := alice.Memories(ctx, stats.ID); len(list) != 1 {
		t.Fatalf("a suggestion became a memory: %+v", list)
	}

	kept, err := alice.AcceptSuggestion(ctx, first.ID, Memory{CourseID: stats.ID, Kind: "other", Text: "new, as she put it"})
	if err != nil || kept.Source != "transcript" || !kept.Enabled || kept.Kind != "other" || kept.Text != "new, as she put it" {
		t.Fatalf("accepted: %+v %v", kept, err)
	}
	if list, _ := alice.Suggestions(ctx, stats.ID); len(list) != 0 {
		t.Errorf("still suggested: %+v", list)
	}
	if _, err := alice.AcceptSuggestion(ctx, first.ID, Memory{Kind: "other", Text: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("accepted twice: %v", err)
	}

	for i := range MaxSuggestions {
		suggest(0, fmt.Sprint("more ", i))
	}
	if list, _ := alice.Suggestions(ctx, 0); len(list) != MaxSuggestions-1 {
		t.Errorf("%d waiting for every course, want %d", len(list), MaxSuggestions-1)
	}
}
