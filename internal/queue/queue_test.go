package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"harness/internal/sqlitedb"
)

func testOptions() Options {
	return Options{Global: 2, PerUser: 1, MaxPending: 10, MaxAttempts: 2, JobTimeout: time.Minute, Poll: 20 * time.Millisecond}
}

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sqlitedb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func newQueue(t *testing.T, db *sql.DB, opts Options) *Queue {
	t.Helper()
	q, err := New(db, opts)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

// start runs q in the background and returns a function that shuts it down the
// way a signal does and waits for Run to return.
func start(t *testing.T, q *Queue, handlers map[string]Handler) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := q.Run(ctx, handlers); err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("Run did not return after shutdown")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

// await polls until the job reaches a state for which ok is true.
func await(t *testing.T, u *UserQueue, id int64, what string, ok func(Job) bool) Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		job, err := u.Get(context.Background(), id)
		if err != nil {
			t.Fatalf("job %d: %v", id, err)
		}
		if ok(job) {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %d never became %s: %+v", id, what, job)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func finished(j Job) bool { return j.Status == Done || j.Status == Failed }

func enqueue(t *testing.T, u *UserQueue, kind string) Job {
	t.Helper()
	job, err := u.Enqueue(context.Background(), kind, "course-1", map[string]int{"n": 1})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestJobRunsAndItsResultIsStored(t *testing.T) {
	q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), testOptions())
	u := q.ForUser(1)
	start(t, q, map[string]Handler{"echo": func(_ context.Context, job Job) (json.RawMessage, error) {
		return json.RawMessage(`{"payload":` + string(job.Payload) + `}`), nil
	}})
	job := enqueue(t, u, "echo")
	if job.Status != Queued || job.UserID != 1 {
		t.Fatalf("enqueued: %+v", job)
	}
	got := await(t, u, job.ID, "finished", finished)
	if got.Status != Done || string(got.Result) != `{"payload":{"n":1}}` || got.Attempts != 1 || got.StartedAt == 0 || got.FinishedAt == 0 {
		t.Fatalf("finished job: %+v", got)
	}
}

func TestGlobalAndPerUserLimitsHold(t *testing.T) {
	q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), Options{Global: 2, PerUser: 1, MaxPending: 10, MaxAttempts: 2, JobTimeout: time.Minute, Poll: 20 * time.Millisecond})
	var mu sync.Mutex
	running := map[int64]int{}
	total, maxTotal, maxUser := 0, 0, 0
	release := make(chan struct{})
	start(t, q, map[string]Handler{"work": func(_ context.Context, job Job) (json.RawMessage, error) {
		mu.Lock()
		running[job.UserID]++
		total++
		maxTotal = max(maxTotal, total)
		maxUser = max(maxUser, running[job.UserID])
		mu.Unlock()
		<-release
		mu.Lock()
		running[job.UserID]--
		total--
		mu.Unlock()
		return json.RawMessage(`{}`), nil
	}})

	var jobs []Job
	users := map[int64]*UserQueue{1: q.ForUser(1), 2: q.ForUser(2), 3: q.ForUser(3)}
	for _, uid := range []int64{1, 1, 1, 2, 2, 3} {
		jobs = append(jobs, enqueue(t, users[uid], "work"))
	}
	// Let the queue fill every slot it is going to fill, then drain one by one.
	for range jobs {
		time.Sleep(60 * time.Millisecond)
		release <- struct{}{}
	}
	for _, job := range jobs {
		if got := await(t, users[job.UserID], job.ID, "finished", finished); got.Status != Done {
			t.Errorf("job %d: %+v", job.ID, got)
		}
	}
	if maxTotal != 2 || maxUser != 1 {
		t.Fatalf("peak concurrency: %d overall (limit 2, and the work allows 2), %d for one user (limit 1)", maxTotal, maxUser)
	}
}

// A second user is not stuck behind the first user's backlog.
func TestPerUserLimitDoesNotBlockOtherUsers(t *testing.T) {
	q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), testOptions())
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	start(t, q, map[string]Handler{
		"slow": func(ctx context.Context, _ Job) (json.RawMessage, error) {
			select {
			case <-hold:
			case <-ctx.Done():
			}
			return json.RawMessage(`{}`), ctx.Err()
		},
		"fast": func(context.Context, Job) (json.RawMessage, error) { return json.RawMessage(`{}`), nil },
	})
	alice, bob := q.ForUser(1), q.ForUser(2)
	first := enqueue(t, alice, "slow")
	second := enqueue(t, alice, "fast") // waits behind alice's own running job
	await(t, alice, first.ID, "running", func(j Job) bool { return j.Status == Running })
	bobs := enqueue(t, bob, "fast")
	await(t, bob, bobs.ID, "done", func(j Job) bool { return j.Status == Done })
	if got, _ := alice.Get(context.Background(), second.ID); got.Status != Queued {
		t.Fatalf("alice's second job ran beside her first: %+v", got)
	}
}

