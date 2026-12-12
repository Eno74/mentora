package study

import (
	"context"
	"log"

	"harness/internal/study/store"
)

// lmsLog writes the steps of one run of the LMS's read to the log the
// settings screen shows (store.LMSRun). A line is a step's code, a count and
// a code of detail; the screen words them. Nothing of a page, an address or
// a secret goes in it. A failure to write a line is logged and ignored: the
// log must not stop a sync.
type lmsLog struct {
	us  *store.UserStore
	run int64
}

type lmsLogKey struct{}

// startLMSLog starts a run of the log and returns ctx carrying it.
func startLMSLog(ctx context.Context, us *store.UserStore, kind string) (context.Context, *lmsLog) {
	run, err := us.StartLMSRun(ctx, kind)
	if err != nil {
		log.Printf("study: lms: start the log: %s", LMSCode(err))
		return ctx, nil
	}
	l := &lmsLog{us: us, run: run}
	return context.WithValue(ctx, lmsLogKey{}, l), l
}

// lmsLogOf is the log of the run ctx is of; nil (which writes nothing)
// outside one.
func lmsLogOf(ctx context.Context) *lmsLog {
	l, _ := ctx.Value(lmsLogKey{}).(*lmsLog)
	return l
}

// line writes a step of the course ("" for one of the run).
func (l *lmsLog) line(ctx context.Context, course, step string, n int, detail string) {
	if l == nil {
		return
	}
	if err := l.us.AddLMSRunLine(context.WithoutCancel(ctx), l.run, store.LMSRunLine{Course: course, Step: step, N: n, Detail: detail}); err != nil {
		log.Printf("study: lms: write the log: %s", LMSCode(err))
	}
}

// end marks the run over with its outcome's code ("" when it went through).
func (l *lmsLog) end(ctx context.Context, problem string) {
	if l == nil {
		return
	}
	if err := l.us.EndLMSRun(context.WithoutCancel(ctx), l.run, problem); err != nil {
		log.Printf("study: lms: end the log: %s", LMSCode(err))
	}
}

// LMSRuns returns the log of the user's last runs, the newest first.
func (s *Service) LMSRuns(ctx context.Context, us *store.UserStore) ([]store.LMSRun, error) {
	return us.LMSRuns(ctx)
}
