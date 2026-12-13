package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"harness/internal/tenant"
)

// MaxTranscriptsPerMaterial caps the transcripts paired with one material.
const MaxTranscriptsPerMaterial = 20

// Transcript is a class transcript paired with one or more PDF materials.
type Transcript struct {
	ID         int64
	CourseID   int64
	MaterialID int64 // the first of Materials
	// Materials are the PDFs the transcript covers, in the order they were
	// taught. The pages of its paragraphs count through them one after
	// another (Locate).
	Materials []TranscriptMaterial
	// MaterialsBy is "user" when the student picked the PDFs by hand, "" when
	// the guess of the transcript's week did.
	MaterialsBy  string
	Modified     string // the file's time on the student's computer, or ""
	PlaceWait    string // the provider it waits for its turn to be placed by, or ""
	Week         int    // the week of the class, 0 when not known
	Name         string
	Format       string
	RollCalls    int
	Names        int
	Masked       int
	JobID        int64
	Provider     string
	Model        string
	InputTokens  int
	OutputTokens int
	CreatedAt    int64
	FinishedAt   int64
	Paragraphs   int
	Pending      int // paragraphs left for a model
	Failed       int // of those, the ones a model could not place (TranscriptParagraph.Failed)
}

// TranscriptMaterial is a PDF a transcript covers.
type TranscriptMaterial struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	First int    `json:"first"` // pages of the transcript's PDFs before this one
	Pages int    `json:"pages"`
}

// Pages is the number of pages of the transcript's PDFs together.
func (t Transcript) Pages() int {
	if len(t.Materials) == 0 {
		return 0
	}
	last := t.Materials[len(t.Materials)-1]
	return last.First + last.Pages
}

// Locate turns a page of the transcript's PDFs taken together into the PDF it
// is on and the page there.
func (t Transcript) Locate(page int) (materialID int64, materialPage int) {
	for _, m := range t.Materials {
		if page > m.First && page <= m.First+m.Pages {
			return m.ID, page - m.First
		}
	}
	return 0, 0
}

// TranscriptParagraph is a paragraph of a transcript and where it was placed.
type TranscriptParagraph struct {
	Seq        int
	Start, End int64 // milliseconds, -1 without times
	Text       string
	Page       int    // of the transcript's PDFs taken together (Transcript.Locate)
	Kind       string // explain, extra (read through paragraphKind)
	Decided    string // text, order, model, pending
	From, To   int    // the pages a model chooses from while pending
	// Failed marks a pending paragraph a model could not place: its answer
	// was too long even for this paragraph alone.
	Failed bool
}

// paragraphKind is the kind of a paragraph p as it is read. Paragraphs kept
// before the exam kind was removed (item 116) may still be 'exam' in the
// table; they read as what the page explains when their text placed them,
// else as what the material does not have.
const paragraphKind = `CASE WHEN p.kind != 'exam' THEN p.kind WHEN p.decided = 'text' THEN 'explain' ELSE 'extra' END`

// NewTranscript is a transcript read, filtered and placed, ready to keep.
type NewTranscript struct {
	// Materials are the PDFs it covers, in order; the pages of Paragraphs
	// count through them.
	Materials                []int64
	MaterialsBy              string // "user" or ""
	Modified                 string
	Week                     int
	Name                     string
	Format                   string
	RollCalls, Names, Masked int
	Paragraphs               []TranscriptParagraph
	SHA256                   string // hex, of the uploaded file
}

const transcriptColumns = `t.id, m.course_id, t.material_id,
	(SELECT json_group_array(json_object('id', l.material_id, 'name', lm.name, 'first', l.first_page, 'pages', l.pages) ORDER BY l.position)
		FROM transcript_materials l JOIN materials lm ON lm.user_id = l.user_id AND lm.id = l.material_id
		WHERE l.user_id = t.user_id AND l.transcript_id = t.id),
	t.materials_by, t.modified, t.place_wait, t.week, t.name, t.format, t.roll_calls, t.names, t.masked, t.job_id, t.provider, t.model,
	t.input_tokens, t.output_tokens, t.created_at, t.finished_at,
	(SELECT COUNT(*) FROM transcript_paragraphs p WHERE p.user_id = t.user_id AND p.transcript_id = t.id),
	(SELECT COUNT(*) FROM transcript_paragraphs p WHERE p.user_id = t.user_id AND p.transcript_id = t.id AND p.decided = 'pending'),
	(SELECT COUNT(*) FROM transcript_paragraphs p WHERE p.user_id = t.user_id AND p.transcript_id = t.id AND p.decided = 'pending' AND p.failed = 1)`

