package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"

	"harness/internal/queue"
	"harness/internal/study"
	"harness/internal/study/store"
)

// transcriptView is a class transcript. Its paragraphs are there only when
// one transcript is read.
type transcriptView struct {
	ID int64 `json:"id"`
	// Materials are the PDFs the transcript covers, in the order the class
	// went through them.
	Materials    []transcriptMaterialView `json:"materials"`
	Name         string                   `json:"name"`
	Week         int                      `json:"week"` // of the class, 0 when not known
	Format       string                   `json:"format"`
	RollCalls    int                      `json:"roll_calls"`
	Names        int                      `json:"names"`
	Masked       int                      `json:"masked"`
	Paragraphs   int                      `json:"paragraphs"`
	Pending      int                      `json:"pending"`
	Failed       int                      `json:"failed"` // of the pending, those a model could not place
	JobID        int64                    `json:"job_id"`
	Status       string                   `json:"status"` // ready (nothing started), waiting (for its turn), queued, running, done or failed
	Error        *jobError                `json:"error,omitempty"`
	Provider     string                   `json:"provider"`
	Model        string                   `json:"model"`
	InputTokens  int                      `json:"input_tokens"`
	OutputTokens int                      `json:"output_tokens"`
	CreatedAt    int64                    `json:"created_at"`
	FinishedAt   int64                    `json:"finished_at"`
	Items        []paragraphView          `json:"items,omitempty"`
}

type transcriptMaterialView struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type paragraphView struct {
	Seq        int    `json:"seq"`
	Start      int64  `json:"start"` // milliseconds; -1 without times
	End        int64  `json:"end"`
	Text       string `json:"text"`
	MaterialID int64  `json:"material_id"` // the PDF it was said at
	Page       int    `json:"page"`        // the page of that PDF
	Kind       string `json:"kind"`        // explain, extra, exam
	Decided    string `json:"decided"`     // text, order, model, pending
}

// viewParagraph shapes a paragraph said at page of the material.
func viewParagraph(p store.TranscriptParagraph, materialID int64, page int) paragraphView {
	return paragraphView{Seq: p.Seq, Start: p.Start, End: p.End, Text: p.Text, MaterialID: materialID, Page: page, Kind: p.Kind, Decided: p.Decided}
}

// transcriptFields is a transcript without the state of its job.
func transcriptFields(t store.Transcript) transcriptView {
	materials := make([]transcriptMaterialView, len(t.Materials))
	for i, m := range t.Materials {
		materials[i] = transcriptMaterialView{m.ID, m.Name}
	}
	return transcriptView{
		ID: t.ID, Materials: materials, Name: t.Name, Week: t.Week, Format: t.Format,
		RollCalls: t.RollCalls, Names: t.Names, Masked: t.Masked, Paragraphs: t.Paragraphs, Pending: t.Pending, Failed: t.Failed,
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
	case t.PlaceWait != "":
		// Its turn to be placed has not come (study.PlaceTranscripts).
		v.Status = "waiting"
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
	case job.Status == queue.Done && t.Failed == t.Pending:
		// What is still open is what a model could not place; it can be
		// tried again.
		v.Status = string(queue.Done)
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
// much was taken out, never the names. Before the file, the form may have
// the fields material (further PDFs, in order), modified (the file's time,
// "YYYY-MM-DDTHH:MM") and auto ("1": the PDFs are those the guess of the
// transcript's week chose, not picked by hand).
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
	// The class went through the material of the path first, then those of
	// the material fields, in order; the file comes last.
	ids := []int64{id}
	meta := study.TranscriptMeta{MaterialsBy: "user"}
	var part *multipart.Part
	for {
		if part, err = reader.NextPart(); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "The form needs one field named file.")
			return
		}
		if part.FormName() == "modified" || part.FormName() == "auto" || part.FormName() == "week" {
			value, _ := io.ReadAll(io.LimitReader(part, 64))
			switch part.FormName() {
			case "modified":
				meta.Modified = string(value)
			case "week":
				meta.Week, _ = strconv.Atoi(string(value))
			default:
				if string(value) == "1" {
					meta.MaterialsBy = ""
				}
			}
			continue
		}
		if part.FormName() != "material" {
			break
		}
		value, _ := io.ReadAll(io.LimitReader(part, 20))
		next, err := strconv.ParseInt(string(value), 10, 64)
		if err != nil || next <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "A material field holds the ID of a material.")
			return
		}
		if ids = append(ids, next); len(ids) > study.MaxTranscriptMaterials {
			writeError(w, http.StatusBadRequest, "invalid_transcript_materials", fmt.Sprintf("Select between 1 and %d PDF materials, each once.", study.MaxTranscriptMaterials))
			return
		}
	}
	if part.FormName() != "file" {
		writeError(w, http.StatusBadRequest, "invalid_request", "The form needs one field named file.")
		return
	}
	t, err := s.svc.AddTranscript(r.Context(), a.us, ids, part.FileName(), part, meta)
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

