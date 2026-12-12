package store

import (
	"context"

	"harness/internal/tenant"
)

// Transcripts uploaded together are placed by a model one after another
// (migrations/018_week_pages.sql: transcripts.place_wait).

// WaitToPlace has the user's transcripts wait for their turn to be placed by
// the provider's model. It returns how many now wait.
func (u *UserStore) WaitToPlace(ctx context.Context, ids []int64, provider string) (int, error) {
	n := 0
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		for _, id := range ids {
			res, err := tx.Exec(ctx, `UPDATE transcripts SET place_wait = ?3 WHERE user_id = ?1 AND id = ?2 AND finished_at = 0`, id, provider)
			if err != nil {
				return err
			}
			c, _ := res.RowsAffected()
			n += int(c)
		}
		return nil
	})
	return n, err
}

// StopWaiting takes the course's transcripts out of the wait to be placed.
func (u *UserStore) StopWaiting(ctx context.Context, courseID int64) error {
	_, err := u.db.Exec(ctx, `UPDATE transcripts SET place_wait = '' WHERE user_id = ?1 AND place_wait != ''
		AND material_id IN (SELECT id FROM materials WHERE user_id = ?1 AND course_id = ?2)`, courseID)
	return err
}

// NextWaiting returns the user's transcript that has waited longest to be
// placed, with its provider; it waits until StartTranscriptJob gives it a
// job or ClearWaiting takes it out. ErrNotFound when none waits.
func (u *UserStore) NextWaiting(ctx context.Context) (Transcript, string, error) {
	t, err := scanTranscript(u.db.QueryRow(ctx, `SELECT `+transcriptColumns+transcriptFrom+` WHERE t.user_id = ?1 AND t.place_wait != '' ORDER BY t.id LIMIT 1`))
	return t, t.PlaceWait, err
}

// ClearWaiting takes the user's transcript out of the wait to be placed.
func (u *UserStore) ClearWaiting(ctx context.Context, id int64) error {
	_, err := u.db.Exec(ctx, `UPDATE transcripts SET place_wait = '' WHERE user_id = ?1 AND id = ?2`, id)
	return err
}

// PlacingJobs are the jobs the user's unfinished transcripts were last given.
func (u *UserStore) PlacingJobs(ctx context.Context) ([]int64, error) {
	return u.int64s(ctx, `SELECT job_id FROM transcripts WHERE user_id = ?1 AND job_id != 0 AND finished_at = 0`)
}

// SetTranscriptWeek records the week of the class of the user's transcript.
func (u *UserStore) SetTranscriptWeek(ctx context.Context, id int64, week int) error {
	res, err := u.db.Exec(ctx, `UPDATE transcripts SET week = ?3 WHERE user_id = ?1 AND id = ?2`, id, week)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