// The process dies while a job runs: the row says running and nothing runs it.
// The next process must pick it up, and give up once it has been tried enough.
func TestJobLeftRunningByADeadProcessIsRetriedThenFailed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.db")
	db := openDB(t, path)
	q1 := newQueue(t, db, testOptions())
	u := q1.ForUser(1)
	job := enqueue(t, u, "work")
	// What a killed process leaves behind: claimed, never finished.
	if claimed, ok, err := q1.claim(context.Background()); err != nil || !ok || claimed.ID != job.ID {
		t.Fatalf("claim: %+v ok=%v err=%v", claimed, ok, err)
	}

	// Second process: the job runs again and dies again.
	q2 := newQueue(t, db, testOptions())
	if err := q2.recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := u.Get(context.Background(), job.ID); got.Status != Queued || got.Attempts != 1 {
		t.Fatalf("after first restart: %+v", got)
	}
	if _, ok, err := q2.claim(context.Background()); err != nil || !ok {
		t.Fatalf("second claim: ok=%v err=%v", ok, err)
	}

	// Third process: MaxAttempts (2) starts are used up.
	q3 := newQueue(t, db, testOptions())
	ran := false
	start(t, q3, map[string]Handler{"work": func(context.Context, Job) (json.RawMessage, error) {
		ran = true
		return json.RawMessage(`{}`), nil
	}})
	got := await(t, q3.ForUser(1), job.ID, "finished", finished)
	if got.Status != Failed || got.ErrorCode != "interrupted" || got.ErrorMessage == "" || ran {
		t.Fatalf("after second restart: %+v ran=%v", got, ran)
	}
}

func TestRestartRunsAnInterruptedJobToCompletion(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "q.db"))
	q1 := newQueue(t, db, testOptions())
	job := enqueue(t, q1.ForUser(1), "work")
	if _, ok, err := q1.claim(context.Background()); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	q2 := newQueue(t, db, testOptions())
	start(t, q2, map[string]Handler{"work": func(context.Context, Job) (json.RawMessage, error) { return json.RawMessage(`{"ok":true}`), nil }})
	got := await(t, q2.ForUser(1), job.ID, "finished", finished)
	if got.Status != Done || got.Attempts != 2 || string(got.Result) != `{"ok":true}` {
		t.Fatalf("after restart: %+v", got)
	}
}

