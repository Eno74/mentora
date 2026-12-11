package web

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"

	"harness/internal/queue"
	"harness/internal/study"
	"harness/internal/study/store"
)

// transcriptView is a class transcript. Its paragraphs are there only when
// one transcript is read.
type transcriptView struct {
	ID           int64           `json:"id"`
	MaterialID   int64           `json:"material_id"`
	MaterialName string          `json:"material_name"`
	Name         string          `json:"name"`
	Format       string          `json:"format"`
	RollCalls    int             `json:"roll_calls"`
	Names        int             `json:"names"`
	Masked       int             `json:"masked"`
	Paragraphs   int             `json:"paragraphs"`
	Pending      int             `json:"pending"`
	JobID        int64           `json:"job_id"`
	Status       string          `json:"status"` // ready (nothing started), queued, running, done or failed
	Error        *jobError       `json:"error,omitempty"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	InputTokens  int             `json:"input_tokens"`
	OutputTokens int             `json:"output_tokens"`
	CreatedAt    int64           `json:"created_at"`
	FinishedAt   int64           `json:"finished_at"`
	Items        []paragraphView `json:"items,omitempty"`
}

type paragraphView struct {
	Seq     int    `json:"seq"`
	Start   int64  `json:"start"` // milliseconds; -1 without times
	End     int64  `json:"end"`
	Text    string `json:"text"`
	Page    int    `json:"page"`
	Kind    string `json:"kind"`    // explain, extra, exam
	Decided string `json:"decided"` // text, order, model, pending
}

func viewParagraph(p store.TranscriptParagraph) paragraphView {
	return paragraphView{Seq: p.Seq, Start: p.Start, End: p.End, Text: p.Text, Page: p.Page, Kind: p.Kind, Decided: p.Decided}
}

// transcriptFields is a transcript without the state of its job.
func transcriptFields(t store.Transcript) transcriptView {
	return transcriptView{
		ID: t.ID, MaterialID: t.MaterialID, MaterialName: t.MaterialName, Name: t.Name, Format: t.Format,
		RollCalls: t.RollCalls, Names: t.Names, Masked: t.Masked, Paragraphs: t.Paragraphs, Pending: t.Pending,
		JobID: t.JobID, Provider: t.Provider, Model: t.Model, InputTokens: t.InputTokens, OutputTokens: t.OutputTokens,
		CreatedAt: t.CreatedAt, FinishedAt: t.FinishedAt,
	}
}

// viewTranscript shapes a transcript with the state of the job placing it.
// jobs must read in the snapshot t was read in: a job that ends after the
// transcript was read would make it look failed (see snapshot). A finished
// transcript is done whatever became of its job.
func viewTranscript(ctx context.Context, jobs *queue.UserQueue, t store.Transcript) (transcriptView, error) {
	v := transcriptFields(t)
	switch {
	case t.FinishedAt != 0:
		v.Status = string(queue.Done)
		return v, nil
	case t.JobID == 0:
		v.Status = "ready"
		return v, nil
	}
	job, err := jobs.Get(ctx, t.JobID)
	switch {
	case errors.Is(err, queue.ErrNotFound):
		v.Status, v.Error = string(queue.Failed), &jobError{"interrupted", "The job placing this transcript is gone. Resume it."}
	case err != nil:
		return transcriptView{}, err
	case job.Status == queue.Done:
		// The job ended with paragraphs still open; it cannot, but say so.
		v.Status, v.Error = string(queue.Failed), &jobError{"internal", "Internal error."}
	default:
		v.Status = string(job.Status)
		if job.Status == queue.Failed {
			v.Error = &jobError{job.ErrorCode, job.ErrorMessage}
		}
	}
	return v, nil
}

func viewTranscripts(ctx context.Context, jobs *queue.UserQueue, list []store.Transcript) ([]transcriptView, error) {
	out := make([]transcriptView, len(list))
	for i, t := range list {
		v, err := viewTranscript(ctx, jobs, t)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// uploadTranscript takes a transcript file for a PDF material. What is stored
// is its paragraphs after the roll call was taken out; the answer says how
// much was taken out, never the names.
func (s *Server) uploadTranscript(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if ok, wait := s.uploadLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, study.MaxTranscriptBytes+1<<20)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "multipart/form-data" {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file as multipart/form-data.")
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file as multipart/form-data.")
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		writeError(w, http.StatusBadRequest, "invalid_request", "The form needs one field named file.")
		return
	}
	t, err := s.svc.AddTranscript(r.Context(), a.us, id, part.FileName(), part)
	if err != nil {
		fail(w, "add transcript", err)
		return
	}
	// A new transcript has no job: no job is read.
	v, err := viewTranscript(r.Context(), s.svc.Queue.ForUser(a.user.ID), t)
	if err != nil {
		fail(w, "read transcript job", err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) getTranscript(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var v transcriptView
	err := s.snapshot(r.Context(), a, func(us *store.UserStore, jobs *queue.UserQueue) error {
		t, err := us.Transcript(r.Context(), id)
		if err != nil {
			return err
		}
		if v, err = viewTranscript(r.Context(), jobs, t); err != nil {
			return fmt.Errorf("read transcript job: %w", err)
		}
		list, err := us.TranscriptParagraphs(r.Context(), t.ID, false)
		if err != nil {
			return fmt.Errorf("read transcript paragraphs: %w", err)
		}
		v.Items = make([]paragraphView, len(list))
		for i, p := range list {
			v.Items[i] = viewParagraph(p)
		}
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read transcript", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// placeTranscript starts the job that places the open paragraphs, or resumes
// it after a failure or a cancel.
func (s *Server) placeTranscript(w http.ResponseWriter, r *http.Request, a account) {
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
	t, err := s.svc.StartTranscriptJob(r.Context(), a.us, id, in.Provider)
	if err != nil {
		fail(w, "start transcript job", err)
		return
	}
	// The transcript was stored together with its new job, queued in that moment.
	v := transcriptFields(t)
	v.Status = string(queue.Queued)
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) deleteTranscript(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DeleteTranscript(r.Context(), a.us, id); err != nil {
		fail(w, "delete transcript", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type remarkView struct {
	TranscriptID   int64  `json:"transcript_id"`
	TranscriptName string `json:"transcript_name"`
	MaterialID     int64  `json:"material_id"`
	MaterialName   string `json:"material_name"`
	paragraphView
}

// getRemarks lists what the transcripts of a course have that the materials
// do not, and what they say about the exam.
func (s *Server) getRemarks(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	c, err := a.us.Course(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read course", err)
		return
	}
	note, err := a.us.OffMaterial(r.Context(), id)
	if err != nil {
		fail(w, "read off-material note", err)
		return
	}
	out := struct {
		CourseID    int64        `json:"course_id"`
		CourseName  string       `json:"course_name"`
		OffMaterial string       `json:"off_material"`
		Extra       []remarkView `json:"extra"`
		Exam        []remarkView `json:"exam"`
	}{CourseID: c.ID, CourseName: c.Name, OffMaterial: note}
	for _, kind := range []string{"extra", "exam"} {
		list, err := a.us.Remarks(r.Context(), id, kind)
		if err != nil {
			fail(w, "list remarks", err)
			return
		}
		views := make([]remarkView, len(list))
		for i, rm := range list {
			views[i] = remarkView{rm.TranscriptID, rm.TranscriptName, rm.MaterialID, rm.MaterialName, viewParagraph(rm.TranscriptParagraph)}
		}
		if kind == "extra" {
			out.Extra = views
		} else {
			out.Exam = views
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) putOffMaterial(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		OffMaterial string `json:"off_material"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.svc.SetOffMaterial(r.Context(), a.us, id, in.OffMaterial); err != nil {
		fail(w, "save off-material note", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
