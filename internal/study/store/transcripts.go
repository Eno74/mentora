package store

import (
	"context"
	"database/sql"
	"errors"

	"harness/internal/tenant"
)

// MaxTranscriptsPerMaterial caps the transcripts paired with one material.
const MaxTranscriptsPerMaterial = 20

// OffMaterial returns what the student noted about whether the course's exam
// asks what the materials do not have, "" when nothing. ErrNotFound when the
// course is not the user's.
func (u *UserStore) OffMaterial(ctx context.Context, courseID int64) (string, error) {
	var note string
	err := u.db.QueryRow(ctx, `SELECT COALESCE((SELECT s.off_material FROM course_settings s WHERE s.user_id = c.user_id AND s.course_id = c.id), '')
		FROM courses c WHERE c.user_id = ?1 AND c.id = ?2`, courseID).Scan(&note)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return note, err
}

// SetOffMaterial stores that note.
func (u *UserStore) SetOffMaterial(ctx context.Context, courseID int64, note string) error {
	res, err := u.db.Exec(ctx, `INSERT INTO course_settings (user_id, course_id, off_material, updated_at)
		SELECT ?1, c.id, ?3, ?4 FROM courses c WHERE c.user_id = ?1 AND c.id = ?2
		ON CONFLICT (user_id, course_id) DO UPDATE SET off_material = excluded.off_material, updated_at = excluded.updated_at`,
		courseID, note, now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Transcript is a class transcript paired with a material.
type Transcript struct {
	ID           int64
	MaterialID   int64
	MaterialName string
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
}

// TranscriptParagraph is a paragraph of a transcript and where it was placed.
type TranscriptParagraph struct {
	Seq        int
	Start, End int64 // milliseconds, -1 without times
	Text       string
	Page       int
	Kind       string // explain, extra, exam
	Decided    string // text, order, model, pending
	From, To   int    // the pages a model chooses from while pending
}

// NewTranscript is a transcript read, filtered and placed, ready to keep.
type NewTranscript struct {
	Name                     string
	Format                   string
	RollCalls, Names, Masked int
	Paragraphs               []TranscriptParagraph
}

const transcriptColumns = `t.id, t.material_id, m.name, t.name, t.format, t.roll_calls, t.names, t.masked, t.job_id, t.provider, t.model,
	t.input_tokens, t.output_tokens, t.created_at, t.finished_at,
	(SELECT COUNT(*) FROM transcript_paragraphs p WHERE p.user_id = t.user_id AND p.transcript_id = t.id),
	(SELECT COUNT(*) FROM transcript_paragraphs p WHERE p.user_id = t.user_id AND p.transcript_id = t.id AND p.decided = 'pending')`

const transcriptFrom = ` FROM transcripts t JOIN materials m ON m.user_id = t.user_id AND m.id = t.material_id`

func scanTranscript(row interface{ Scan(...any) error }) (Transcript, error) {
	var t Transcript
	err := row.Scan(&t.ID, &t.MaterialID, &t.MaterialName, &t.Name, &t.Format, &t.RollCalls, &t.Names, &t.Masked, &t.JobID, &t.Provider, &t.Model,
		&t.InputTokens, &t.OutputTokens, &t.CreatedAt, &t.FinishedAt, &t.Paragraphs, &t.Pending)
	if errors.Is(err, sql.ErrNoRows) {
		return Transcript{}, ErrNotFound
	}
	return t, err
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

// AddTranscript keeps a transcript of the user's material. ErrNotFound when
// the material is not the user's, ErrLimit when it has
// MaxTranscriptsPerMaterial already. A transcript with nothing pending is
// finished at once.
func (u *UserStore) AddTranscript(ctx context.Context, materialID int64, t NewTranscript) (Transcript, error) {
	var out Transcript
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var count int
		err := tx.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM transcripts t WHERE t.user_id = m.user_id AND t.material_id = m.id)
			FROM materials m WHERE m.user_id = ?1 AND m.id = ?2`, materialID).Scan(&count)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if count >= MaxTranscriptsPerMaterial {
			return ErrLimit
		}
		finished := now()
		for _, p := range t.Paragraphs {
			if p.Decided == "pending" {
				finished = 0
				break
			}
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO transcripts (user_id, material_id, name, format, roll_calls, names, masked, created_at, finished_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9) RETURNING id`,
			materialID, t.Name, t.Format, t.RollCalls, t.Names, t.Masked, now(), finished).Scan(&id); err != nil {
			return err
		}
		for i, p := range t.Paragraphs {
			if _, err := tx.Exec(ctx, `INSERT INTO transcript_paragraphs (user_id, transcript_id, seq, start_ms, end_ms, text, page, kind, decided, page_from, page_to)
				VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)`,
				id, i+1, p.Start, p.End, p.Text, p.Page, p.Kind, p.Decided, p.From, p.To); err != nil {
				return err
			}
		}
		out, err = scanTranscript(tx.QueryRow(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND t.id = ?2`, id))
		return err
	})
	return out, err
}

// Transcript returns one transcript of the user.
func (u *UserStore) Transcript(ctx context.Context, id int64) (Transcript, error) {
	return scanTranscript(u.db.QueryRow(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND t.id = ?2`, id))
}

// Transcripts lists the transcripts of the user's material, oldest first.
func (u *UserStore) Transcripts(ctx context.Context, materialID int64) ([]Transcript, error) {
	return u.transcripts(ctx, `t.material_id = ?2`, materialID)
}

// CourseTranscripts lists the transcripts of every material of the user's
// course, oldest first.
func (u *UserStore) CourseTranscripts(ctx context.Context, courseID int64) ([]Transcript, error) {
	return u.transcripts(ctx, `m.course_id = ?2`, courseID)
}

// TranscriptParagraphs returns the paragraphs of a transcript in order; only
// the pending ones when pending is set.
func (u *UserStore) TranscriptParagraphs(ctx context.Context, id int64, pending bool) ([]TranscriptParagraph, error) {
	query := `SELECT seq, start_ms, end_ms, text, page, kind, decided, page_from, page_to FROM transcript_paragraphs WHERE user_id = ?1 AND transcript_id = ?2`
	if pending {
		query += ` AND decided = 'pending'`
	}
	rows, err := u.db.Query(ctx, query+` ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TranscriptParagraph
	for rows.Next() {
		var p TranscriptParagraph
		if err := rows.Scan(&p.Seq, &p.Start, &p.End, &p.Text, &p.Page, &p.Kind, &p.Decided, &p.From, &p.To); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// StartTranscriptJob hands the pending paragraphs of a transcript to a new
// job. ErrConflict when nothing is pending or the current job still runs
// (running says which).
func (u *UserStore) StartTranscriptJob(ctx context.Context, id int64, provider string, running func(tx tenant.DB, jobID int64) (bool, error),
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
		if _, err := tx.Exec(ctx, `UPDATE transcripts SET job_id = ?3, provider = ?4 WHERE user_id = ?1 AND id = ?2`, id, jobID, provider); err != nil {
			return err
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

// Remark is a paragraph of a transcript of the course, with where it was said.
type Remark struct {
	TranscriptID   int64
	TranscriptName string
	MaterialID     int64
	MaterialName   string
	TranscriptParagraph
}

// MaxRemarks bounds the remarks one course lists.
const MaxRemarks = 2000

// Remarks lists the paragraphs of one kind (extra, exam) of every transcript
// of the user's course, by material, transcript and order. The planner reads
// the exam ones: material, page and what was said.
func (u *UserStore) Remarks(ctx context.Context, courseID int64, kind string) ([]Remark, error) {
	rows, err := u.db.Query(ctx, `SELECT t.id, t.name, m.id, m.name, p.seq, p.start_ms, p.end_ms, p.text, p.page, p.kind, p.decided, p.page_from, p.page_to
		FROM transcript_paragraphs p
		JOIN transcripts t ON t.user_id = p.user_id AND t.id = p.transcript_id
		JOIN materials m ON m.user_id = t.user_id AND m.id = t.material_id
		WHERE p.user_id = ?1 AND m.course_id = ?2 AND p.kind = ?3
		ORDER BY m.id, t.id, p.seq LIMIT ?4`, courseID, kind, MaxRemarks)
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
