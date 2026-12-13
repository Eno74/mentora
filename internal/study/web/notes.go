package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"harness/internal/queue"
	"harness/internal/study/store"
	"harness/internal/study/transcript"
)

// noteView is one version of a lecture note. Blocks are there only when one
// note is read.
type noteView struct {
	ID           int64     `json:"id"`
	MaterialID   int64     `json:"material_id"`
	Version      int       `json:"version"`
	JobID        int64     `json:"job_id"`
	Status       string    `json:"status"` // queued, running, done or failed
	Error        *jobError `json:"error,omitempty"`
	Title        string    `json:"title"`
	Pages        int       `json:"pages"`
	PagesDone    int       `json:"pages_done"`
	Provider     string    `json:"provider"`
	Model        string    `json:"model"`
	InputTokens  int       `json:"input_tokens"`
	OutputTokens int       `json:"output_tokens"`
	CreatedAt    int64     `json:"created_at"`
	FinishedAt   int64     `json:"finished_at"`
	// Format is how the version is written: 1 page by page, 2 by sections,
	// 3 a story and every page explained (store.NoteFormatPages, …).
	Format int         `json:"format"`
	Blocks []blockView `json:"blocks,omitempty"`
}

type blockView struct {
	From     int    `json:"from"`
	To       int    `json:"to"`
	Markdown string `json:"markdown"`
	Skipped  string `json:"skipped,omitempty"`
	// Failed: the page could not be written, and can be tried again.
	Failed bool `json:"failed,omitempty"`
	// Tag is what the block is in a version of format 3: story, closing, or
	// its page's core, support, background or meta (store.TagStory, …).
	Tag string `json:"tag,omitempty"`
}

// noteFields is a note without the state of its job.
func noteFields(n store.LectureNote) noteView {
	return noteView{
		ID: n.ID, MaterialID: n.MaterialID, Version: n.Version, JobID: n.JobID, Title: n.Title, Pages: n.Pages, PagesDone: n.PagesDone,
		Provider: n.Provider, Model: n.Model, InputTokens: n.InputTokens, OutputTokens: n.OutputTokens, CreatedAt: n.CreatedAt, FinishedAt: n.FinishedAt,
		Format: n.Format,
	}
}

// viewNote shapes a note with the state of the job writing it. jobs must read
// in the snapshot n was read in: a job that ends after the note was read
// would make the note look failed (see snapshot). A finished note is done
// whatever became of its job, except while a job writes a failed page of it
// again; when that job failed, its error comes with the done note.
func viewNote(ctx context.Context, jobs *queue.UserQueue, n store.LectureNote) (noteView, error) {
	v := noteFields(n)
	job, err := jobs.Get(ctx, n.JobID)
	if n.FinishedAt != 0 {
		v.Status = string(queue.Done)
		switch {
		case errors.Is(err, queue.ErrNotFound):
		case err != nil:
			return noteView{}, err
		case job.Status == queue.Queued || job.Status == queue.Running:
			v.Status = string(job.Status)
		case job.Status == queue.Failed:
			v.Error = &jobError{job.ErrorCode, job.ErrorMessage}
		}
		return v, nil
	}
	switch {
	case errors.Is(err, queue.ErrNotFound):
		v.Status, v.Error = string(queue.Failed), &jobError{"interrupted", "The job writing this note is gone. Resume it."}
	case err != nil:
		return noteView{}, err
	case job.Status == queue.Done:
		// The job ended without writing the last page; it cannot, but say so.
		v.Status, v.Error = string(queue.Failed), &jobError{"internal", "Internal error."}
	default:
		v.Status = string(job.Status)
		if job.Status == queue.Failed {
			v.Error = &jobError{job.ErrorCode, job.ErrorMessage}
		}
	}
	return v, nil
}

