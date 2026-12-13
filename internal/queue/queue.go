// Package queue is a persistent job queue in SQLite with a global and a
// per-user concurrency limit.
//
// One process runs the queue. A job is a row; its state survives a restart, and
// a job that was running when the process died is started again or, once it has
// been started MaxAttempts times, marked failed. It is never left running.
package queue

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"harness/internal/tenant"
)

//go:embed schema.sql
var schema string

type Status string

const (
	Queued  Status = "queued"
	Running Status = "running"
	Done    Status = "done"
	Failed  Status = "failed"
)

// Job is one row. Times are Unix milliseconds, 0 when not set.
type Job struct {
	ID           int64
	UserID       int64
	Kind         string
	Subject      string
	Payload      json.RawMessage
	Status       Status
	Attempts     int
	ErrorCode    string
	ErrorMessage string
	Result       json.RawMessage
	CreatedAt    int64
	StartedAt    int64
	FinishedAt   int64
}

var (
	ErrNotFound = errors.New("queue: no such job")
	// ErrTooMany means the user already has MaxPending unfinished jobs.
	ErrTooMany = errors.New("queue: too many unfinished jobs")
)

// Failure is a handler error whose code and message are stored on the job and
// shown to its owner. Any other handler error is logged and stored as an
// internal error, so handlers decide what an owner may read.
type Failure struct {
	Code    string
	Message string
}

func (f *Failure) Error() string { return f.Code + ": " + f.Message }

// Handler runs one job. ctx ends when the job is cancelled, times out or the
// process shuts down; a handler must return promptly then.
type Handler func(ctx context.Context, job Job) (json.RawMessage, error)

// Options configure a queue. Every field must be positive.
type Options struct {
	Global      int           // jobs running at once, over all users
	PerUser     int           // jobs running at once for one user
	MaxPending  int           // queued plus running jobs one user may have
	MaxAttempts int           // starts of one job before an interruption fails it
	JobTimeout  time.Duration // wall time of one attempt
	Poll        time.Duration // how often an idle queue looks for work it was not told about
}

type Queue struct {
	db   *sql.DB
	opts Options
	wake chan struct{}

	mu      sync.Mutex
	running map[int64]*attempt
}

// attempt is a job being run by this process.
type attempt struct {
	cancel   context.CancelFunc
	canceled bool // its owner asked for the cancellation
}

// New prepares the jobs table in db and returns the queue. Nothing runs until Run.
func New(db *sql.DB, opts Options) (*Queue, error) {
	if opts.Global <= 0 || opts.PerUser <= 0 || opts.MaxPending <= 0 || opts.MaxAttempts <= 0 || opts.JobTimeout <= 0 || opts.Poll <= 0 {
		return nil, errors.New("queue: every option must be positive")
	}
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("queue: schema: %w", err)
	}
	return &Queue{db: db, opts: opts, wake: make(chan struct{}, 1), running: map[int64]*attempt{}}, nil
}

func now() int64 { return time.Now().UnixMilli() }

// signal wakes Run without blocking; one pending wake-up is enough.
func (q *Queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

const columns = `id, user_id, kind, subject, payload, status, attempts, error_code, error_message, result, created_at, started_at, finished_at`

func scan(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var payload string
	var result sql.NullString
	var started, finished sql.NullInt64
	err := row.Scan(&j.ID, &j.UserID, &j.Kind, &j.Subject, &payload, &j.Status, &j.Attempts, &j.ErrorCode, &j.ErrorMessage, &result, &j.CreatedAt, &started, &finished)
	if err != nil {
		return Job{}, err
	}
	j.Payload = json.RawMessage(payload)
	if result.Valid {
		j.Result = json.RawMessage(result.String)
	}
	j.StartedAt, j.FinishedAt = started.Int64, finished.Int64
	return j, nil
}

// UserQueue is the queue as one user sees it: every method reads and changes
// only that user's jobs.
type UserQueue struct {
	q  *Queue
	db tenant.DB
}

// ForUser returns the queue scoped to userID.
func (q *Queue) ForUser(userID int64) *UserQueue {
	return &UserQueue{q: q, db: tenant.Scope(q.db, userID)}
}

// In returns the same view inside a transaction of its user, for a caller that
// must change its own tables and the queue together.
func (u *UserQueue) In(tx tenant.DB) *UserQueue {
	return &UserQueue{q: u.q, db: tx}
}

// Enqueue adds a job. payload is stored as JSON and handed to the handler.
func (u *UserQueue) Enqueue(ctx context.Context, kind, subject string, payload any) (Job, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return Job{}, fmt.Errorf("queue: payload: %w", err)
	}
	// One statement, so two requests at once cannot both slip under the limit.
	job, err := scan(u.db.QueryRow(ctx, `INSERT INTO jobs (user_id, kind, subject, payload, status, created_at)
		SELECT ?1, ?2, ?3, ?4, 'queued', ?5
		WHERE (SELECT COUNT(*) FROM jobs WHERE user_id = ?1 AND status IN ('queued', 'running')) < ?6
		RETURNING `+columns, kind, subject, string(raw), now(), u.q.opts.MaxPending))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrTooMany
	}
	if err != nil {
		return Job{}, err
	}
	u.q.signal()
	return job, nil
}

