package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"harness/internal/study/search"
	"harness/internal/tenant"
)

// The search over a course's texts (026_course_search.sql): its pages, kept
// up to date from the marks the database's triggers leave, and the search.

// Where a search page comes from.
const (
	SearchMaterial   = "material"   // the extracted text of the material
	SearchNote       = "note"       // a block of its lecture note
	SearchTranscript = "transcript" // what class transcripts say on the page
	// SearchExam is a question of the course's past exams. It is not in the
	// index: a course has few, and they are searched as they are
	// (study.examExcerpts).
	SearchExam = "exam"
)

// textChunk is how much of a text file, which has no pages, one search page
// holds, in characters.
const textChunk = 1_500

// SearchHit is a page of the user's texts that a search found.
type SearchHit struct {
	MaterialID int64
	Material   string // the material's name
	Source     string // SearchMaterial, SearchNote or SearchTranscript
	Page       int    // 0: a piece of a text file
	Text       string
	Score      float64 // bm25: the lower, the better it matches
}

// IndexCourse brings the search pages of the user's course up to date: it
// indexes again the materials of the course that changed since they were
// last indexed.
func (u *UserStore) IndexCourse(ctx context.Context, courseID int64) error {
	rows, err := u.db.Query(ctx, `SELECT s.material_id FROM search_stale s
		JOIN materials m ON m.user_id = s.user_id AND m.id = s.material_id
		WHERE s.user_id = ?1 AND m.course_id = ?2`, courseID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := u.IndexMaterial(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// IndexMaterial makes the search pages of one of the user's materials again
// from its text, its lecture note and the transcripts on it, and clears its
// mark. A material that is gone leaves only its mark to clear.
func (u *UserStore) IndexMaterial(ctx context.Context, materialID int64) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		if _, err := tx.Exec(ctx, `DELETE FROM search_stale WHERE user_id = ?1 AND material_id = ?2`, materialID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM search_pages WHERE user_id = ?1 AND material_id = ?2`, materialID); err != nil {
			return err
		}
		var text string
		err := tx.QueryRow(ctx, `SELECT text FROM materials WHERE user_id = ?1 AND id = ?2`, materialID).Scan(&text)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var pages []searchPage
		if paged := search.Pages(text); paged != nil {
			for _, p := range paged {
				pages = append(pages, searchPage{SearchMaterial, p.N, p.Text})
			}
		} else {
			for _, c := range search.Chunks(text, textChunk) {
				pages = append(pages, searchPage{SearchMaterial, 0, c})
			}
		}
		notes, err := notePages(ctx, tx, materialID)
		if err != nil {
			return err
		}
		said, err := transcriptPages(ctx, tx, materialID)
		if err != nil {
			return err
		}
		for _, p := range append(append(pages, notes...), said...) {
			if p.text == "" {
				continue
			}
			var id int64
			if err := tx.QueryRow(ctx, `INSERT INTO search_pages (user_id, material_id, source, page, text) VALUES (?1, ?2, ?3, ?4, ?5) RETURNING id`,
				materialID, p.source, p.page, p.text).Scan(&id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO search_index (user_id, rowid, terms) VALUES (?1, ?2, ?3)`, id, search.Tokens(p.text)); err != nil {
				return err
			}
		}
		return nil
	})
}

type searchPage struct {
	source string
	page   int
	text   string
}

// notePages are the blocks of a material's lecture note as the lecture
// screen opens it: the newest finished version, else the newest. A block is
// found at its first page, or by its page chips (notePieces); skipped and
// failed blocks have nothing to find.
func notePages(ctx context.Context, tx tenant.DB, materialID int64) ([]searchPage, error) {
	rows, err := tx.Query(ctx, `SELECT page_from, markdown FROM lecture_note_blocks
		WHERE user_id = ?1 AND note_id = (SELECT id FROM lecture_notes WHERE user_id = ?1 AND material_id = ?2 ORDER BY finished_at > 0 DESC, version DESC LIMIT 1)
		AND failed = 0 AND skipped = '' ORDER BY seq`, materialID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []searchPage
	for rows.Next() {
		var from int
		var markdown string
		if err := rows.Scan(&from, &markdown); err != nil {
			return nil, err
		}
		out = append(out, notePieces(from, markdown)...)
	}
	return out, rows.Err()
}

// notePageChip is a page chip of a lecture note written by sections: [p.N],
// [p.N–M], or several in one, [p.N, p.M–K].
var notePageChip = regexp.MustCompile(`\[p\.\s?(\d+)(?:\s?[–-]\s?\d+)?(?:\s?,\s?p\.\s?\d+(?:\s?[–-]\s?\d+)?)*\]`)

// notePieces are the search pages of a lecture note block whose first page
// is from. A line with a page chip is found at the page of its first chip, a
// line without one with the line before it (at from before any chip), so a
// hit in a section of several pages is found at the page that says it. The
// chips and the marks of folded answers (‖) are not searched. A block
// without chips is one page, at from.
func notePieces(from int, markdown string) []searchPage {
	if !strings.Contains(markdown, "[p.") {
		return []searchPage{{SearchNote, from, markdown}}
	}
	var out []searchPage
	page := from
	for _, line := range strings.Split(markdown, "\n") {
		if m := notePageChip.FindStringSubmatch(line); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				page = n
			}
			line = notePageChip.ReplaceAllString(line, "")
		}
		line = strings.ReplaceAll(line, "‖", " ")
		if n := len(out); n > 0 && out[n-1].page == page {
			out[n-1].text += "\n" + line
			continue
		}
		out = append(out, searchPage{SearchNote, page, line})
	}
	return slices.DeleteFunc(out, func(p searchPage) bool { return strings.TrimSpace(p.text) == "" })
}

