package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"harness/internal/tenant"
)

// MaxInboxItems is how many uploads may wait to be sorted at once.
const MaxInboxItems = 100

// InboxItem is an upload waiting for the student to confirm where it goes.
// Its text is read separately (InboxText).
type InboxItem struct {
	ID     int64
	Name   string
	Format string // pdf, hwp, pptx, text, srt, vtt, image
	File   string
	// PDFFile is the PDF an HWP or PPTX upload was converted to, of PDFSize
	// bytes ("" when it was not; PDFReason says why).
	PDFFile, PDFReason string
	PDFSize            int64
	Size               int64 // of File
	SHA256             string
	Pages              int
	TextPages          int
	Chars              int
	Tokens             int
	Excerpt            string
	MediaType          string
	Modified           string
	CreatedAt          int64
	InboxChoice
	// A model's suggestion; 0 and "" when none was asked or it had none.
	ModelCourse     int64
	ModelWeek       int
	ModelReason     string
	ModelConfidence float64
}

// InboxChoice is what the student set by hand; nil or "" where they did not.
type InboxChoice struct {
	Kind   string
	Course *int64
	Week   *int // 0: no week
	// Materials are the PDFs a transcript goes with, in the order the class
	// went through them; nil when not chosen.
	Materials []int64
}

// NewInboxItem is an upload stored on disk and read, ready to wait.
type NewInboxItem struct {
	Name               string
	Format             string
	File               string
	PDFFile, PDFReason string
	PDFSize            int64
	Size               int64
	SHA256             string
	Pages              int
	TextPages          int
	Chars              int
	Tokens             int
	Text               string
	Excerpt            string
	MediaType          string
	Modified           string
	Choice             InboxChoice
}

const inboxColumns = `id, name, format, file, pdf_file, pdf_reason, pdf_size, size, sha256, pages, text_pages, chars, tokens, excerpt, media_type, modified, created_at,
	COALESCE(set_kind, ''), set_course_id, set_week, set_material_ids, model_course_id, model_week, model_reason, model_confidence`

func scanInbox(row interface{ Scan(...any) error }) (InboxItem, error) {
	var it InboxItem
	var course sql.NullInt64
	var week sql.NullInt32
	var materials sql.NullString
	err := row.Scan(&it.ID, &it.Name, &it.Format, &it.File, &it.PDFFile, &it.PDFReason, &it.PDFSize, &it.Size, &it.SHA256, &it.Pages, &it.TextPages, &it.Chars, &it.Tokens,
		&it.Excerpt, &it.MediaType, &it.Modified, &it.CreatedAt,
		&it.Kind, &course, &week, &materials, &it.ModelCourse, &it.ModelWeek, &it.ModelReason, &it.ModelConfidence)
	if errors.Is(err, sql.ErrNoRows) {
		return InboxItem{}, ErrNotFound
	}
	if err != nil {
		return InboxItem{}, err
	}
	if course.Valid {
		it.Course = &course.Int64
	}
	if week.Valid {
		w := int(week.Int32)
		it.Week = &w
	}
	if materials.Valid {
		it.Materials = jsonList[int64](materials.String)
	}
	return it, nil
}

// idList is a choice of materials as stored: NULL when not chosen.
func idList(ids []int64) any {
	if ids == nil {
		return nil
	}
	return jsonText(ids)
}