// guessTranscript says which week of the course a transcript about to be
// uploaded seems to be of, and the PDFs of that week. The form has the
// optional fields modified (the file's time, "YYYY-MM-DDTHH:MM") and
// provider (ask the model with this key when the rules are unsure), then
// "file": the start of the transcript.
func (s *Server) guessTranscript(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, study.GuessBytes+1<<16)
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
	modified, provider := "", ""
	for {
		part, err := reader.NextPart()
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "The form needs a field named file.")
			return
		}
		switch part.FormName() {
		case "modified", "provider":
			value, _ := io.ReadAll(io.LimitReader(part, 64))
			if part.FormName() == "modified" {
				modified = string(value)
			} else {
				provider = string(value)
			}
			continue
		case "file":
		default:
			writeError(w, http.StatusBadRequest, "invalid_request", "Unknown form field.")
			return
		}
		if provider != "" {
			// The model runs with the student's key: bounded like their questions.
			if ok, wait := s.chatLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
				tooMany(w, wait)
				return
			}
		}
		g, err := s.svc.GuessTranscript(r.Context(), a.us, id, part.FileName(), modified, part, provider)
		if err != nil {
			fail(w, "guess transcript week", err)
			return
		}
		writeJSON(w, http.StatusOK, g)
		return
	}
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
			material, page := t.Locate(p.Page)
			v.Items[i] = viewParagraph(p, material, page)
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

// estimateTranscript says what placing the open paragraphs with the provider
// of the query is expected to take, before the student starts it.
func (s *Server) estimateTranscript(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	e, err := s.svc.EstimateTranscript(r.Context(), a.us, id, r.URL.Query().Get("provider"))
	if err != nil {
		fail(w, "estimate transcript job", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Paragraphs   int `json:"paragraphs"`
		Runs         int `json:"runs"`
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	}{e.Paragraphs, e.Runs, e.InputTokens, e.OutputTokens})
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
	memories, err := a.us.ActiveMemories(r.Context(), id)
	if err != nil {
		fail(w, "read memories", err)
		return
	}
	out := struct {
		CourseID   int64        `json:"course_id"`
		CourseName string       `json:"course_name"`
		Memories   []memoryView `json:"memories"` // what the student remembers about the exam
		Extra      []remarkView `json:"extra"`
		Exam       []remarkView `json:"exam"`
	}{CourseID: c.ID, CourseName: c.Name, Memories: []memoryView{}}
	for _, m := range memories {
		if m.Kind == "exam" {
			out.Memories = append(out.Memories, viewMemory(m))
		}
	}
	for _, kind := range []string{"extra", "exam"} {
		list, err := a.us.Remarks(r.Context(), id, kind)
		if err != nil {
			fail(w, "list remarks", err)
			return
		}
		views := make([]remarkView, len(list))
		for i, rm := range list {
			views[i] = remarkView{rm.TranscriptID, rm.TranscriptName, rm.MaterialName, viewParagraph(rm.TranscriptParagraph, rm.MaterialID, rm.Page)}
		}
		if kind == "extra" {
			out.Extra = views
		} else {
			out.Exam = views
		}
	}
	writeJSON(w, http.StatusOK, out)
}
