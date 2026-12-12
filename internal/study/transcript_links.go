package study

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"time"

	"harness/internal/queue"
	"harness/internal/study/sorting"
	"harness/internal/study/store"
	"harness/internal/study/transcript"
)

// The screen checking which lecture notes each class transcript of a course
// went with (#/courses/{id}/progress), linking the transcripts again by
// their words, and placing the transcripts uploaded together one after
// another.

// transcriptMaterialIDs are the notes a transcript covers now, in order.
func transcriptMaterialIDs(t store.Transcript) []int64 {
	ids := make([]int64, len(t.Materials))
	for i, m := range t.Materials {
		ids[i] = m.ID
	}
	return ids
}

// jobActive says whether the user's job is queued or running.
func jobActive(ctx context.Context, jobs *queue.UserQueue, id int64) bool {
	job, err := jobs.Get(ctx, id)
	return err == nil && (job.Status == queue.Queued || job.Status == queue.Running)
}

// notesProposal is the week of a stored transcript and the notes its words
// cover. score is how sure the week is; reason why it is that week.
type notesProposal struct {
	week   int
	score  float64
	reason string
	choice noteChoice
}

// transcriptNotes reads the week of the user's transcript (kept, else
// guessed from its name, its time and its start; a guessed week is kept for
// next time) and which notes of course c its words cover; with a provider,
// which its model chooses when the words do not tell.
func (s *Service) transcriptNotes(ctx context.Context, us *store.UserStore, c *inboxCourse, all []sorting.Course, t store.Transcript, provider string) (notesProposal, error) {
	p := notesProposal{week: t.Week, score: 1}
	if p.week == 0 {
		g, err := guessStoredWeek(ctx, us, c, all, t)
		if err != nil {
			return p, err
		}
		p.week, p.score, p.reason = g.Week, g.Score, g.Reason
	}
	stored, err := us.TranscriptParagraphs(ctx, t.ID, false)
	if err != nil {
		return p, err
	}
	paragraphs := make([]transcript.Paragraph, len(stored))
	for i, para := range stored {
		paragraphs[i] = transcript.Paragraph{Start: para.Start, End: para.End, Text: para.Text}
	}
	p.choice, err = s.classNotes(ctx, us, c, p.week, transcriptMaterialIDs(t), t.Name, paragraphs, provider)
	return p, err
}

