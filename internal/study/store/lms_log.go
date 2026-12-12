package store

import (
	"context"

	"harness/internal/tenant"
)

// The log of the LMS's reads (migrations/014_lms_sync_log.sql).

// KeepLMSRuns is how many runs of a user the log keeps; starting one more
// drops the oldest.
const KeepLMSRuns = 5

// maxLMSRunLines bounds the lines of one run, so a run over many courses
// cannot fill the database.
const maxLMSRunLines = 2000

// LMSRun is a run of the LMS's read (a scan or a sync) with its lines.
type LMSRun struct {
	ID        int64        `json:"id"`
	Kind      string       `json:"kind"`
	StartedAt int64        `json:"started_at"`
	EndedAt   int64        `json:"ended_at"` // 0 while it runs
	Problem   string       `json:"problem,omitempty"`
	Lines     []LMSRunLine `json:"lines"`
}

// LMSRunLine is a step of a run: of a course (its LMS name) or of the run.
type LMSRunLine struct {
	At     int64  `json:"at"`
	Course string `json:"course,omitempty"`
	Step   string `json:"step"`
	N      int    `json:"n,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// StartLMSRun starts a run of the log and drops the runs past KeepLMSRuns.
func (u *UserStore) StartLMSRun(ctx context.Context, kind string) (int64, error) {
	var id int64
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := tx.QueryRow(ctx, `INSERT INTO lms_runs (user_id, kind, started_at) VALUES (?1, ?2, ?3) RETURNING id`, kind, now()).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM lms_runs WHERE user_id = ?1 AND id NOT IN
			(SELECT id FROM lms_runs WHERE user_id = ?1 ORDER BY id DESC LIMIT ?2)`, KeepLMSRuns)
		return err
	})
	return id, err
}

// AddLMSRunLine adds a line to a run of the user, while the run has room.
func (u *UserStore) AddLMSRunLine(ctx context.Context, run int64, l LMSRunLine) error {
	_, err := u.db.Exec(ctx, `INSERT INTO lms_run_lines (user_id, run_id, at, course, step, n, detail)
		SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7 WHERE EXISTS (SELECT 1 FROM lms_runs WHERE user_id = ?1 AND id = ?2)
		AND (SELECT COUNT(*) FROM lms_run_lines WHERE user_id = ?1 AND run_id = ?2) < ?8`,
		run, now(), l.Course, l.Step, l.N, l.Detail, maxLMSRunLines)
	return err
}

// EndLMSRun marks a run over, with its outcome ("" when it went through).
func (u *UserStore) EndLMSRun(ctx context.Context, run int64, problem string) error {
	_, err := u.db.Exec(ctx, `UPDATE lms_runs SET ended_at = ?3, problem = ?4 WHERE user_id = ?1 AND id = ?2`, run, now(), problem)
	return err
}

// LMSRuns returns the user's runs, the newest first, with their lines.
func (u *UserStore) LMSRuns(ctx context.Context) ([]LMSRun, error) {
	rows, err := u.db.Query(ctx, `SELECT id, kind, started_at, ended_at, problem FROM lms_runs WHERE user_id = ?1 ORDER BY id DESC LIMIT ?2`, KeepLMSRuns)
	if err != nil {
		return nil, err
	}
	out := []LMSRun{}
	byID := map[int64]int{}
	for rows.Next() {
		r := LMSRun{Lines: []LMSRunLine{}}
		if err := rows.Scan(&r.ID, &r.Kind, &r.StartedAt, &r.EndedAt, &r.Problem); err != nil {
			rows.Close()
			return nil, err
		}
		byID[r.ID] = len(out)
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	lines, err := u.db.Query(ctx, `SELECT run_id, at, course, step, n, detail FROM lms_run_lines WHERE user_id = ?1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer lines.Close()
	for lines.Next() {
		var run int64
		var l LMSRunLine
		if err := lines.Scan(&run, &l.At, &l.Course, &l.Step, &l.N, &l.Detail); err != nil {
			return nil, err
		}
		if i, ok := byID[run]; ok {
			out[i].Lines = append(out[i].Lines, l)
		}
	}
	return out, lines.Err()
}