// A deploy restarts the service on purpose; that must not use up a job's attempts.
func TestShutdownPutsARunningJobBackWithoutCountingTheAttempt(t *testing.T) {
	q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), testOptions())
	u := q.ForUser(1)
	stop := start(t, q, map[string]Handler{"work": func(ctx context.Context, _ Job) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	job := enqueue(t, u, "work")
	await(t, u, job.ID, "running", func(j Job) bool { return j.Status == Running })
	stop()
	got, err := u.Get(context.Background(), job.ID)
	if err != nil || got.Status != Queued || got.Attempts != 0 || got.StartedAt != 0 {
		t.Fatalf("after shutdown: %+v err=%v", got, err)
	}
}

func TestCancel(t *testing.T) {
	q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), testOptions())
	u := q.ForUser(1)
	ctx := context.Background()
	started := make(chan struct{}, 1)
	start(t, q, map[string]Handler{"work": func(ctx context.Context, _ Job) (json.RawMessage, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	running := enqueue(t, u, "work")
	queued := enqueue(t, u, "work") // PerUser is 1, so this one waits
	<-started

	if err := u.Cancel(ctx, queued.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := u.Get(ctx, queued.ID); got.Status != Failed || got.ErrorCode != "canceled" || got.Attempts != 0 {
		t.Fatalf("cancelled queued job: %+v", got)
	}
	if err := u.Cancel(ctx, running.ID); err != nil {
		t.Fatal(err)
	}
	got := await(t, u, running.ID, "finished", finished)
	if got.Status != Failed || got.ErrorCode != "canceled" {
		t.Fatalf("cancelled running job: %+v", got)
	}
	// Cancelling a finished job changes nothing.
	if err := u.Cancel(ctx, running.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
		t.Fatal("the cancelled queued job was started")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestOneUserCannotSeeOrTouchAnothersJobs(t *testing.T) {
	q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), testOptions())
	ctx := context.Background()
	alice, bob := q.ForUser(1), q.ForUser(2)
	job, err := alice.Enqueue(ctx, "work", "course-1", map[string]string{"secret": "alice's"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.Get(ctx, job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob read alice's job: err=%v", err)
	}
	if err := bob.Cancel(ctx, job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob cancelled alice's job: err=%v", err)
	}
	if err := bob.DeleteSubject(ctx, "course-1"); err != nil {
		t.Fatal(err)
	}
	if jobs, err := bob.List(ctx, "", false, 50); err != nil || len(jobs) != 0 {
		t.Fatalf("bob lists %d jobs, err=%v", len(jobs), err)
	}
	if got, err := alice.Get(ctx, job.ID); err != nil || got.Status != Queued {
		t.Fatalf("alice's job after bob's attempts: %+v err=%v", got, err)
	}
}

func TestHandlerOutcomesBecomeReadableFailures(t *testing.T) {
	handlers := map[string]Handler{
		"declared": func(context.Context, Job) (json.RawMessage, error) {
			return nil, &Failure{Code: "provider_auth", Message: "The provider rejected the API key."}
		},
		"undeclared": func(context.Context, Job) (json.RawMessage, error) {
			return nil, errors.New("pq: password authentication failed for user admin")
		},
		"panics": func(context.Context, Job) (json.RawMessage, error) { panic("index out of range") },
		"hangs": func(ctx context.Context, _ Job) (json.RawMessage, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	// Only the job that hangs gets a short time limit. A job still within its
	// limit when it returns is judged by what it returned; with the short limit
	// for every job, a slow machine would turn their outcomes into timeouts.
	short := testOptions()
	short.JobTimeout = 50 * time.Millisecond
	for kind, c := range map[string]struct {
		opts Options
		want [2]string
	}{
		"declared":   {testOptions(), [2]string{"provider_auth", "The provider rejected the API key."}},
		"undeclared": {testOptions(), [2]string{"internal", "Internal error."}}, // the raw error is logged, never stored for the user
		"panics":     {testOptions(), [2]string{"internal", "Internal error."}},
		"hangs":      {short, [2]string{"timeout", "The job took too long and was stopped."}},
		"no-handler": {testOptions(), [2]string{"unknown_kind", "This kind of job is not available."}},
	} {
		q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), c.opts)
		u := q.ForUser(1)
		start(t, q, handlers)
		job := enqueue(t, u, kind)
		got := await(t, u, job.ID, "finished", finished)
		if got.Status != Failed || got.ErrorCode != c.want[0] || got.ErrorMessage != c.want[1] || got.Result != nil {
			t.Errorf("%s: %+v", kind, got)
		}
	}
}

func TestPendingJobsPerUserAreCapped(t *testing.T) {
	opts := testOptions()
	opts.MaxPending = 2
	q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), opts)
	alice := q.ForUser(1)
	enqueue(t, alice, "work")
	enqueue(t, alice, "work")
	if _, err := alice.Enqueue(context.Background(), "work", "", nil); !errors.Is(err, ErrTooMany) {
		t.Fatalf("third pending job: err=%v", err)
	}
	// Another user has a quota of their own.
	enqueue(t, q.ForUser(2), "work")
}

func TestListFiltersBySubjectAndResult(t *testing.T) {
	q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), testOptions())
	u := q.ForUser(1)
	ctx := context.Background()
	start(t, q, map[string]Handler{"ok": func(context.Context, Job) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }})
	a, _ := u.Enqueue(ctx, "ok", "course-1", nil)
	b, _ := u.Enqueue(ctx, "missing", "course-1", nil)
	c, _ := u.Enqueue(ctx, "ok", "course-2", nil)
	for _, id := range []int64{a.ID, b.ID, c.ID} {
		await(t, u, id, "finished", finished)
	}
	ids := func(jobs []Job, err error) []int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, j := range jobs {
			out = append(out, j.ID)
		}
		return out
	}
	if got := ids(u.List(ctx, "course-1", false, 50)); len(got) != 2 || got[0] != b.ID || got[1] != a.ID {
		t.Errorf("course-1, newest first: %v", got)
	}
	if got := ids(u.List(ctx, "", true, 50)); len(got) != 2 || got[0] != c.ID || got[1] != a.ID {
		t.Errorf("done jobs: %v", got)
	}
	if got := ids(u.List(ctx, "", false, 1)); len(got) != 1 || got[0] != c.ID {
		t.Errorf("limit 1: %v", got)
	}
}

func TestDeleteSubjectRemovesItsJobsAndStopsTheRunningOne(t *testing.T) {
	q := newQueue(t, openDB(t, filepath.Join(t.TempDir(), "q.db")), testOptions())
	u := q.ForUser(1)
	ctx := context.Background()
	started, stopped := make(chan struct{}), make(chan struct{})
	start(t, q, map[string]Handler{"work": func(ctx context.Context, _ Job) (json.RawMessage, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	}})
	running, _ := u.Enqueue(ctx, "work", "course-1", nil)
	queued, _ := u.Enqueue(ctx, "work", "course-1", nil)
	other, _ := u.Enqueue(ctx, "none", "course-2", nil)
	// Wait for the handler itself, not for the row: a job is marked running
	// when it is claimed, a moment before its handler starts. Deleted in that
	// moment, its handler is never started at all (see execute).
	<-started
	if err := u.DeleteSubject(ctx, "course-1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the running job of a deleted subject kept running")
	}
	for _, id := range []int64{running.ID, queued.ID} {
		if _, err := u.Get(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("job %d still exists: %v", id, err)
		}
	}
	if _, err := u.Get(ctx, other.ID); err != nil {
		t.Errorf("job of another subject was removed: %v", err)
	}
}
