package store

import (
	"context"
	"os"
	"slices"
	"testing"

	"harness/internal/study/search"
	"harness/internal/tenant"
)

func paged(pages ...string) string {
	out := ""
	for i, p := range pages {
		out += "--- page " + string(rune('1'+i)) + " ---\n" + p + "\n"
	}
	return out
}

// found searches the user's course for words, leaving out the material
// exclude, and returns "material:source:page" of each page found.
func found(t *testing.T, u *UserStore, courseID, exclude int64, words string) []string {
	t.Helper()
	ctx := context.Background()
	if err := u.IndexCourse(ctx, courseID); err != nil {
		t.Fatal(err)
	}
	hits, err := u.SearchCourse(ctx, courseID, exclude, search.Match(search.Terms(words, 10)), 20)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, h := range hits {
		out = append(out, h.Material+":"+h.Source+":"+string(rune('0'+h.Page)))
	}
	slices.Sort(out)
	return out
}

// A search sees only the user's own materials of the one course, never the
// material on screen, another course of the user, or another user's course,
// though the index holds them all.
func TestSearchStaysInTheUsersCourse(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	ds, _ := alice.CreateCourse(ctx, "자료구조")
	other, _ := alice.CreateCourse(ctx, "운영체제")
	bobs, _ := bob.CreateCourse(ctx, "자료구조")
	onScreen := add(t, alice, ds.ID, "week4", paged("스택은 LIFO 구조다."))
	add(t, alice, ds.ID, "week3", paged("배열과 연결 리스트", "스택에서 pop은 맨 위를 꺼낸다."))
	add(t, alice, other.ID, "os", paged("커널 스택과 사용자 스택"))
	add(t, bob, bobs.ID, "bob", paged("스택은 접시 더미와 같다."))

	if got := found(t, alice, ds.ID, onScreen.ID, "스택이 뭐야?"); !slices.Equal(got, []string{"week3.txt:material:2"}) {
		t.Errorf("alice found %v", got)
	}
	if got := found(t, bob, bobs.ID, 0, "스택"); !slices.Equal(got, []string{"bob.txt:material:1"}) {
		t.Errorf("bob found %v", got)
	}
	// Bob naming Alice's course finds nothing of hers.
	if got := found(t, bob, ds.ID, 0, "스택"); len(got) != 0 {
		t.Errorf("bob searched alice's course and found %v", got)
	}
}

// Words are found inside Korean compounds and with particles, and English
// words by their stem.
func TestSearchFindsKoreanAndEnglishWords(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "DS")
	add(t, u, c.ID, "trees", paged("이진 탐색 트리는 자료구조의 하나다.", "Pointers link the nodes."))
	add(t, u, c.ID, "queue", paged("큐가 비면 dequeue는 실패한다."))
	for words, want := range map[string][]string{
		"구조":      {"trees.txt:material:1"},
		"탐색트리":    {"trees.txt:material:1"},
		"pointer": {"trees.txt:material:2"},
		"큐 구현":    {"queue.txt:material:1"}, // a word of one character, with a particle in the text
	} {
		if got := found(t, u, c.ID, 0, words); !slices.Equal(got, want) {
			t.Errorf("%q found %v, want %v", words, got, want)
		}
	}
}

