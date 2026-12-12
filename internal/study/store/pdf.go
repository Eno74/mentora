package store

import (
	"context"
	"database/sql"
	"errors"

	"harness/internal/tenant"
)

// PendingPDF is a material waiting to be converted to PDF.
type PendingPDF struct {
	UserID, MaterialID int64
}

// PendingPDFs lists the materials of every user that wait to be converted
// to PDF, oldest first.
func (s *Store) PendingPDFs(ctx context.Context) ([]PendingPDF, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, id FROM materials WHERE pdf_state = 'pending' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingPDF
	for rows.Next() {
		var p PendingPDF
		if err := rows.Scan(&p.UserID, &p.MaterialID); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// MaterialPDF is a material's document converted to PDF: the stored PDF and
// the document's text in the PDF's pages.
type MaterialPDF struct {
	File      string
	Size      int64 // of the PDF
	Pages     int
	TextPages int
	Chars     int
	Tokens    int
	Text      string
}

// SetMaterialPDF makes the material, kept as text with pages read from the
// stored file from, the PDF p: the material is read from the PDF from now
// on, and from stays as its original. ErrNotFound when the material is gone
// or is not that text any more, ErrFull when the PDF does not fit the
// account.
func (u *UserStore) SetMaterialPDF(ctx context.Context, id int64, from string, p MaterialPDF) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		var stored int64
		if err := tx.QueryRow(ctx, `SELECT `+storedBytes).Scan(&stored); err != nil {
			return err
		}
		if stored+p.Size > MaxAccountBytes {
			return ErrFull
		}
		// On the right of SET, file and size are the values before the update.
		res, err := tx.Exec(ctx, `UPDATE materials SET kind = 'pdf', source_file = file, source_size = size, file = ?3, size = ?4, pages = ?5, text_pages = ?6,
			chars = ?7, tokens = ?8, text = ?9, pdf_state = 'done', pdf_reason = ''
			WHERE user_id = ?1 AND id = ?2 AND file = ?10 AND kind = 'text' AND source_file = ''`,
			id, p.File, p.Size, p.Pages, p.TextPages, p.Chars, p.Tokens, p.Text, from)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		// A page the student was reading may not be there any more.
		_, err = tx.Exec(ctx, `UPDATE reading_places SET page = ?3 WHERE user_id = ?1 AND material_id = ?2 AND page > ?3`, id, p.Pages)
		return err
	})
}

// SetMaterialPDFState records where the conversion of the material to PDF
// stands: PDFPending, or PDFFailed with the code of why.
func (u *UserStore) SetMaterialPDFState(ctx context.Context, id int64, state, reason string) error {
	res, err := u.db.Exec(ctx, `UPDATE materials SET pdf_state = ?3, pdf_reason = ?4 WHERE user_id = ?1 AND id = ?2 AND kind = 'text'`, id, state, reason)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MaterialPagesUsed reports whether anything goes by the material's pages:
// a lecture note, or a transcript placed on them.
func (u *UserStore) MaterialPagesUsed(ctx context.Context, id int64) (bool, error) {
	var used bool
	err := u.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM lecture_notes WHERE user_id = ?1 AND material_id = ?2)
		OR EXISTS (SELECT 1 FROM transcript_materials WHERE user_id = ?1 AND material_id = ?2)`, id).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return used, err
}
