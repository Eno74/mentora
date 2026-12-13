package study

import (
	"context"
	"errors"
	"log"
	"time"

	"harness/internal/queue"
	"harness/internal/study/store"
	"harness/internal/tenant"
)

// The line of past exams waiting for their questions to be read
// (migrations/029_past_extract_wait.sql). Asking for the questions of a set
// puts it at the end of its owner's line; the server starts the reading of
// the sets in the line in order, a few at a time, with the key each was
// asked with. A student who uploads a dozen exams at once has them read one
// after another without the page open, and the line never takes all of the
// queue's room for the student's jobs (queue.Options.MaxPending): their
// lecture notes and summaries still start. A set of expected questions
// (pastexam_predict.go) waits in the same line to be written, and counts
// with the readings.

const (
	// pastAtOnce is how many readings of one user's past exams are in the
	// job queue at once, queued or running. The server's queue runs one job
	// of a user at a time (cmd/study), so the second only waits there to
	// start as soon as the first ends; the desktop app runs two. Either way
	// the user's key is not called by more than two readings at once.
	pastAtOnce = 2
	// pastLineTick is how often the lines are looked at for a set that can
	// start: one that waited for room in a full queue, or for a restart.
	// Otherwise a set starts when it is asked for, and when a reading ends.
	pastLineTick = 30 * time.Second
)

// startPastWaits starts the reading of the user's waiting sets, the longest
// waiting first, while fewer than pastAtOnce of their readings are queued or
// running. except is a reading that is ending, not counted (0: none). A set
// that finds the queue full keeps its place.
func (s *Service) startPastWaits(ctx context.Context, us *store.UserStore, except int64) error {
	// One at a time over all users: two starts at once could both count one
	// reading under way and start two more.
	s.pastLine.Lock()
	defer s.pastLine.Unlock()
	jobs := s.Queue.ForUser(us.UserID())
	for {
		active, err := jobs.Active(ctx, except, PastExam.Name, PastPredict.Name)
		if err != nil || active >= pastAtOnce {
			return err
		}
		next, err := us.NextPastWait(ctx)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// A generated set is written, not read.
		kind := PastExam.Name
		if next.Origin == store.PastGenerated {
			kind = PastPredict.Name
		}
		_, err = us.StartPastExamJob(ctx, next.ID, jobRunning(ctx, jobs), func(tx tenant.DB) (int64, error) {
			job, err := jobs.In(tx).Enqueue(ctx, kind, CourseSubject(next.CourseID),
				JobInput{CourseID: next.CourseID, MaterialIDs: []int64{}, Provider: next.WaitProvider, ExamID: next.ID, QuestionID: next.WaitQuestion})
			return job.ID, err
		})
		switch {
		case errors.Is(err, queue.ErrTooMany):
			return nil
		case errors.Is(err, store.ErrConflict):
			// Its last reading still runs: that one reads it.
			if _, err := us.StopPastWait(ctx, next.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		case err != nil && !errors.Is(err, store.ErrNotFound): // a set deleted meanwhile is gone from the line
			return err
		}
	}
}

// afterPastReading starts the next waiting set of the user whose reading job
// is ending, whatever its outcome.
func (s *Service) afterPastReading(ctx context.Context, us *store.UserStore, jobID int64) {
	// The job's own context may be what ended it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.startPastWaits(ctx, us, jobID); err != nil {
		log.Printf("study: past exam line after job %d: %v", jobID, err)
	}
}

// RunPastExtracts starts the reading of waiting past exams that can start,
// now and every pastLineTick, until ctx ends.
func (s *Service) RunPastExtracts(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		users, err := s.Store.PastWaiters(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("study: past exam lines: %v", err)
		}
		for _, id := range users {
			if err := s.startPastWaits(ctx, s.Store.ForUser(id), 0); err != nil && ctx.Err() == nil {
				log.Printf("study: past exam line: %v", err)
			}
		}
		timer.Reset(pastLineTick)
	}
}

// StopPastExtract stops the reading of the questions of one of the user's
// sets: a set waiting leaves the line, a reading under way is canceled.
// The questions the set had stay.
func (s *Service) StopPastExtract(ctx context.Context, us *store.UserStore, examID int64) (store.PastExam, error) {
	exam, err := us.StopPastWait(ctx, examID)
	if err != nil {
		return store.PastExam{}, storeError(err)
	}
	jobs := s.Queue.ForUser(us.UserID())
	if exam.WaitAt == 0 && exam.JobID != 0 {
		if err := jobs.Cancel(ctx, exam.JobID); err != nil && !errors.Is(err, queue.ErrNotFound) {
			return store.PastExam{}, err
		}
	}
	// A canceled job that was only queued leaves room at once.
	if err := s.startPastWaits(ctx, us, 0); err != nil {
		return store.PastExam{}, err
	}
	exam, err = us.PastExam(ctx, examID)
	return exam, storeError(err)
}
