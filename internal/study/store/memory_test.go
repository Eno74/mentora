package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"harness/internal/sqlitedb"
	"harness/internal/tenant"
)

// databaseBefore returns a database as it was before the migrations whose
// names start with prefixes: the schema and every other migration.
func databaseBefore(t *testing.T, prefixes ...string) *sql.DB {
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
		if slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(e.Name(), p) }) {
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
	// 032 rebuilds the table 007 makes: it comes after it, and 034 adds to
	// the table 032 makes.
	db := databaseBefore(t, "007", "032", "034")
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
		if m.Source != "user" || !m.Enabled || !m.Locked || m.CreatedAt != 7 || m.UpdatedAt != 7 || m.CourseID != stats.ID {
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

// 032: every memory there was is the student's and is locked, waiting
// suggestions go, and the AI starts reading after what was said and answered
// until then. Its rollback leaves a database a build before it runs on, with
// every memory in a kind that build knows.
func TestMigrationLocksTheMemoriesThereAreAndRollsBack(t *testing.T) {
	ctx := context.Background()
	// 034 adds to the table 032 makes: it comes after it.
	db := databaseBefore(t, "032", "034")
	old := &Store{db: db}
	alice, bob := account(t, old, "alice@example.com"), account(t, old, "bob@example.com")
	stats, _ := alice.CreateCourse(ctx, "Statistics")
	m := add(t, alice, stats.ID, "f1", "week 6")
	session, err := alice.CreateChatSession(ctx, m.ID, 1, "s")
	if err != nil {
		t.Fatal(err)
	}
	answer := talk(t, alice, session.ID, "q", "a")
	for _, stmt := range []string{
		fmt.Sprintf(`INSERT INTO memories (user_id, course_id, kind, text, source, enabled, created_at, updated_at) VALUES (%d, %d, 'exam', '자료 밖 출제', 'note', 1, 5, 5)`, alice.UserID(), stats.ID),
		fmt.Sprintf(`INSERT INTO memories (user_id, course_id, kind, text, source, enabled, created_at, updated_at) VALUES (%d, NULL, 'other', '표로', 'user', 0, 5, 5)`, alice.UserID()),
		fmt.Sprintf(`INSERT INTO memory_suggestions (user_id, course_id, kind, text, source, created_at) VALUES (%d, NULL, 'other', 'waiting', 'chat', 5)`, alice.UserID()),
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}

	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	alice, bob = s.ForUser(alice.UserID()), s.ForUser(bob.UserID())
	course, err := alice.Memories(ctx, stats.ID)
	if err != nil || len(course) != 1 || !course[0].Locked || course[0].Kind != "exam" || course[0].Source != "note" || !course[0].Enabled || len(course[0].Evidence) != 0 {
		t.Fatalf("the course's memory: %+v %v", course, err)
	}
	every, err := alice.Memories(ctx, 0)
	if err != nil || len(every) != 1 || !every[0].Locked || every[0].Enabled {
		t.Fatalf("the memory for every course: %+v %v", every, err)
	}
	var tables int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'memory_suggestions'`).Scan(&tables); err != nil || tables != 0 {
		t.Errorf("memory_suggestions is still there: %d %v", tables, err)
	}
	if st, err := alice.MemoryState(ctx); err != nil || !st.Auto || st.ChatSeen != answer.ID || st.AttemptSeen != 0 {
		t.Errorf("alice's memory state: %+v %v", st, err)
	}
	if st, err := bob.MemoryState(ctx); err != nil || !st.Auto || st.ChatSeen != 0 {
		t.Errorf("bob's memory state: %+v %v", st, err)
	}

	// What the AI keeps, in the rollback's terms.
	if _, err := alice.AddMemory(ctx, Memory{CourseID: stats.ID, Kind: "concept", Concept: "표준오차", Level: "confused", Text: "표본분포와 헷갈림", Source: "exam", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	rollback, err := os.ReadFile("rollback/032_memory_auto.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(rollback)); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	var columns, applied int
	err = db.QueryRow(`SELECT (SELECT count(*) FROM pragma_table_info('memories')),
		(SELECT count(*) FROM sqlite_master WHERE name IN ('memory_suggestions', 'memory_suggestions_by_course', 'memories_by_course')) * 10
		+ (SELECT count(*) FROM sqlite_master WHERE name IN ('memory_state', 'memory_log')),
		(SELECT count(*) FROM schema_migrations WHERE name = '032_memory_auto.sql')`).Scan(&columns, &tables, &applied)
	if err != nil || columns != 9 || tables != 30 || applied != 0 {
		t.Errorf("after the rollback: %d columns of memories, tables %d, 032 applied %d (%v)", columns, tables, applied, err)
	}
	rows, err := db.Query(`SELECT kind, text, source FROM memories ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var kind, text, source string
		if err := rows.Scan(&kind, &text, &source); err != nil {
			t.Fatal(err)
		}
		got = append(got, kind+"|"+text+"|"+source)
	}
	if want := "[exam|자료 밖 출제|note other|표로|user other|표준오차: confused — 표본분포와 헷갈림|chat]"; fmt.Sprint(got) != want {
		t.Errorf("memories after the rollback: %v, want %s", got, want)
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

func memoryTexts(t *testing.T, u *UserStore, course int64) []string {
	t.Helper()
	list, err := u.Memories(context.Background(), course)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, m := range list {
		text := m.Text
		if m.Level != "" {
			text = m.Concept + "/" + m.Level + ": " + text
		}
		out = append(out, text)
	}
	return out
}

// The AI's changes reach only what it may change: not a locked memory, not a
// memory of another course, not another user's memory. A concept it adds
// again changes the memory of that concept, with the new evidence beside the
// old. Every change is logged under the conversation it came from.
func TestApplyMemoryChangesOnlyWhatTheAIMay(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	stats, _ := alice.CreateCourse(ctx, "Statistics")
	os, _ := alice.CreateCourse(ctx, "OS")
	bobs, _ := bob.CreateCourse(ctx, "Bob's")
	keep := func(u *UserStore, m Memory) Memory {
		t.Helper()
		m.Enabled = true
		out, err := u.AddMemory(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	locked := keep(alice, Memory{CourseID: stats.ID, Kind: "exam", Text: "기말은 서술형", Source: "user", Locked: true})
	concept := keep(alice, Memory{CourseID: stats.ID, Kind: "concept", Concept: "표준오차", Level: "unknown", Text: "처음 봄", Source: "chat",
		Evidence: []MemoryRef{{Kind: "chat", ID: 1, Label: "first"}}})
	style := keep(alice, Memory{Kind: "style", Text: "표로 설명", Source: "chat"})
	other := keep(alice, Memory{CourseID: os.ID, Kind: "exam", Text: "OS 시험", Source: "chat"})
	bobs1 := keep(bob, Memory{CourseID: bobs.ID, Kind: "exam", Text: "bob's", Source: "chat"})

	from := MemoryFrom{Source: "chat", SessionID: 7, MessageID: 70}
	changes, err := alice.ApplyMemory(ctx, stats.ID, []MemoryOp{
		{Op: "update", ID: locked.ID, Memory: Memory{Kind: "exam", Text: "바뀜"}, From: from},
		{Op: "delete", ID: locked.ID, From: from},
		{Op: "delete", ID: other.ID, From: from},
		{Op: "delete", ID: bobs1.ID, From: from},
		{Op: "update", ID: bobs1.ID, Memory: Memory{Kind: "exam", Text: "alice was here"}, From: from},
		{Op: "add", Memory: Memory{CourseID: stats.ID, Kind: "concept", Concept: " 표준오차 ", Level: "confused", Text: "표본분포와 헷갈림", Source: "chat", Enabled: true,
			Evidence: []MemoryRef{{Kind: "chat", ID: 7, Label: "second"}}}, From: from},
		{Op: "add", Memory: Memory{CourseID: os.ID, Kind: "exam", Text: "another course", Source: "chat", Enabled: true}, From: from},
		{Op: "add", Memory: Memory{Kind: "profile", Text: "통계학과 2학년", Source: "chat", Enabled: true}, From: from},
		{Op: "delete", ID: style.ID, From: MemoryFrom{Source: "exam"}},
		{Op: "update", ID: 99999, Memory: Memory{Kind: "other", Text: "x"}, From: from},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range changes {
		got = append(got, fmt.Sprintf("%s %s %q %q %q %s/%d/%d", c.Action, c.Kind, c.Text, c.Before, c.BeforeLevel, c.Source, c.SessionID, c.MessageID))
	}
	want := []string{
		`update concept "표본분포와 헷갈림" "처음 봄" "unknown" chat/7/70`,
		`add profile "통계학과 2학년" "" "" chat/7/70`,
		`delete style "표로 설명" "" "" exam/0/0`,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("changes:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := memoryTexts(t, alice, stats.ID); fmt.Sprint(got) != "[기말은 서술형 표준오차/confused: 표본분포와 헷갈림]" {
		t.Errorf("Statistics: %v", got)
	}
	if got := memoryTexts(t, alice, os.ID); fmt.Sprint(got) != "[OS 시험]" {
		t.Errorf("OS: %v", got)
	}
	if got := memoryTexts(t, alice, 0); fmt.Sprint(got) != "[통계학과 2학년]" {
		t.Errorf("every course: %v", got)
	}
	if got := memoryTexts(t, bob, bobs.ID); fmt.Sprint(got) != "[bob's]" {
		t.Errorf("bob's: %v", got)
	}
	list, _ := alice.Memories(ctx, stats.ID)
	if ev := list[1].Evidence; len(ev) != 2 || ev[0].Label != "first" || ev[1].Label != "second" || list[1].ID != concept.ID || list[1].Source != "chat" {
		t.Errorf("the concept's evidence: %+v", list[1])
	}
	// Bob cannot change Alice's memories through a course of his.
	if changes, err := bob.ApplyMemory(ctx, bobs.ID, []MemoryOp{{Op: "delete", ID: concept.ID}, {Op: "update", ID: concept.ID, Memory: Memory{Kind: "concept", Text: "bob"}}}); err != nil || len(changes) != 0 {
		t.Errorf("bob on alice's memory: %+v %v", changes, err)
	}
	if _, err := bob.ApplyMemory(ctx, stats.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob on alice's course: %v", err)
	}

	// The log: by conversation, and by scope, newest first; another user sees none of it.
	log, err := alice.SessionMemoryLog(ctx, 7)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("the log of a session that is not hers: %+v %v", log, err)
	}
	recent, err := alice.MemoryLog(ctx, stats.ID, 10)
	if err != nil || len(recent) != 1 || recent[0].MemoryID != concept.ID {
		t.Errorf("Statistics' log: %+v %v", recent, err)
	}
	if recent, _ := alice.MemoryLog(ctx, 0, 10); len(recent) != 2 || recent[0].Action != "delete" {
		t.Errorf("the log for every course: %+v", recent)
	}
	if recent, err := bob.MemoryLog(ctx, 0, 10); err != nil || len(recent) != 0 {
		t.Errorf("bob's log: %+v %v", recent, err)
	}
	if _, err := bob.MemoryLog(ctx, stats.ID, 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob reads alice's course log: %v", err)
	}
}

// A user's chat messages and past exam answers are due once the AI keeping
// the memory has not read them and none came for a while; not when it is
// turned off, and turned on again it starts from then.
func TestDueMemories(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	c, _ := alice.CreateCourse(ctx, "Statistics")
	m := add(t, alice, c.ID, "f1", "week 6")
	session, err := alice.CreateChatSession(ctx, m.ID, 1, "s")
	if err != nil {
		t.Fatal(err)
	}
	later, earlier := time.Now().Add(time.Hour).UnixMilli(), time.Now().Add(-time.Hour).UnixMilli()
	due := func(chatQuiet, examQuiet int64) string {
		t.Helper()
		list, err := s.DueMemories(ctx, chatQuiet, examQuiet)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(list)
	}
	if got := due(later, later); got != "[]" {
		t.Fatalf("nothing said: %s", got)
	}
	// A question alone is not a conversation that ended.
	if _, err := alice.AddChatMessage(ctx, session.ID, ChatMessage{Role: "user", Text: "q"}, "q"); err != nil {
		t.Fatal(err)
	}
	if got := due(later, later); got != "[]" {
		t.Fatalf("a question without an answer: %s", got)
	}
	answer, err := alice.AddChatMessage(ctx, session.ID, ChatMessage{Role: "assistant", Text: "a"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := due(earlier, later); got != "[]" {
		t.Fatalf("a conversation going on: %s", got)
	}
	want := fmt.Sprintf("[{%d true false}]", alice.UserID())
	if got := due(later, later); got != want {
		t.Fatalf("a conversation that ended: %s, want %s", got, want)
	}
	chats, err := alice.MemoryChats(ctx, 0, 10)
	if err != nil || len(chats) != 2 || chats[1].ID != answer.ID || chats[1].CourseID != c.ID || chats[1].MaterialName != "f1.txt" || chats[1].Title != "q" {
		t.Fatalf("what the AI reads: %+v %v", chats, err)
	}
	if chats, err := bob.MemoryChats(ctx, 0, 10); err != nil || len(chats) != 0 {
		t.Fatalf("bob reads: %+v %v", chats, err)
	}
	if err := alice.MemoryRead(ctx, answer.ID, 0, 0); err != nil {
		t.Fatal(err)
	}
	if got := due(later, later); got != "[]" {
		t.Fatalf("after reading: %s", got)
	}
	if err := alice.MemoryRead(ctx, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	if st, _ := alice.MemoryState(ctx); st.ChatSeen != answer.ID {
		t.Fatalf("read went back: %+v", st)
	}

	// Off: nothing is due, whatever is said.
	if err := alice.SetMemoryAuto(ctx, false); err != nil {
		t.Fatal(err)
	}
	again := talk(t, alice, session.ID, "q2", "a2")
	if got := due(later, later); got != "[]" {
		t.Fatalf("turned off: %s", got)
	}
	if st, _ := alice.MemoryState(ctx); st.Auto || st.ChatSeen != answer.ID {
		t.Fatalf("turned off: %+v", st)
	}
	// On again: from what is said from then on.
	if err := alice.SetMemoryAuto(ctx, true); err != nil {
		t.Fatal(err)
	}
	if st, _ := alice.MemoryState(ctx); !st.Auto || st.ChatSeen != again.ID {
		t.Fatalf("turned on: %+v", st)
	}
	if err := alice.SetMemoryAuto(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := due(later, later); got != "[]" {
		t.Fatalf("turned on again: %s", got)
	}
	if st, _ := bob.MemoryState(ctx); !st.Auto {
		t.Fatalf("bob's: %+v", st)
	}
}
