package store

import (
	"context"
	"os"
	"testing"

	"harness/internal/tenant"
)

// The blocks of a note of a story and pages keep their tags, a page written
// again its new tag; the rollback of 029 leaves the blocks without them, and
// applying 029 again gives them none.
func TestNoteBlocksKeepTagsAndRollback(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "OS")
	m := add(t, u, c.ID, "lecture", "--- page 1 ---\na\n--- page 2 ---\nb")
	note, err := u.CreateLectureNote(ctx, m.ID, 2, "anthropic", "", NoteFormatStory, func(tenant.DB, int64) (int64, error) { return 7, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.SetNoteOutline(ctx, note.ID, `{"closing":""}`, NotePart{JobID: 7, Blocks: []NoteBlock{{PageFrom: 1, PageTo: 1, Markdown: "story", Tag: TagStory}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := u.AddNotePart(ctx, note.ID, 1, NotePart{JobID: 7, PagesDone: 2, Blocks: []NoteBlock{
		{PageFrom: 1, PageTo: 1, Markdown: "cover", Tag: TagMeta}, {PageFrom: 2, PageTo: 2, Failed: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := u.WriteNotePage(ctx, note.ID, NoteBlock{PageFrom: 2, PageTo: 2, Markdown: "page 2", Tag: TagCore}, NotePart{JobID: 7}); err != nil {
		t.Fatal(err)
	}
	blocks, err := u.NoteBlocks(ctx, note.ID)
	if err != nil || len(blocks) != 3 || blocks[0].Tag != TagStory || blocks[1].Tag != TagMeta || blocks[2].Tag != TagCore || blocks[2].Markdown != "page 2" {
		t.Fatalf("blocks: %+v, %v", blocks, err)
	}

	rollback, err := os.ReadFile("rollback/029_note_tags.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(string(rollback)); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	var columns, applied int
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM pragma_table_info('lecture_note_blocks') WHERE name = 'tag'), (SELECT count(*) FROM schema_migrations WHERE name = '029_note_tags.sql')`).
		Scan(&columns, &applied); err != nil || columns != 0 || applied != 0 {
		t.Errorf("after the rollback: %d tag columns, applied %d (%v)", columns, applied, err)
	}
	if err := migrate(s.db); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	if blocks, err := u.NoteBlocks(ctx, note.ID); err != nil || len(blocks) != 3 || blocks[0].Tag != "" || blocks[0].Markdown != "story" {
		t.Errorf("blocks after applying 029 again: %+v, %v", blocks, err)
	}
}