// transcriptPages are what the class transcripts on a material say on each of
// its pages, the paragraphs of a page in the order they were said. A
// transcript that covers several materials counts its pages through them
// (012_transcript_materials.sql).
func transcriptPages(ctx context.Context, tx tenant.DB, materialID int64) ([]searchPage, error) {
	rows, err := tx.Query(ctx, `SELECT p.page - l.first_page, p.text FROM transcript_paragraphs p
		JOIN transcript_materials l ON l.user_id = p.user_id AND l.transcript_id = p.transcript_id
		WHERE p.user_id = ?1 AND l.material_id = ?2 AND p.page > l.first_page AND p.page <= l.first_page + l.pages
		ORDER BY p.page - l.first_page, p.transcript_id, p.seq`, materialID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []searchPage
	for rows.Next() {
		var page int
		var text string
		if err := rows.Scan(&page, &text); err != nil {
			return nil, err
		}
		if n := len(out); n > 0 && out[n-1].page == page {
			out[n-1].text += "\n" + text
			continue
		}
		out = append(out, searchPage{SearchTranscript, page, text})
	}
	return out, rows.Err()
}

// SearchCourse finds the pages of the user's course that match, an FTS5
// query (search.Match), best first, at most limit. The pages of the material
// exclude (the one on screen, which is given whole) are left out. Only the
// user's own materials of that course are searched: the index holds every
// user's pages, and each one found is joined to its material, of this user
// and this course.
func (u *UserStore) SearchCourse(ctx context.Context, courseID, exclude int64, match string, limit int) ([]SearchHit, error) {
	return u.searchHits(ctx, `SELECT p.material_id, m.name, p.source, p.page, p.text, bm25(search_index) AS score
		FROM search_index CROSS JOIN search_pages p ON p.id = search_index.rowid
		JOIN materials m ON m.user_id = p.user_id AND m.id = p.material_id
		WHERE search_index MATCH ?2 AND p.user_id = ?1 AND m.course_id = ?3 AND p.material_id != ?4
		ORDER BY score LIMIT ?5`, match, courseID, exclude, limit)
}

// SearchScope is SearchCourse over the pages of materials alone (the scope
// of an exam), of the user's course.
func (u *UserStore) SearchScope(ctx context.Context, courseID int64, materials []int64, match string, limit int) ([]SearchHit, error) {
	return u.searchHits(ctx, `SELECT p.material_id, m.name, p.source, p.page, p.text, bm25(search_index) AS score
		FROM search_index CROSS JOIN search_pages p ON p.id = search_index.rowid
		JOIN materials m ON m.user_id = p.user_id AND m.id = p.material_id
		WHERE search_index MATCH ?2 AND p.user_id = ?1 AND m.course_id = ?3 AND p.material_id IN (SELECT value FROM json_each(?4))
		ORDER BY score LIMIT ?5`, match, courseID, jsonText(materials), limit)
}

// ScopePages returns every search page of materials of the user's course:
// their text, lecture notes and what the class transcripts say on them, by
// material, source and page. Score is 0.
func (u *UserStore) ScopePages(ctx context.Context, courseID int64, materials []int64) ([]SearchHit, error) {
	return u.searchHits(ctx, `SELECT p.material_id, m.name, p.source, p.page, p.text, 0
		FROM search_pages p JOIN materials m ON m.user_id = p.user_id AND m.id = p.material_id
		WHERE p.user_id = ?1 AND m.course_id = ?2 AND p.material_id IN (SELECT value FROM json_each(?3))
		ORDER BY p.material_id, p.source, p.page, p.id`, courseID, jsonText(materials))
}

func (u *UserStore) searchHits(ctx context.Context, query string, args ...any) ([]SearchHit, error) {
	rows, err := u.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.MaterialID, &h.Material, &h.Source, &h.Page, &h.Text, &h.Score); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// StaleSearch is a material of some user whose search pages are out of date.
type StaleSearch struct {
	UserID     int64
	MaterialID int64
}

// StaleSearches lists the materials of every user whose search pages are
// out of date, at most limit.
func (s *Store) StaleSearches(ctx context.Context, limit int) ([]StaleSearch, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, material_id FROM search_stale ORDER BY user_id, material_id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StaleSearch
	for rows.Next() {
		var m StaleSearch
		if err := rows.Scan(&m.UserID, &m.MaterialID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
