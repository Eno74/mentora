package store

import (
	"context"
	"database/sql"
	"errors"

	"harness/internal/tenant"
)

// ErrConflict: the row is not in the state the change expects (a lecture note
// that is already finished, a part written twice).
var ErrConflict = errors.New("store: conflicting change")

// MaterialFile returns the user's material and the name of its stored file.
func (u *UserStore) MaterialFile(ctx context.Context, id int64) (Material, string, error) {
	var file string
	m, err := scanMaterial(u.db.QueryRow(ctx, `SELECT `+materialColumns+`, file FROM materials WHERE user_id = ?1 AND id = ?2`, id), &file)
	if errors.Is(err, sql.ErrNoRows) {
		return Material{}, "", ErrNotFound
	}
	return m, file, err
}

// Formats of a lecture note: how a version is written (028_note_sections.sql).
// A version is resumed and retried in its own format.
const (
	NoteFormatPages    = 1 // page by page, as the handout says it
	NoteFormatSections = 2 // by sections of pages, explained, with questions
	NoteFormatStory    = 3 // a story of the lecture, then every page explained and tagged (029_note_tags.sql)
)

// Tags of the blocks of a NoteFormatStory version (029_note_tags.sql): its
// story and its last block, and what a page is to the lecture.
const (
	TagStory      = "story"
	TagClosing    = "closing"
	TagCore       = "core"
	TagSupport    = "support"
	TagBackground = "background"
	TagMeta       = "meta"
)

// LectureNote is one version of the lecture note of a material.
type LectureNote struct {
	ID           int64
	MaterialID   int64
	Version      int
	JobID        int64
	Pages        int
	PagesDone    int
	Title        string
	Provider     string
	Model        string
	Rules        string // the memory it was started with, as the model reads it (study.memoryBlock)
	InputTokens  int
	OutputTokens int
	CreatedAt    int64
	FinishedAt   int64
	Format       int    // NoteFormatPages, NoteFormatSections or NoteFormatStory
	Outline      string // what the first run of a NoteFormatSections or NoteFormatStory version planned; "" before
}

// NoteBlock is one block of a lecture note and the pages it was written from.
type NoteBlock struct {
	PageFrom int
	PageTo   int
	Markdown string
	Skipped  string // why the pages are left out; then Markdown is empty
	// Failed marks a page whose note could not be written: the model's answer
	// was too long even for that page alone. It holds the page's place
	// (PageFrom = PageTo), with no Markdown, until a job writes it again.
	Failed bool
	// Tag is what the block is in a NoteFormatStory version (TagStory, …);
	// "" in the others.
	Tag string
}

const noteColumns = `id, material_id, version, job_id, pages, pages_done, title, provider, model, rules, input_tokens, output_tokens, created_at, finished_at, format, outline`

func scanNote(row interface{ Scan(...any) error }) (LectureNote, error) {
	var n LectureNote
	err := row.Scan(&n.ID, &n.MaterialID, &n.Version, &n.JobID, &n.Pages, &n.PagesDone, &n.Title, &n.Provider, &n.Model, &n.Rules,
		&n.InputTokens, &n.OutputTokens, &n.CreatedAt, &n.FinishedAt, &n.Format, &n.Outline)
	if errors.Is(err, sql.ErrNoRows) {
		return LectureNote{}, ErrNotFound
	}
	return n, err
}

// CreateLectureNote starts the next version of the lecture note of the user's
// material, written in format, and, in the same transaction, the job that
// writes it: enqueue gets the transaction and the new note's ID and returns
// the job's ID.
func (u *UserStore) CreateLectureNote(ctx context.Context, materialID int64, pages int, provider, rules string, format int,
	enqueue func(tx tenant.DB, noteID int64) (int64, error)) (LectureNote, error) {
	var note LectureNote
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var id int64
		err := tx.QueryRow(ctx, `INSERT INTO lecture_notes (user_id, material_id, version, pages, provider, rules, created_at, format)
			SELECT ?1, m.id, (SELECT COALESCE(MAX(n.version), 0) + 1 FROM lecture_notes n WHERE n.user_id = ?1 AND n.material_id = m.id), ?3, ?4, ?5, ?6, ?7
			FROM materials m WHERE m.user_id = ?1 AND m.id = ?2
			RETURNING id`, materialID, pages, provider, rules, now(), format).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		jobID, err := enqueue(tx, id)
		if err != nil {
			return err
		}
		note, err = scanNote(tx.QueryRow(ctx, `UPDATE lecture_notes SET job_id = ?3 WHERE user_id = ?1 AND id = ?2 RETURNING `+noteColumns, id, jobID))
		return err
	})
	return note, err
}