// The index follows a material's text, its lecture note and the
// transcripts on it, whatever changes them, and forgets a deleted material.
func TestSearchFollowsChanges(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "DS")
	m := add(t, u, c.ID, "week1", paged("해시 테이블", "충돌 처리"))

	if got := found(t, u, c.ID, 0, "해시"); !slices.Equal(got, []string{"week1.txt:material:1"}) {
		t.Fatalf("new material: %v", got)
	}
	if _, err := s.db.Exec(`UPDATE materials SET text = ? WHERE id = ?`, paged("이진 트리", "충돌 처리"), m.ID); err != nil {
		t.Fatal(err)
	}
	if got := found(t, u, c.ID, 0, "해시"); len(got) != 0 {
		t.Errorf("old text still found: %v", got)
	}

	// A lecture note: the blocks of the version the lecture screen opens.
	note, err := u.CreateLectureNote(ctx, m.ID, 2, "anthropic", "", NoteFormatPages, func(tenant.DB, int64) (int64, error) { return 1, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.AddNotePart(ctx, note.ID, 1, NotePart{JobID: 1, PagesDone: 2, Blocks: []NoteBlock{
		{PageFrom: 1, PageTo: 1, Skipped: "표지"},
		{PageFrom: 2, PageTo: 2, Markdown: "선형 탐사로 **충돌**을 푼다."},
	}}); err != nil {
		t.Fatal(err)
	}
	if got := found(t, u, c.ID, 0, "선형 탐사"); !slices.Equal(got, []string{"week1.txt:note:2"}) {
		t.Errorf("note: %v", got)
	}

	// A transcript over two materials counts its pages through both.
	m2 := add(t, u, c.ID, "week2", paged("그래프"))
	for _, q := range []string{
		`INSERT INTO transcripts (id, user_id, material_id, name, format, created_at) VALUES (1, ?1, ?2, 'class', 'txt', 0)`,
		`INSERT INTO transcript_materials (user_id, transcript_id, position, material_id, first_page, pages) VALUES (?1, 1, 0, ?2, 0, 2), (?1, 1, 1, ?3, 2, 1)`,
		`INSERT INTO transcript_paragraphs (user_id, transcript_id, seq, start_ms, end_ms, text, page, kind, decided, page_from, page_to)
		 VALUES (?1, 1, 1, 0, 0, '이건 시험에 나온다', 2, 'exam', 'text', 2, 2), (?1, 1, 2, 0, 0, '다익스트라는 음수 간선에 안 된다', 3, 'extra', 'text', 3, 3)`,
	} {
		if _, err := s.db.Exec(q, u.UserID(), m.ID, m2.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := found(t, u, c.ID, 0, "시험"); !slices.Equal(got, []string{"week1.txt:transcript:2"}) {
		t.Errorf("transcript on the first material: %v", got)
	}
	if got := found(t, u, c.ID, 0, "다익스트라"); !slices.Equal(got, []string{"week2.txt:transcript:1"}) {
		t.Errorf("transcript on the second material: %v", got)
	}

	if _, err := u.DeleteMaterial(ctx, m2.ID); err != nil {
		t.Fatal(err)
	}
	if got := found(t, u, c.ID, 0, "그래프"); len(got) != 0 {
		t.Errorf("deleted material found: %v", got)
	}
	var left int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM search_index WHERE search_index MATCH '"그래"'`).Scan(&left); err != nil || left != 0 {
		t.Errorf("index keeps %d pages of the deleted material (%v)", left, err)
	}
}

// The migration marks the materials there are; its rollback leaves a
// database a build before it runs on, and applying it again indexes them.
func TestSearchMigrationAndRollback(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "DS")
	rollback, err := os.ReadFile("rollback/026_course_search.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(string(rollback)); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	// Written by a build before 026: no triggers mark it.
	add(t, u, c.ID, "old", paged("힙 정렬"))
	if err := migrate(s.db); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	if got := found(t, u, c.ID, 0, "힙 정렬"); !slices.Equal(got, []string{"old.txt:material:1"}) {
		t.Errorf("material from before the migration: %v", got)
	}
}

func TestNotePiecesFollowPageChips(t *testing.T) {
	pieces := notePieces(3, "### 절\n소개\n| 단서 | 정리 |\n| 정의? | 에포크 이후 초 [p.4] |\n| 실패? | ‖(time_t)-1‖ [p.5–6] |\n덧붙임")
	want := []searchPage{
		{SearchNote, 3, "### 절\n소개\n| 단서 | 정리 |"},
		{SearchNote, 4, "| 정의? | 에포크 이후 초  |"},
		{SearchNote, 5, "| 실패? |  (time_t)-1   |\n덧붙임"},
	}
	if len(pieces) != len(want) {
		t.Fatalf("pieces = %+v", pieces)
	}
	for i := range want {
		if pieces[i] != want[i] {
			t.Fatalf("piece %d = %+v, want %+v", i, pieces[i], want[i])
		}
	}
	if got := notePieces(7, "쪽마다 쓴 노트"); len(got) != 1 || got[0].page != 7 {
		t.Fatalf("a block without chips = %+v", got)
	}
}
