package store

import (
	"context"
	"database/sql"
	"errors"

	"harness/internal/tenant"
)

// ReadingPlace is where the student last read a material.
type ReadingPlace struct {
	MaterialID int64 `json:"material_id"`
	// Page of the PDF, from 1, and how far down it the top of the screen is (0 to 1).
	Page   int     `json:"page"`
	Within float64 `json:"within"`
	// Paragraph of the note: its block and the paragraph in it; Block -1 before the note was read.
	Block     int    `json:"block"`
	Paragraph int    `json:"paragraph"`
	View      string `json:"view"` // pdf, note or split
	UpdatedAt int64  `json:"updated_at"`
}

const placeColumns = `material_id, page, within, block, paragraph, view, updated_at`

func scanPlace(row interface{ Scan(...any) error }) (*ReadingPlace, error) {
	var p ReadingPlace
	err := row.Scan(&p.MaterialID, &p.Page, &p.Within, &p.Block, &p.Paragraph, &p.View, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// SetPlace keeps where the student is in the user's material. The caller
// checked the values; ErrNotFound when the material is not the user's.
func (u *UserStore) SetPlace(ctx context.Context, p ReadingPlace) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		var courseID int64
		err := tx.QueryRow(ctx, `SELECT course_id FROM materials WHERE user_id = ?1 AND id = ?2`, p.MaterialID).Scan(&courseID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// Later than any place of the course, so the newest is the last one kept even within one millisecond.
		var latest int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(updated_at), 0) FROM reading_places WHERE user_id = ?1 AND course_id = ?2`,
			courseID).Scan(&latest); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO reading_places (user_id, material_id, course_id, page, within, block, paragraph, view, updated_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)
			ON CONFLICT (user_id, material_id) DO UPDATE SET page = excluded.page, within = excluded.within, block = excluded.block,
				paragraph = excluded.paragraph, view = excluded.view, updated_at = excluded.updated_at`,
			p.MaterialID, courseID, p.Page, p.Within, p.Block, p.Paragraph, p.View, max(now(), latest+1))
		return err
	})
}

// Place returns where the student last read the material, or nil.
func (u *UserStore) Place(ctx context.Context, materialID int64) (*ReadingPlace, error) {
	return scanPlace(u.db.QueryRow(ctx, `SELECT `+placeColumns+` FROM reading_places WHERE user_id = ?1 AND material_id = ?2`, materialID))
}

// LastPlace returns the newest place of the course, or nil.
func (u *UserStore) LastPlace(ctx context.Context, courseID int64) (*ReadingPlace, error) {
	return scanPlace(u.db.QueryRow(ctx, `SELECT `+placeColumns+` FROM reading_places WHERE user_id = ?1 AND course_id = ?2
		ORDER BY updated_at DESC, material_id DESC LIMIT 1`, courseID))
}