// Get returns the user's job id, or ErrNotFound: another user's job does not
// exist as far as this user can tell.
func (u *UserQueue) Get(ctx context.Context, id int64) (Job, error) {
	job, err := scan(u.db.QueryRow(ctx, `SELECT `+columns+` FROM jobs WHERE user_id = ?1 AND id = ?2`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return job, err
}

// Active counts the user's jobs of the kinds that are queued or running,
// leaving out the job except (0: none), which its handler is about to end.
func (u *UserQueue) Active(ctx context.Context, except int64, kinds ...string) (int, error) {
	list, err := json.Marshal(kinds)
	if err != nil {
		return 0, err
	}
	var n int
	err = u.db.QueryRow(ctx, `SELECT COUNT(*) FROM jobs WHERE user_id = ?1 AND kind IN (SELECT value FROM json_each(?2)) AND status IN ('queued', 'running') AND id != ?3`,
		string(list), except).Scan(&n)
	return n, err
}

// List returns the user's jobs, newest first, at most limit. subject "" means
// every subject; onlyDone keeps finished jobs that have a result.
func (u *UserQueue) List(ctx context.Context, subject string, onlyDone bool, limit int) ([]Job, error) {
	rows, err := u.db.Query(ctx, `SELECT `+columns+` FROM jobs
		WHERE user_id = ?1 AND (?2 = '' OR subject = ?2) AND (?3 = 0 OR status = 'done')
		ORDER BY id DESC LIMIT ?4`, subject, onlyDone, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		job, err := scan(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

const canceledMessage = "The job was canceled."

// Cancel stops the user's job id: a queued job fails at once, a running one is
// interrupted and fails when its handler returns. A finished job is left as it
// is. ErrNotFound when the user has no such job.
func (u *UserQueue) Cancel(ctx context.Context, id int64) error {
	job, err := u.Get(ctx, id)
	if err != nil {
		return err
	}
	if job.Status != Queued && job.Status != Running {
		return nil
	}
	if u.q.interrupt(id) {
		return nil
	}
	// No handler of this process holds the job: it is queued, or it was claimed
	// a moment ago and its handler has not registered yet. Settle the row; the
	// handler checks the row once it has registered, and the second interrupt
	// reaches one that registered in between.
	if _, err := u.db.Exec(ctx, `UPDATE jobs SET status = 'failed', error_code = 'canceled', error_message = ?3, finished_at = ?4
		WHERE user_id = ?1 AND id = ?2 AND status IN ('queued', 'running')`, id, canceledMessage, now()); err != nil {
		return err
	}
	u.q.interrupt(id)
	return nil
}

// DeleteSubject removes every job of the user about subject, interrupting those
// that run. The owning service calls it when the subject itself is deleted.
func (u *UserQueue) DeleteSubject(ctx context.Context, subject string) error {
	// One statement returns exactly the rows it removed, so no job can start
	// between "which ones run" and "delete".
	rows, err := u.db.Query(ctx, `DELETE FROM jobs WHERE user_id = ?1 AND subject = ?2 RETURNING id`, subject)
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
		u.q.interrupt(id)
	}
	return nil
}

// interrupt cancels job id if this process is running it.
func (q *Queue) interrupt(id int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	a, ok := q.running[id]
	if ok {
		a.canceled = true
		a.cancel()
	}
	return ok
}

// Run executes jobs until ctx ends, then waits for the running handlers to
// return. It first recovers jobs a previous process left running.
func (q *Queue) Run(ctx context.Context, handlers map[string]Handler) error {
	if err := q.recover(ctx); err != nil {
		return fmt.Errorf("queue: recover: %w", err)
	}
	slots := make(chan struct{}, q.opts.Global)
	var handlersDone sync.WaitGroup
	defer handlersDone.Wait()
	for {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		job, ok, err := q.claim(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("queue: claim: %v", err)
		}
		if !ok {
			<-slots
			select {
			case <-ctx.Done():
				return nil
			case <-q.wake:
			case <-time.After(q.opts.Poll):
			}
			continue
		}
		handlersDone.Add(1)
		go func() {
			defer handlersDone.Done()
			q.execute(ctx, job, handlers[job.Kind])
			<-slots
			// A finished job may unblock a queued one of the same user.
			q.signal()
		}()
	}
}

// recover settles the jobs that are marked running although no handler of this
// process runs them: the previous process died with them.
func (q *Queue) recover(ctx context.Context) error {
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'failed', error_code = 'interrupted',
		error_message = 'The server stopped while this job was running, more than once. Run it again.', finished_at = ?
		WHERE status = 'running' AND attempts >= ?`, now(), q.opts.MaxAttempts); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'queued', started_at = NULL WHERE status = 'running'`); err != nil {
		return err
	}
	return tx.Commit()
}

// claim marks the oldest queued job whose user is below PerUser as running and
// returns it. The single connection makes the read and the update one step.
func (q *Queue) claim(ctx context.Context) (Job, bool, error) {
	job, err := scan(q.db.QueryRowContext(ctx, `UPDATE jobs SET status = 'running', attempts = attempts + 1, started_at = ?
		WHERE id = (
			SELECT j.id FROM jobs j
			WHERE j.status = 'queued'
			AND (SELECT COUNT(*) FROM jobs r WHERE r.status = 'running' AND r.user_id = j.user_id) < ?
			ORDER BY j.id LIMIT 1
		) RETURNING `+columns, now(), q.opts.PerUser))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, err
	}
	return job, true, nil
}

func (q *Queue) execute(ctx context.Context, job Job, handler Handler) {
	jobCtx, cancel := context.WithTimeout(ctx, q.opts.JobTimeout)
	defer cancel()
	a := &attempt{cancel: cancel}
	q.mu.Lock()
	q.running[job.ID] = a
	q.mu.Unlock()

	// A cancel or delete that came after the claim but before the registration
	// above could not interrupt this attempt; it changed the row instead.
	var status Status
	err := q.db.QueryRowContext(ctx, `SELECT status FROM jobs WHERE id = ?`, job.ID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && status != Running) {
		q.mu.Lock()
		delete(q.running, job.ID)
		q.mu.Unlock()
		return
	}

	result, err := call(jobCtx, handler, job)

	q.mu.Lock()
	delete(q.running, job.ID)
	canceled := a.canceled
	q.mu.Unlock()

	// The outcome is written even when ctx has ended, or the job would stay running.
	writeCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	var failure *Failure
	switch {
	case err == nil:
		err = q.finish(writeCtx, job.ID, Done, result, "", "")
	case canceled:
		err = q.finish(writeCtx, job.ID, Failed, nil, "canceled", canceledMessage)
	case ctx.Err() != nil:
		// Shutdown is not the job's fault: back in line, attempt not counted.
		_, err = q.db.ExecContext(writeCtx, `UPDATE jobs SET status = 'queued', attempts = attempts - 1, started_at = NULL WHERE id = ? AND status = 'running'`, job.ID)
	case errors.Is(jobCtx.Err(), context.DeadlineExceeded):
		err = q.finish(writeCtx, job.ID, Failed, nil, "timeout", "The job took too long and was stopped.")
	case errors.As(err, &failure):
		err = q.finish(writeCtx, job.ID, Failed, nil, failure.Code, failure.Message)
	default:
		log.Printf("queue: job %d (%s) failed: %v", job.ID, job.Kind, err)
		err = q.finish(writeCtx, job.ID, Failed, nil, "internal", "Internal error.")
	}
	if err != nil {
		log.Printf("queue: job %d: record outcome: %v", job.ID, err)
	}
}

// call runs the handler and turns a missing handler or a panic into an error,
// so one bad job cannot take the queue down.
func call(ctx context.Context, handler Handler, job Job) (result json.RawMessage, err error) {
	if handler == nil {
		return nil, &Failure{Code: "unknown_kind", Message: "This kind of job is not available."}
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("handler panic: %v", r)
		}
	}()
	return handler(ctx, job)
}

// finish records the outcome of a running job. A job that is no longer running
// (deleted, or settled by a cancel) is left alone.
func (q *Queue) finish(ctx context.Context, id int64, status Status, result json.RawMessage, code, message string) error {
	var stored any
	if result != nil {
		stored = string(result)
	}
	_, err := q.db.ExecContext(ctx, `UPDATE jobs SET status = ?, result = ?, error_code = ?, error_message = ?, finished_at = ? WHERE id = ? AND status = 'running'`,
		status, stored, code, message, now(), id)
	return err
}