func nullable[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// AddInboxItem keeps an upload waiting to be sorted. ErrLimit when
// MaxInboxItems are waiting, ErrFull when the account's uploads would pass
// MaxAccountBytes.
func (u *UserStore) AddInboxItem(ctx context.Context, in NewInboxItem) (InboxItem, error) {
	var out InboxItem
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var count int
		var stored int64
		if err := tx.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM inbox_items WHERE user_id = ?1), `+storedBytes).Scan(&count, &stored); err != nil {
			return err
		}
		if count >= MaxInboxItems {
			return ErrLimit
		}
		if stored+in.Size+in.PDFSize > MaxAccountBytes {
			return ErrFull
		}
		var err error
		out, err = scanInbox(tx.QueryRow(ctx, `INSERT INTO inbox_items (user_id, name, format, file, size, sha256, pages, text_pages, chars, tokens, text, excerpt,
			media_type, modified, set_kind, set_course_id, set_week, set_material_ids, pdf_file, pdf_reason, pdf_size, created_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18, ?19, ?20, ?21, ?22) RETURNING `+inboxColumns,
			in.Name, in.Format, in.File, in.Size, in.SHA256, in.Pages, in.TextPages, in.Chars, in.Tokens, in.Text, in.Excerpt,
			in.MediaType, in.Modified, nullText(in.Choice.Kind), nullable(in.Choice.Course), nullable(in.Choice.Week), idList(in.Choice.Materials),
			in.PDFFile, in.PDFReason, in.PDFSize, now()))
		return err
	})
	return out, err
}

// InboxItems lists the uploads waiting to be sorted, oldest first.
func (u *UserStore) InboxItems(ctx context.Context) ([]InboxItem, error) {
	rows, err := u.db.Query(ctx, `SELECT `+inboxColumns+` FROM inbox_items WHERE user_id = ?1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InboxItem{}
	for rows.Next() {
		it, err := scanInbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// InboxItem returns one waiting upload of the user.
func (u *UserStore) InboxItem(ctx context.Context, id int64) (InboxItem, error) {
	return scanInbox(u.db.QueryRow(ctx, `SELECT `+inboxColumns+` FROM inbox_items WHERE user_id = ?1 AND id = ?2`, id))
}

// InboxText returns the extracted text of a waiting upload.
func (u *UserStore) InboxText(ctx context.Context, id int64) (string, error) {
	var text string
	err := u.db.QueryRow(ctx, `SELECT text FROM inbox_items WHERE user_id = ?1 AND id = ?2`, id).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return text, err
}

// SetInboxChoice records what the student chose for a waiting upload.
func (u *UserStore) SetInboxChoice(ctx context.Context, id int64, c InboxChoice) error {
	res, err := u.db.Exec(ctx, `UPDATE inbox_items SET set_kind = ?3, set_course_id = ?4, set_week = ?5, set_material_ids = ?6 WHERE user_id = ?1 AND id = ?2`,
		id, nullText(c.Kind), nullable(c.Course), nullable(c.Week), idList(c.Materials))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetInboxModel records a model's suggestion for a waiting upload. An upload
// deleted meanwhile is not an error.
func (u *UserStore) SetInboxModel(ctx context.Context, id, course int64, week int, reason string, confidence float64) error {
	_, err := u.db.Exec(ctx, `UPDATE inbox_items SET model_course_id = ?3, model_week = ?4, model_reason = ?5, model_confidence = ?6 WHERE user_id = ?1 AND id = ?2`,
		id, course, week, reason, confidence)
	return err
}

// DeleteInboxItem removes a waiting upload and returns its stored files,
// which the caller deletes from disk.
func (u *UserStore) DeleteInboxItem(ctx context.Context, id int64) ([]string, error) {
	var file, pdf string
	err := u.db.QueryRow(ctx, `DELETE FROM inbox_items WHERE user_id = ?1 AND id = ?2 RETURNING file, pdf_file`, id).Scan(&file, &pdf)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return materialFiles(file, pdf), nil
}

// DeleteInboxBefore removes uploads that have waited since before the time
// (Unix milliseconds) and returns their stored files.
func (u *UserStore) DeleteInboxBefore(ctx context.Context, before int64) ([]string, error) {
	rows, err := u.db.Query(ctx, `DELETE FROM inbox_items WHERE user_id = ?1 AND created_at < ?2 RETURNING file, pdf_file`, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []string
	for rows.Next() {
		var f, pdf string
		if err := rows.Scan(&f, &pdf); err != nil {
			return nil, err
		}
		files = append(files, materialFiles(f, pdf)...)
	}
	return files, rows.Err()
}

// Duplicate says where the user already has a file with this SHA-256: the
// name of a material's or transcript's course, or "" for a file waiting to
// be sorted. found is false when there is none.
func (u *UserStore) Duplicate(ctx context.Context, sha string) (where string, found bool, err error) {
	err = u.db.QueryRow(ctx, `SELECT c.name FROM materials m JOIN courses c ON c.user_id = m.user_id AND c.id = m.course_id
		WHERE m.user_id = ?1 AND m.sha256 = ?2
		UNION ALL SELECT c.name FROM transcripts t JOIN materials m ON m.user_id = t.user_id AND m.id = t.material_id
		JOIN courses c ON c.user_id = m.user_id AND c.id = m.course_id WHERE t.user_id = ?1 AND t.sha256 = ?2
		UNION ALL SELECT '' FROM inbox_items WHERE user_id = ?1 AND sha256 = ?2 LIMIT 1`, sha).Scan(&where)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return where, err == nil, err
}

// MaterialFromInbox makes a waiting upload the material m of the course, in
// the week given (0: none), in one transaction: the upload stops waiting and
// the material takes over its stored files (the PDF of a converted upload is
// what the material is read from, its original stays apart). ErrNotFound
// when the upload is no longer waiting.
func (u *UserStore) MaterialFromInbox(ctx context.Context, id, courseID int64, week int, m NewMaterial) (Material, error) {
	var out Material
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var file, pdf string
		var size, pdfSize int64
		err := tx.QueryRow(ctx, `DELETE FROM inbox_items WHERE user_id = ?1 AND id = ?2 RETURNING file, pdf_file, size, pdf_size`, id).Scan(&file, &pdf, &size, &pdfSize)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		m.File, m.Size = file, size
		if pdf != "" {
			m.File, m.Size, m.SourceFile, m.SourceSize = pdf, pdfSize, file, size
		}
		if out, err = insertMaterial(ctx, tx, courseID, m); err != nil {
			return err
		}
		if week > 0 {
			return addToWeek(ctx, tx, courseID, week, out.ID)
		}
		return nil
	})
	return out, err
}

// addToWeek links a material to a week of the course's table, adding the
// week when the table does not have it yet.
func addToWeek(ctx context.Context, tx tenant.DB, courseID int64, week int, materialID int64) error {
	all, err := weeks(ctx, tx, courseID)
	if err != nil {
		return err
	}
	w := Week{Week: week}
	for _, have := range all {
		if have.Week == week {
			w = have
		}
	}
	if !slices.Contains(w.MaterialIDs, materialID) {
		w.MaterialIDs = append(w.MaterialIDs, materialID)
	}
	return putWeek(ctx, tx, courseID, w)
}
