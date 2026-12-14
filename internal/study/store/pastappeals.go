package store

import (
	"context"
	"database/sql"
	"errors"

	"harness/internal/tenant"
)

// PastAppeal is the student's appeal of how one of their answers was marked,
// with what a model made of it.
type PastAppeal struct {
	ID        int64
	AttemptID int64
	// Reason is what the student wrote; "" when they wrote nothing.
	Reason string
	// Outcome is accepted (the marking was changed) or upheld (it holds).
	Outcome string
	// The marking before the appeal and after it.
	BeforeResult string
	BeforeScore  int
	AfterResult  string
	AfterScore   int
	// Reply is what the model said of the appeal, to the student.
	Reply string
	// AnswerBefore and AnswerAfter are the model answer the appeal
	// corrected, before and after; both "" when it stood.
	AnswerBefore, AnswerAfter string
	// Refs are the pages of the course's materials the reply cites.
	Refs            []ChatRef
	Provider, Model string
	InputTokens     int
	OutputTokens    int
	CreatedAt       int64
}

const pastAppealColumns = `id, attempt_id, reason, outcome, before_result, before_score, after_result, after_score, reply, answer_before, answer_after,
	refs, provider, model, input_tokens, output_tokens, created_at`

func scanPastAppeal(row interface{ Scan(...any) error }) (PastAppeal, error) {
	var p PastAppeal
	var refs string
	if err := row.Scan(&p.ID, &p.AttemptID, &p.Reason, &p.Outcome, &p.BeforeResult, &p.BeforeScore, &p.AfterResult, &p.AfterScore, &p.Reply,
		&p.AnswerBefore, &p.AnswerAfter, &refs, &p.Provider, &p.Model, &p.InputTokens, &p.OutputTokens, &p.CreatedAt); err != nil {
		return PastAppeal{}, err
	}
	p.Refs = jsonList[ChatRef](refs)
	return p, nil
}

// PastAttempt reads one of the user's answers.
func (u *UserStore) PastAttempt(ctx context.Context, id int64) (PastAttempt, error) {
	a, err := scanPastAttempt(u.db.QueryRow(ctx, `SELECT `+pastAttemptColumns+` FROM past_attempts WHERE user_id = ?1 AND id = ?2`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return PastAttempt{}, ErrNotFound
	}
	return a, err
}

// AppealPastAttempt keeps an appeal of one of the user's answers, as one
// step with what it changed: when accepted, the answer as marked again
// (marked's result, score and feedback, by a model, its provider and model);
// when it corrected the model answer (AnswerAfter), the question's: the
// estimate of a question without an answer of its own, else its answer. It
// returns the answer and the appeal as kept.
func (u *UserStore) AppealPastAttempt(ctx context.Context, p PastAppeal, marked PastAttempt) (PastAttempt, PastAppeal, error) {
	var a PastAttempt
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var err error
		if a, err = scanPastAttempt(tx.QueryRow(ctx, `SELECT `+pastAttemptColumns+` FROM past_attempts WHERE user_id = ?1 AND id = ?2`, p.AttemptID)); err != nil {
			return err
		}
		if p.Outcome == "accepted" {
			if a, err = scanPastAttempt(tx.QueryRow(ctx, `UPDATE past_attempts SET result = ?3, score = ?4, feedback = ?5, graded_by = 'model', provider = ?6, model = ?7,
					model_answer = CASE WHEN estimated AND ?8 <> '' THEN ?8 ELSE model_answer END
				WHERE user_id = ?1 AND id = ?2 RETURNING `+pastAttemptColumns,
				a.ID, marked.Result, marked.Score, marked.Feedback, marked.Provider, marked.Model, p.AnswerAfter)); err != nil {
				return err
			}
			if p.AnswerAfter != "" {
				if _, err := tx.Exec(ctx, `UPDATE past_questions SET est_answer = CASE WHEN answer = '' THEN ?3 ELSE est_answer END,
						answer = CASE WHEN answer = '' THEN answer ELSE ?3 END, updated_at = ?4
					WHERE user_id = ?1 AND id = ?2`, a.QuestionID, p.AnswerAfter, now()); err != nil {
					return err
				}
			}
		}
		p, err = scanPastAppeal(tx.QueryRow(ctx, `INSERT INTO past_appeals (user_id, attempt_id, reason, outcome, before_result, before_score, after_result, after_score,
				reply, answer_before, answer_after, refs, provider, model, input_tokens, output_tokens, created_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17) RETURNING `+pastAppealColumns,
			a.ID, p.Reason, p.Outcome, p.BeforeResult, p.BeforeScore, a.Result, a.Score, p.Reply, p.AnswerBefore, p.AnswerAfter, toJSON(p.Refs),
			p.Provider, p.Model, p.InputTokens, p.OutputTokens, now()))
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return PastAttempt{}, PastAppeal{}, ErrNotFound
	}
	if err != nil {
		return PastAttempt{}, PastAppeal{}, err
	}
	return a, p, nil
}

// PastAppeals lists the appeals of the user's answers named, by answer, the
// oldest first.
func (u *UserStore) PastAppeals(ctx context.Context, attemptIDs []int64) (map[int64][]PastAppeal, error) {
	out := map[int64][]PastAppeal{}
	if len(attemptIDs) == 0 {
		return out, nil
	}
	list, err := u.pastAppeals(ctx, `SELECT `+pastAppealColumns+` FROM past_appeals
		WHERE user_id = ?1 AND attempt_id IN (SELECT value FROM json_each(?2)) ORDER BY id`, toJSON(attemptIDs))
	for _, p := range list {
		out[p.AttemptID] = append(out[p.AttemptID], p)
	}
	return out, err
}

// MemoryAppeals lists up to limit of the user's appeals after the appeal
// after, oldest first.
func (u *UserStore) MemoryAppeals(ctx context.Context, after int64, limit int) ([]PastAppeal, error) {
	return u.pastAppeals(ctx, `SELECT `+pastAppealColumns+` FROM past_appeals WHERE user_id = ?1 AND id > ?2 ORDER BY id LIMIT ?3`, after, limit)
}

func (u *UserStore) pastAppeals(ctx context.Context, query string, args ...any) ([]PastAppeal, error) {
	rows, err := u.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PastAppeal
	for rows.Next() {
		p, err := scanPastAppeal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