// LinkedNote is the pages of one lecture note a transcript's paragraphs are
// on; From is 0 while none is.
type LinkedNote struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Week int    `json:"week"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

// LinkProposal is which notes linking by the words would choose, or a model
// asked by the student: By is "model" then, else "words".
type LinkProposal struct {
	MaterialIDs []int64 `json:"material_ids"`
	Reason      string  `json:"reason"`
	Sure        bool    `json:"sure"`
	By          string  `json:"by"`
}

// TranscriptLink is a transcript of the course and the notes it covers. By
// is "user" when the student chose them. Proposal is what linking by the
// words would choose, when it differs. Unsure: its words do not tell which
// notes it covers; a model may be asked (AskTranscriptNotes).
type TranscriptLink struct {
	ID         int64         `json:"id"`
	Name       string        `json:"name"`
	Week       int           `json:"week"`
	By         string        `json:"by"`
	Unsure     bool          `json:"unsure"`
	Status     string        `json:"status"`
	Paragraphs int           `json:"paragraphs"`
	Pending    int           `json:"pending"`
	Notes      []LinkedNote  `json:"notes"`
	Proposal   *LinkProposal `json:"proposal"`
}

// LinkNote is a lecture note of the course a transcript may cover.
type LinkNote struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Week  int    `json:"week"`
	Pages int    `json:"pages"`
}

// TranscriptLinks is what the screen checking the links shows.
type TranscriptLinks struct {
	Weeks       []InboxWeek      `json:"weeks"`
	Notes       []LinkNote       `json:"notes"`
	Transcripts []TranscriptLink `json:"transcripts"`
}

// transcriptStatus is what the screen says of a transcript's placing:
// waiting (its turn has not come), queued or running (a model places it),
// done (nothing left for a model), ready (paragraphs left, nothing started)
// or failed.
func transcriptStatus(ctx context.Context, jobs *queue.UserQueue, t store.Transcript) string {
	switch {
	case t.FinishedAt != 0:
		return string(queue.Done)
	case t.PlaceWait != "":
		return "waiting"
	case t.JobID == 0:
		return "ready"
	}
	job, err := jobs.Get(ctx, t.JobID)
	switch {
	case err != nil:
		return string(queue.Failed)
	case job.Status == queue.Done && t.Failed == t.Pending:
		return string(queue.Done)
	case job.Status == queue.Done:
		return string(queue.Failed)
	}
	return string(job.Status)
}

// CourseTranscriptLinks reads which notes each transcript of the course
// covers, the pages of each its paragraphs are on, and what linking by the
// words would choose instead.
func (s *Service) CourseTranscriptLinks(ctx context.Context, us *store.UserStore, courseID int64) (TranscriptLinks, error) {
	courses, err := inboxCourses(ctx, us)
	if err != nil {
		return TranscriptLinks{}, err
	}
	c := courseOf(courses, courseID)
	if c == nil {
		return TranscriptLinks{}, errNotFound
	}
	all := plainCourses(courses)
	out := TranscriptLinks{Weeks: []InboxWeek{}, Notes: []LinkNote{}, Transcripts: []TranscriptLink{}}
	for _, w := range c.Weeks {
		out.Weeks = append(out.Weeks, InboxWeek{Week: w.Week, Date: w.Date, Topic: w.Topic})
	}
	materials, err := us.Materials(ctx, courseID)
	if err != nil {
		return TranscriptLinks{}, err
	}
	for _, m := range materials {
		if m.Pages > 0 {
			out.Notes = append(out.Notes, LinkNote{ID: m.ID, Name: m.Name, Week: c.weekOf[m.ID], Pages: m.Pages})
		}
	}
	list, err := us.CourseTranscripts(ctx, courseID)
	if err != nil {
		return TranscriptLinks{}, err
	}
	jobs := s.Queue.ForUser(us.UserID())
	for _, t := range list {
		v := TranscriptLink{ID: t.ID, Name: t.Name, Week: t.Week, By: t.MaterialsBy, Status: transcriptStatus(ctx, jobs, t),
			Paragraphs: t.Paragraphs, Pending: t.Pending, Notes: []LinkedNote{}}
		for _, m := range t.Materials {
			v.Notes = append(v.Notes, LinkedNote{ID: m.ID, Name: m.Name, Week: c.weekOf[m.ID]})
		}
		paragraphs, err := us.TranscriptParagraphs(ctx, t.ID, false)
		if err != nil {
			return TranscriptLinks{}, err
		}
		for _, para := range paragraphs {
			if para.Decided == "pending" {
				continue
			}
			material, page := t.Locate(para.Page)
			for i := range v.Notes {
				if n := &v.Notes[i]; n.ID == material {
					if n.From == 0 || page < n.From {
						n.From = page
					}
					n.To = max(n.To, page)
				}
			}
		}
		if v.Status != "queued" && v.Status != "running" {
			p, err := s.transcriptNotes(ctx, us, c, all, t, "")
			if err != nil {
				return TranscriptLinks{}, err
			}
			v.Week, v.Unsure = p.week, !p.choice.Sure
			if len(p.choice.IDs) > 0 && !slices.Equal(p.choice.IDs, transcriptMaterialIDs(t)) {
				v.Proposal = &LinkProposal{MaterialIDs: p.choice.IDs, Reason: p.choice.Reason, Sure: p.choice.Sure, By: "words"}
			}
		}
		out.Transcripts = append(out.Transcripts, v)
	}
	return out, nil
}

// RelinkTranscripts links every transcript of the course the student did
// not link by hand to the notes its words clearly cover, where those differ
// from its notes now; its paragraphs are placed again by their words and
// order. A transcript a job is placing is left alone. It can be undone once
// from "자동 정리", as a sorting can.
func (s *Service) RelinkTranscripts(ctx context.Context, us *store.UserStore, courseID int64) (TranscriptLinks, error) {
	links, err := s.CourseTranscriptLinks(ctx, us, courseID)
	if err != nil {
		return TranscriptLinks{}, err
	}
	var relinks []store.TranscriptLink
	for _, t := range links.Transcripts {
		if t.By == "user" || t.Proposal == nil || !t.Proposal.Sure {
			continue
		}
		l, err := s.relinkPlan(ctx, us, TranscriptRelink{TranscriptID: t.ID, MaterialIDs: t.Proposal.MaterialIDs})
		if err != nil {
			return TranscriptLinks{}, err
		}
		relinks = append(relinks, l)
	}
	if len(relinks) > 0 {
		if err := us.ApplyOrganize(ctx, nil, relinks, s.transcriptBusy(ctx, us)); err != nil {
			return TranscriptLinks{}, organizeError(err)
		}
	}
	return s.CourseTranscriptLinks(ctx, us, courseID)
}

// SetTranscriptNotes has the user's transcript cover the notes the student
// chose, in order, marked as theirs: linking again leaves it alone. With
// auto it is handed back to linking by the words: it covers the notes they
// clearly point at, or keeps its notes.
func (s *Service) SetTranscriptNotes(ctx context.Context, us *store.UserStore, id int64, ids []int64, auto bool) (TranscriptLinks, error) {
	t, err := us.Transcript(ctx, id)
	if err != nil {
		return TranscriptLinks{}, storeError(err)
	}
	by := "user"
	if auto {
		courses, err := inboxCourses(ctx, us)
		if err != nil {
			return TranscriptLinks{}, err
		}
		c := courseOf(courses, t.CourseID)
		if c == nil {
			return TranscriptLinks{}, errNotFound
		}
		p, err := s.transcriptNotes(ctx, us, c, plainCourses(courses), t, "")
		if err != nil {
			return TranscriptLinks{}, storeError(err)
		}
		ids, by = transcriptMaterialIDs(t), ""
		if p.choice.Sure {
			ids = p.choice.IDs
		}
	}
	l, err := s.relinkPlan(ctx, us, TranscriptRelink{TranscriptID: id, MaterialIDs: ids})
	if err != nil {
		return TranscriptLinks{}, err
	}
	l.MaterialsBy = by
	if err := us.ApplyOrganize(ctx, nil, []store.TranscriptLink{l}, s.transcriptBusy(ctx, us)); err != nil {
		return TranscriptLinks{}, organizeError(err)
	}
	return s.CourseTranscriptLinks(ctx, us, t.CourseID)
}

// AskTranscriptNotes asks the model with provider's key which notes the
// user's transcript went through, for when its words do not tell: it is
// shown the names and starts of the notes it may cover and the start and end
// of the class. The answer is a proposal the student may take; when the
// words do tell, those are the proposal and no model is asked. No IDs: the
// model could not tell either, with its reason.
func (s *Service) AskTranscriptNotes(ctx context.Context, us *store.UserStore, id int64, provider string) (LinkProposal, error) {
	t, err := us.Transcript(ctx, id)
	if err != nil {
		return LinkProposal{}, storeError(err)
	}
	if err := s.checkProvider(ctx, us, provider); err != nil {
		return LinkProposal{}, err
	}
	courses, err := inboxCourses(ctx, us)
	if err != nil {
		return LinkProposal{}, err
	}
	c := courseOf(courses, t.CourseID)
	if c == nil {
		return LinkProposal{}, errNotFound
	}
	p, err := s.transcriptNotes(ctx, us, c, plainCourses(courses), t, provider)
	if err != nil {
		return LinkProposal{}, err
	}
	by := "words"
	if p.choice.ByModel {
		by = "model"
	}
	return LinkProposal{MaterialIDs: append([]int64{}, p.choice.IDs...), Reason: p.choice.Reason, Sure: p.choice.Sure, By: by}, nil
}

// PlaceTranscripts has every transcript of the course with paragraphs left
// for a model wait for its turn, and starts the first: they are placed one
// after another. It returns how many wait or run.
func (s *Service) PlaceTranscripts(ctx context.Context, us *store.UserStore, courseID int64, provider string) (int, error) {
	if _, err := us.Course(ctx, courseID); err != nil {
		return 0, storeError(err)
	}
	if err := s.checkProvider(ctx, us, provider); err != nil {
		return 0, err
	}
	list, err := us.CourseTranscripts(ctx, courseID)
	if err != nil {
		return 0, err
	}
	jobs := s.Queue.ForUser(us.UserID())
	var ids []int64
	for _, t := range list {
		if t.FinishedAt == 0 && t.Pending > 0 && (t.JobID == 0 || !jobActive(ctx, jobs, t.JobID)) {
			ids = append(ids, t.ID)
		}
	}
	n, err := us.WaitToPlace(ctx, ids, provider)
	if err != nil {
		return 0, err
	}
	if err := s.placeNext(ctx, us, 0); err != nil {
		return 0, err
	}
	return n, nil
}

// StopPlacing takes the course's transcripts out of the wait to be placed;
// one being placed goes on.
func (s *Service) StopPlacing(ctx context.Context, us *store.UserStore, courseID int64) error {
	if _, err := us.Course(ctx, courseID); err != nil {
		return storeError(err)
	}
	return us.StopWaiting(ctx, courseID)
}

// placeNext starts the transcript that has waited longest to be placed,
// unless a job of the user other than except is placing one now.
func (s *Service) placeNext(ctx context.Context, us *store.UserStore, except int64) error {
	jobs := s.Queue.ForUser(us.UserID())
	running, err := us.PlacingJobs(ctx)
	if err != nil {
		return err
	}
	for _, id := range running {
		if id != except && jobActive(ctx, jobs, id) {
			return nil
		}
	}
	for {
		t, provider, err := us.NextWaiting(ctx)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// Starting its job takes it out of the wait in the same transaction:
		// it is always seen either waiting or being placed.
		_, err = s.enqueueTranscript(ctx, us, t, provider, true, s.transcriptBusy(ctx, us))
		switch {
		case errors.Is(err, store.ErrConflict):
			// Placed already, or being placed: it waits no more.
			if err := us.ClearWaiting(ctx, t.ID); err != nil {
				return err
			}
			continue
		case errors.Is(err, queue.ErrTooMany):
			// The queue is full: it waits for the next job of the user to
			// finish (startsWaiting).
			return nil
		}
		return err
	}
}

// startsWaiting starts the next transcript waiting to be placed once a job
// of the user ends: the queue has room again, and one placing a transcript
// is over.
func (s *Service) startsWaiting(h queue.Handler) queue.Handler {
	return func(ctx context.Context, job queue.Job) (json.RawMessage, error) {
		out, err := h(ctx, job)
		if err := s.placeNext(ctx, s.Store.ForUser(job.UserID), job.ID); err != nil {
			log.Printf("study: next transcript to place: %v", err)
		}
		return out, err
	}
}

// FillTranscriptWeeks keeps the week of each transcript of the course that
// has none yet, where its name, time and start tell it surely: the lecture
// screen shows the week beside what was said.
func (s *Service) FillTranscriptWeeks(ctx context.Context, us *store.UserStore, courseID int64) error {
	list, err := us.CourseTranscripts(ctx, courseID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(list, func(t store.Transcript) bool { return t.Week == 0 }) {
		return nil
	}
	courses, err := inboxCourses(ctx, us)
	if err != nil {
		return err
	}
	c := courseOf(courses, courseID)
	if c == nil {
		return nil
	}
	all := plainCourses(courses)
	for _, t := range list {
		if t.Week == 0 {
			if _, err := guessStoredWeek(ctx, us, c, all, t); err != nil {
				return err
			}
		}
	}
	return nil
}

// guessStoredWeek guesses the week of a stored transcript of course c from
// its name, its time and its start, and keeps a sure guess.
func guessStoredWeek(ctx context.Context, us *store.UserStore, c *inboxCourse, all []sorting.Course, t store.Transcript) (sorting.Guess, error) {
	text, err := us.TranscriptOpening(ctx, t.ID, inboxExcerpt)
	if err != nil {
		return sorting.Guess{}, err
	}
	f := sorting.File{Name: t.Name, Kind: sorting.Transcript, Text: excerpt(text),
		Taken: sorting.TakenAt(t.Name, text, t.Modified, time.UnixMilli(t.CreatedAt).Year())}
	g := sorting.MatchTranscriptWeek(c.Course, f, sorting.TermOf(f.Taken.Date, all))
	if g.Week > 0 && g.Score >= sorting.Sure {
		return g, us.SetTranscriptWeek(ctx, t.ID, g.Week)
	}
	return g, nil
}