const transcriptFrom = ` FROM transcripts t JOIN materials m ON m.user_id = t.user_id AND m.id = t.material_id`

func scanTranscript(row interface{ Scan(...any) error }) (Transcript, error) {
	var t Transcript
	var materials string
	err := row.Scan(&t.ID, &t.CourseID, &t.MaterialID, &materials, &t.MaterialsBy, &t.Modified, &t.PlaceWait, &t.Week, &t.Name, &t.Format, &t.RollCalls, &t.Names, &t.Masked, &t.JobID, &t.Provider, &t.Model,
		&t.InputTokens, &t.OutputTokens, &t.CreatedAt, &t.FinishedAt, &t.Paragraphs, &t.Pending, &t.Failed)
	if errors.Is(err, sql.ErrNoRows) {
		return Transcript{}, ErrNotFound
	}
	if err != nil {
		return Transcript{}, err
	}
	return t, json.Unmarshal([]byte(materials), &t.Materials)
}

func (u *UserStore) transcripts(ctx context.Context, where string, arg int64) ([]Transcript, error) {
	rows, err := u.db.Query(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND `+where+` ORDER BY t.id`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transcript
	for rows.Next() {
		t, err := scanTranscript(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AddTranscript keeps a transcript of the user's PDF materials t.Materials.
// ErrNotFound when one of them is not the user's, ErrLimit when one has
// MaxTranscriptsPerMaterial already. A transcript with nothing pending is
// finished at once.
func (u *UserStore) AddTranscript(ctx context.Context, t NewTranscript) (Transcript, error) {
	if len(t.Materials) == 0 {
		return Transcript{}, ErrNotFound
	}
	var out Transcript
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		pages := make([]int, len(t.Materials))
		for i, id := range t.Materials {
			var count int
			err := tx.QueryRow(ctx, `SELECT m.pages, (SELECT COUNT(*) FROM transcript_materials l WHERE l.user_id = m.user_id AND l.material_id = m.id)
				FROM materials m WHERE m.user_id = ?1 AND m.id = ?2`, id).Scan(&pages[i], &count)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if count >= MaxTranscriptsPerMaterial {
				return ErrLimit
			}
		}
		finished := now()
		for _, p := range t.Paragraphs {
			if p.Decided == "pending" {
				finished = 0
				break
			}
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO transcripts (user_id, material_id, materials_by, modified, week, name, format, roll_calls, names, masked, sha256, created_at, finished_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13) RETURNING id`,
			t.Materials[0], t.MaterialsBy, t.Modified, t.Week, t.Name, t.Format, t.RollCalls, t.Names, t.Masked, t.SHA256, now(), finished).Scan(&id); err != nil {
			return err
		}
		if err := linkMaterials(ctx, tx, id, t.Materials, pages); err != nil {
			return err
		}
		for i, p := range t.Paragraphs {
			if _, err := tx.Exec(ctx, `INSERT INTO transcript_paragraphs (user_id, transcript_id, seq, start_ms, end_ms, text, page, kind, decided, page_from, page_to)
				VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)`,
				id, i+1, p.Start, p.End, p.Text, p.Page, p.Kind, p.Decided, p.From, p.To); err != nil {
				return err
			}
		}
		var err error
		out, err = scanTranscript(tx.QueryRow(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND t.id = ?2`, id))
		return err
	})
	return out, err
}

// linkMaterials records the PDFs of a transcript, in order, with their pages.
func linkMaterials(ctx context.Context, tx tenant.DB, id int64, materials []int64, pages []int) error {
	first := 0
	for i, material := range materials {
		if _, err := tx.Exec(ctx, `INSERT INTO transcript_materials (user_id, transcript_id, position, material_id, first_page, pages)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6)`, id, i, material, first, pages[i]); err != nil {
			return err
		}
		first += pages[i]
	}
	return nil
}

// Transcript returns one transcript of the user.
func (u *UserStore) Transcript(ctx context.Context, id int64) (Transcript, error) {
	return scanTranscript(u.db.QueryRow(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND t.id = ?2`, id))
}