// ResumeLectureNote hands an unfinished version of a lecture note to a new
// job, which goes on after the pages already written. ErrConflict when the
// note is finished or its current job still runs (running says which).
func (u *UserStore) ResumeLectureNote(ctx context.Context, noteID int64, provider string, running func(tx tenant.DB, jobID int64) (bool, error),
	enqueue func(tx tenant.DB) (int64, error)) (LectureNote, error) {
	var note LectureNote
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		current, err := scanNote(tx.QueryRow(ctx, `SELECT `+noteColumns+` FROM lecture_notes WHERE user_id = ?1 AND id = ?2`, noteID))
		if err != nil {
			return err
		}
		if current.FinishedAt != 0 {
			return ErrConflict
		}
		busy, err := running(tx, current.JobID)
		if err != nil {
			return err
		}
		if busy {
			return ErrConflict
		}
		jobID, err := enqueue(tx)
		if err != nil {
			return err
		}
		note, err = scanNote(tx.QueryRow(ctx, `UPDATE lecture_notes SET job_id = ?3, provider = ?4 WHERE user_id = ?1 AND id = ?2 RETURNING `+noteColumns,
			noteID, jobID, provider))
		return err
	})
	return note, err
}

// RetryNotePage hands a failed page of a lecture note to a new job, which
// writes it again and, when the note is unfinished, goes on after the pages
// already written. ErrConflict when the page is not a failed one or the
// note's current job still runs (running says which).
func (u *UserStore) RetryNotePage(ctx context.Context, noteID int64, page int, provider string, running func(tx tenant.DB, jobID int64) (bool, error),
	enqueue func(tx tenant.DB) (int64, error)) (LectureNote, error) {
	var note LectureNote
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		current, err := scanNote(tx.QueryRow(ctx, `SELECT `+noteColumns+` FROM lecture_notes WHERE user_id = ?1 AND id = ?2`, noteID))
		if err != nil {
			return err
		}
		var failed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM lecture_note_blocks WHERE user_id = ?1 AND note_id = ?2 AND page_from = ?3 AND failed = 1)`,
			noteID, page).Scan(&failed); err != nil {
			return err
		}
		if !failed {
			return ErrConflict
		}
		busy, err := running(tx, current.JobID)
		if err != nil {
			return err
		}
		if busy {
			return ErrConflict
		}
		jobID, err := enqueue(tx)
		if err != nil {
			return err
		}
		note, err = scanNote(tx.QueryRow(ctx, `UPDATE lecture_notes SET job_id = ?3, provider = ?4 WHERE user_id = ?1 AND id = ?2 RETURNING `+noteColumns,
			noteID, jobID, provider))
		return err
	})
	return note, err
}

// WriteNotePage puts block, written by the note's current job, in the place
// of the failed block of its page (block.PageFrom). A block that failed again
// leaves the page failed; the tokens are counted either way. ErrNotFound when
// the note is gone, ErrConflict when it is no longer this job's or the page
// is not a failed one.
func (u *UserStore) WriteNotePage(ctx context.Context, noteID int64, block NoteBlock, part NotePart) (LectureNote, error) {
	var note LectureNote
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		current, err := scanNote(tx.QueryRow(ctx, `SELECT `+noteColumns+` FROM lecture_notes WHERE user_id = ?1 AND id = ?2`, noteID))
		if err != nil {
			return err
		}
		if current.JobID != part.JobID || block.PageTo != block.PageFrom {
			return ErrConflict
		}
		res, err := tx.Exec(ctx, `UPDATE lecture_note_blocks SET markdown = ?4, skipped = ?5, failed = ?6, tag = ?7
			WHERE user_id = ?1 AND note_id = ?2 AND page_from = ?3 AND failed = 1`, noteID, block.PageFrom, block.Markdown, block.Skipped, block.Failed, block.Tag)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrConflict
		}
		title := current.Title
		if title == "" {
			title = part.Title
		}
		note, err = scanNote(tx.QueryRow(ctx, `UPDATE lecture_notes SET title = ?3, model = ?4, input_tokens = input_tokens + ?5, output_tokens = output_tokens + ?6
			WHERE user_id = ?1 AND id = ?2 RETURNING `+noteColumns,
			noteID, title, part.Model, part.InputTokens, part.OutputTokens))
		return err
	})
	return note, err
}

// SetNoteOutline keeps what the first run of a version written by sections
// planned (outline) and the blocks it wrote to go first (the overview), before
// any page is written. ErrNotFound when the note is gone, ErrConflict when it
// is no longer this job's or already has an outline or blocks.
func (u *UserStore) SetNoteOutline(ctx context.Context, noteID int64, outline string, part NotePart) (LectureNote, error) {
	var note LectureNote
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		current, err := scanNote(tx.QueryRow(ctx, `SELECT `+noteColumns+` FROM lecture_notes WHERE user_id = ?1 AND id = ?2`, noteID))
		if err != nil {
			return err
		}
		var blocks int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM lecture_note_blocks WHERE user_id = ?1 AND note_id = ?2`, noteID).Scan(&blocks); err != nil {
			return err
		}
		if current.JobID != part.JobID || current.Outline != "" || current.FinishedAt != 0 || blocks != 0 {
			return ErrConflict
		}
		for i, b := range part.Blocks {
			if _, err := tx.Exec(ctx, `INSERT INTO lecture_note_blocks (user_id, note_id, seq, page_from, page_to, markdown, skipped, failed, tag) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`,
				noteID, i+1, b.PageFrom, b.PageTo, b.Markdown, b.Skipped, b.Failed, b.Tag); err != nil {
				return err
			}
		}
		title := current.Title
		if title == "" {
			title = part.Title
		}
		note, err = scanNote(tx.QueryRow(ctx, `UPDATE lecture_notes SET outline = ?3, title = ?4, model = ?5,
			input_tokens = input_tokens + ?6, output_tokens = output_tokens + ?7
			WHERE user_id = ?1 AND id = ?2 RETURNING `+noteColumns,
			noteID, outline, title, part.Model, part.InputTokens, part.OutputTokens))
		return err
	})
	return note, err
}