// setPlace keeps where the student is in a material. The lecture sends it a
// few seconds after the reader stops, and once more as the page is left.
func (s *Server) setPlace(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Page      int     `json:"page"`
		Within    float64 `json:"within"`
		Block     int     `json:"block"`
		Paragraph int     `json:"paragraph"`
		View      string  `json:"view"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	place := store.ReadingPlace{MaterialID: id, Page: in.Page, Within: in.Within, Block: in.Block, Paragraph: in.Paragraph, View: in.View}
	if err := s.svc.SetPlace(r.Context(), a.us, place); err != nil {
		fail(w, "keep reading place", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// getMaterial returns a material with its course and the versions of its
// lecture note, which is what the lecture screen shows, and where it was left.
func (s *Server) getMaterial(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	m, _, err := a.us.MaterialFile(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read material", err)
		return
	}
	c, err := a.us.Course(r.Context(), m.CourseID)
	if err != nil {
		fail(w, "read course", err)
		return
	}
	// What the professor said on each page is shown with the week of its
	// class: the transcripts that have none yet get theirs.
	if err := s.svc.FillTranscriptWeeks(r.Context(), a.us, c.ID); err != nil {
		fail(w, "fill transcript weeks", err)
		return
	}
	out := struct {
		materialView
		CourseID    int64            `json:"course_id"`
		CourseName  string           `json:"course_name"`
		Notes       []noteView       `json:"notes"`
		Transcripts []transcriptView `json:"transcripts"`
		// Place is where the student left the material; null before any reading.
		Place *store.ReadingPlace `json:"place"`
		// PageTexts are the pages of a material kept as text with pages (an
		// HWP document), which has no PDF to show; absent for the others.
		PageTexts []string `json:"page_texts,omitempty"`
	}{materialView: viewMaterial(m), CourseID: c.ID, CourseName: c.Name}
	if m.Kind != "pdf" && m.Pages > 0 {
		texts, err := a.us.MaterialTexts(r.Context(), m.CourseID, []int64{m.ID})
		if err != nil {
			fail(w, "read material text", err)
			return
		}
		out.PageTexts = transcript.SplitPages(texts[0].Text, m.Pages)
	}
	err = s.snapshot(r.Context(), a, func(us *store.UserStore, jobs *queue.UserQueue) error {
		var err error
		if out.Place, err = us.Place(r.Context(), id); err != nil {
			return fmt.Errorf("read place: %w", err)
		}
		notes, err := us.LectureNotes(r.Context(), id)
		if err != nil {
			return fmt.Errorf("list notes: %w", err)
		}
		transcripts, err := us.Transcripts(r.Context(), id)
		if err != nil {
			return fmt.Errorf("list transcripts: %w", err)
		}
		if out.Transcripts, err = viewTranscripts(r.Context(), jobs, transcripts); err != nil {
			return fmt.Errorf("read transcript job: %w", err)
		}
		out.Notes = make([]noteView, len(notes))
		for i, n := range notes {
			if out.Notes[i], err = viewNote(r.Context(), jobs, n); err != nil {
				return fmt.Errorf("read note job: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		fail(w, "read material", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// materialFile sends the original of a PDF material for the page's own
// viewer to draw. It is sent as an attachment of no particular type, so a
// browser that opens the address directly saves it instead of rendering a
// document someone else made inside this site.
func (s *Server) materialFile(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	m, f, err := s.svc.OpenMaterialFile(r.Context(), a.us, id)
	if err != nil {
		fail(w, "open material", err)
		return
	}
	defer f.Close()
	if m.Kind != "pdf" {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Length", strconv.FormatInt(m.Size, 10))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.CopyN(w, f, m.Size)
}

func (s *Server) startNote(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	n, err := s.svc.StartLectureNote(r.Context(), a.us, id, in.Provider)
	if err != nil {
		fail(w, "start note", err)
		return
	}
	writeJSON(w, http.StatusCreated, queuedNote(n))
}

// retryNotePage starts a job that writes a failed page of a note again.
func (s *Server) retryNotePage(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
		Page     int    `json:"page"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	n, err := s.svc.RetryNotePage(r.Context(), a.us, id, in.Page, in.Provider)
	if err != nil {
		fail(w, "retry note page", err)
		return
	}
	writeJSON(w, http.StatusOK, queuedNote(n))
}

func (s *Server) resumeNote(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	n, err := s.svc.ResumeLectureNote(r.Context(), a.us, id, in.Provider)
	if err != nil {
		fail(w, "resume note", err)
		return
	}
	writeJSON(w, http.StatusOK, queuedNote(n))
}

// queuedNote is a note as it was stored together with the new job that
// writes it, which is queued in that moment.
func queuedNote(n store.LectureNote) noteView {
	v := noteFields(n)
	v.Status = string(queue.Queued)
	return v
}

func (s *Server) getNote(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var v noteView
	err := s.snapshot(r.Context(), a, func(us *store.UserStore, jobs *queue.UserQueue) error {
		n, err := us.LectureNote(r.Context(), id)
		if err != nil {
			return err
		}
		if v, err = viewNote(r.Context(), jobs, n); err != nil {
			return fmt.Errorf("read note job: %w", err)
		}
		list, err := us.NoteBlocks(r.Context(), n.ID)
		if err != nil {
			return fmt.Errorf("read note blocks: %w", err)
		}
		v.Blocks = make([]blockView, len(list))
		for i, b := range list {
			v.Blocks[i] = blockView{b.PageFrom, b.PageTo, b.Markdown, b.Skipped, b.Failed, b.Tag}
		}
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read note", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