// Transcripts lists the transcripts that cover the user's material, oldest
// first.
func (u *UserStore) Transcripts(ctx context.Context, materialID int64) ([]Transcript, error) {
	return u.transcripts(ctx, `EXISTS (SELECT 1 FROM transcript_materials l WHERE l.user_id = t.user_id AND l.transcript_id = t.id AND l.material_id = ?2)`, materialID)
}

// CourseTranscripts lists the transcripts of every material of the user's
// course, oldest first.
func (u *UserStore) CourseTranscripts(ctx context.Context, courseID int64) ([]Transcript, error) {
	return u.transcripts(ctx, `m.course_id = ?2`, courseID)
}

// TranscriptParagraphs returns the paragraphs of a transcript in order; only
// the pending ones when pending is set.
func (u *UserStore) TranscriptParagraphs(ctx context.Context, id int64, pending bool) ([]TranscriptParagraph, error) {
	query := `SELECT p.seq, p.start_ms, p.end_ms, p.text, p.page, ` + paragraphKind + `, p.decided, p.page_from, p.page_to, p.failed
		FROM transcript_paragraphs p WHERE p.user_id = ?1 AND p.transcript_id = ?2`
	if pending {
		query += ` AND p.decided = 'pending'`
	}
	rows, err := u.db.Query(ctx, query+` ORDER BY p.seq`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TranscriptParagraph
	for rows.Next() {
		var p TranscriptParagraph
		if err := rows.Scan(&p.Seq, &p.Start, &p.End, &p.Text, &p.Page, &p.Kind, &p.Decided, &p.From, &p.To, &p.Failed); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TranscriptOpening is the text of the first paragraphs of a transcript, up
// to some chars characters.
func (u *UserStore) TranscriptOpening(ctx context.Context, id int64, chars int) (string, error) {
	rows, err := u.db.Query(ctx, `SELECT text FROM transcript_paragraphs WHERE user_id = ?1 AND transcript_id = ?2 ORDER BY seq LIMIT 200`, id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() && b.Len() < chars {
		var text string
		if err := rows.Scan(&text); err != nil {
			return "", err
		}
		b.WriteString(text)
		b.WriteByte('\n')
	}
	return b.String(), rows.Err()
}

// StartTranscriptJob hands the pending paragraphs of a transcript to a new
// job. again clears the failed marks, so the job tries those paragraphs too;
// a job taking over the rest of another's work leaves them. ErrConflict when
// nothing is pending or the current job still runs (running says which).
func (u *UserStore) StartTranscriptJob(ctx context.Context, id int64, provider string, again bool, running func(tx tenant.DB, jobID int64) (bool, error),
	enqueue func(tx tenant.DB) (int64, error)) (Transcript, error) {
	var out Transcript
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		current, err := scanTranscript(tx.QueryRow(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND t.id = ?2`, id))
		if err != nil {
			return err
		}
		if current.FinishedAt != 0 || current.Pending == 0 {
			return ErrConflict
		}
		if current.JobID != 0 {
			busy, err := running(tx, current.JobID)
			if err != nil {
				return err
			}
			if busy {
				return ErrConflict
			}
		}
		jobID, err := enqueue(tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE transcripts SET job_id = ?3, provider = ?4, place_wait = '' WHERE user_id = ?1 AND id = ?2`, id, jobID, provider); err != nil {
			return err
		}
		if again {
			if _, err := tx.Exec(ctx, `UPDATE transcript_paragraphs SET failed = 0 WHERE user_id = ?1 AND transcript_id = ?2 AND failed = 1`, id); err != nil {
				return err
			}
		}
		out, err = scanTranscript(tx.QueryRow(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND t.id = ?2`, id))
		return err
	})
	return out, err
}

// Placed is where a model put a pending paragraph.
type Placed struct {
	Seq  int
	Page int
	Kind string
}

// TranscriptPart is what one model run decided.
type TranscriptPart struct {
	JobID        int64 // the job that ran it; a part of a job that was replaced is refused
	Model        string
	Placed       []Placed
	Failed       []int // paragraphs (Seq) it could not place; they stay pending, marked failed
	InputTokens  int
	OutputTokens int
}

// PlaceParagraphs saves what a model decided for pending paragraphs.
// ErrNotFound when the transcript is gone, ErrConflict when it is no longer
// this job's. A paragraph no longer pending is left as it is. The transcript
// is finished when nothing is left pending.
func (u *UserStore) PlaceParagraphs(ctx context.Context, id int64, part TranscriptPart) (Transcript, error) {
	var out Transcript
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var jobID int64
		err := tx.QueryRow(ctx, `SELECT job_id FROM transcripts WHERE user_id = ?1 AND id = ?2`, id).Scan(&jobID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if jobID != part.JobID {
			return ErrConflict
		}
		for _, p := range part.Placed {
			if _, err := tx.Exec(ctx, `UPDATE transcript_paragraphs SET page = ?4, kind = ?5, decided = 'model'
				WHERE user_id = ?1 AND transcript_id = ?2 AND seq = ?3 AND decided = 'pending'`, id, p.Seq, p.Page, p.Kind); err != nil {
				return err
			}
		}
		for _, seq := range part.Failed {
			if _, err := tx.Exec(ctx, `UPDATE transcript_paragraphs SET failed = 1
				WHERE user_id = ?1 AND transcript_id = ?2 AND seq = ?3 AND decided = 'pending'`, id, seq); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE transcripts SET model = ?3, input_tokens = input_tokens + ?4, output_tokens = output_tokens + ?5,
			finished_at = CASE WHEN EXISTS (SELECT 1 FROM transcript_paragraphs p WHERE p.user_id = ?1 AND p.transcript_id = ?2 AND p.decided = 'pending') THEN 0 ELSE ?6 END
			WHERE user_id = ?1 AND id = ?2`, id, part.Model, part.InputTokens, part.OutputTokens, now()); err != nil {
			return err
		}
		out, err = scanTranscript(tx.QueryRow(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND t.id = ?2`, id))
		return err
	})
	return out, err
}

// DeleteTranscript removes a transcript and its paragraphs.
func (u *UserStore) DeleteTranscript(ctx context.Context, id int64) error {
	res, err := u.db.Exec(ctx, `DELETE FROM transcripts WHERE user_id = ?1 AND id = ?2`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Remark is a paragraph of a transcript of the course, with where it was
// said: its Page is that of the material.
type Remark struct {
	TranscriptID   int64
	TranscriptName string
	MaterialID     int64
	MaterialName   string
	TranscriptParagraph
}

// MaxRemarks bounds the remarks one course lists.
const MaxRemarks = 2000

// Remarks lists what the transcripts of the user's course say that the
// materials do not (kind extra), by material, transcript and order.
func (u *UserStore) Remarks(ctx context.Context, courseID int64) ([]Remark, error) {
	rows, err := u.db.Query(ctx, `SELECT t.id, t.name, m.id, m.name, p.seq, p.start_ms, p.end_ms, p.text, p.page - l.first_page, 'extra', p.decided, p.page_from, p.page_to
		FROM transcript_paragraphs p
		JOIN transcripts t ON t.user_id = p.user_id AND t.id = p.transcript_id
		JOIN transcript_materials l ON l.user_id = p.user_id AND l.transcript_id = p.transcript_id AND p.page > l.first_page AND p.page <= l.first_page + l.pages
		JOIN materials m ON m.user_id = l.user_id AND m.id = l.material_id
		WHERE p.user_id = ?1 AND m.course_id = ?2 AND p.kind IN ('extra', 'exam') AND `+paragraphKind+` = 'extra'
		ORDER BY m.id, t.id, p.seq LIMIT ?3`, courseID, MaxRemarks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Remark
	for rows.Next() {
		var r Remark
		p := &r.TranscriptParagraph
		if err := rows.Scan(&r.TranscriptID, &r.TranscriptName, &r.MaterialID, &r.MaterialName,
			&p.Seq, &p.Start, &p.End, &p.Text, &p.Page, &p.Kind, &p.Decided, &p.From, &p.To); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