// LectureNote returns one version of a lecture note of the user.
func (u *UserStore) LectureNote(ctx context.Context, id int64) (LectureNote, error) {
	return scanNote(u.db.QueryRow(ctx, `SELECT `+noteColumns+` FROM lecture_notes WHERE user_id = ?1 AND id = ?2`, id))
}

// LectureNotes lists the versions of the lecture note of the user's material,
// newest first.
func (u *UserStore) LectureNotes(ctx context.Context, materialID int64) ([]LectureNote, error) {
	rows, err := u.db.Query(ctx, `SELECT `+noteColumns+` FROM lecture_notes WHERE user_id = ?1 AND material_id = ?2 ORDER BY version DESC`, materialID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LectureNote
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// NoteBlocks returns the blocks of a lecture note in order.
func (u *UserStore) NoteBlocks(ctx context.Context, noteID int64) ([]NoteBlock, error) {
	rows, err := u.db.Query(ctx, `SELECT page_from, page_to, markdown, skipped, failed, tag FROM lecture_note_blocks WHERE user_id = ?1 AND note_id = ?2 ORDER BY seq`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NoteBlock
	for rows.Next() {
		var b NoteBlock
		if err := rows.Scan(&b.PageFrom, &b.PageTo, &b.Markdown, &b.Skipped, &b.Failed, &b.Tag); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// NotePart is what one run wrote: the blocks for the pages after the note's
// pages_done up to PagesDone.
type NotePart struct {
	JobID        int64 // the job writing it; a part of a job that was replaced is refused
	Title        string
	Model        string
	Blocks       []NoteBlock
	PagesDone    int
	InputTokens  int
	OutputTokens int
}

// AddNotePart appends a part to a lecture note. ErrNotFound when the note is
// gone, ErrConflict when it is no longer this job's or the part does not
// start where the note stops.
func (u *UserStore) AddNotePart(ctx context.Context, noteID int64, from int, part NotePart) (LectureNote, error) {
	var note LectureNote
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		current, err := scanNote(tx.QueryRow(ctx, `SELECT `+noteColumns+` FROM lecture_notes WHERE user_id = ?1 AND id = ?2`, noteID))
		if err != nil {
			return err
		}
		if current.JobID != part.JobID || current.PagesDone != from-1 || current.FinishedAt != 0 || part.PagesDone > current.Pages {
			return ErrConflict
		}
		var seq int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM lecture_note_blocks WHERE user_id = ?1 AND note_id = ?2`, noteID).Scan(&seq); err != nil {
			return err
		}
		for _, b := range part.Blocks {
			seq++
			if _, err := tx.Exec(ctx, `INSERT INTO lecture_note_blocks (user_id, note_id, seq, page_from, page_to, markdown, skipped, failed, tag) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`,
				noteID, seq, b.PageFrom, b.PageTo, b.Markdown, b.Skipped, b.Failed, b.Tag); err != nil {
				return err
			}
		}
		finished := int64(0)
		if part.PagesDone == current.Pages {
			finished = now()
		}
		title := current.Title
		if title == "" {
			title = part.Title
		}
		note, err = scanNote(tx.QueryRow(ctx, `UPDATE lecture_notes SET pages_done = ?3, title = ?4, model = ?5,
			input_tokens = input_tokens + ?6, output_tokens = output_tokens + ?7, finished_at = ?8
			WHERE user_id = ?1 AND id = ?2 RETURNING `+noteColumns,
			noteID, part.PagesDone, title, part.Model, part.InputTokens, part.OutputTokens, finished))
		return err
	})
	return note, err
}
