package study

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"harness/internal/agent"
	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/queue"
	"harness/internal/study/store"
)

// Limits of a syllabus or timetable upload.
const (
	MaxImageBytes = 5 << 20 // one picture; what the providers take inline
	// MaxImportTokens is the estimated size of a syllabus text. A syllabus is
	// a few pages; a longer file is course material, not a syllabus.
	MaxImportTokens = 60_000
	// imageTokens is what a picture is reckoned at before it is sent.
	imageTokens = 2_000
)

var (
	grade   = agent.Schema{Type: "object", Required: []string{"name", "weight"}, Properties: map[string]agent.Schema{"name": {Type: "string", MaxLength: 200}, "weight": {Type: "number", Description: "Percent of the grade."}}}
	meeting = agent.Schema{Type: "object", Required: []string{"weekday", "start", "end", "place"}, Properties: map[string]agent.Schema{
		"weekday": {Type: "integer", Description: "0 Sunday, 1 Monday, ... 6 Saturday."},
		"start":   {Type: "string", Description: "HH:MM, 24-hour.", MaxLength: 20},
		"end":     {Type: "string", Description: "HH:MM, 24-hour.", MaxLength: 20},
		"place":   {Type: "string", Description: "Room, or empty.", MaxLength: 200},
	}}
	week = agent.Schema{Type: "object", Required: []string{"week", "date", "topic", "question"}, Properties: map[string]agent.Schema{
		"week":     {Type: "integer", Description: "Week number, 1 to 30."},
		"date":     {Type: "string", Description: "YYYY-MM-DD of the week's first class, or empty when not given.", MaxLength: 20},
		"topic":    {Type: "string", Description: "What the week covers, at most 300 characters.", MaxLength: 1000},
		"question": {Type: "string", Description: "The week's key question if the syllabus states or clearly implies one, else empty.", MaxLength: 1000},
	}}
	event = agent.Schema{Type: "object", Required: []string{"kind", "title", "date", "time", "scope_from", "scope_to", "scope_text"}, Properties: map[string]agent.Schema{
		"kind":       {Type: "string", Enum: []string{"exam", "assignment", "quiz", "other"}},
		"title":      {Type: "string", Description: "As the syllabus names it, such as 중간고사 or 과제 1.", MaxLength: 300},
		"date":       {Type: "string", Description: "YYYY-MM-DD (the due date of an assignment), or empty when not given.", MaxLength: 20},
		"time":       {Type: "string", Description: "HH:MM, or empty.", MaxLength: 20},
		"scope_from": {Type: "integer", Description: "First week of an exam's scope, or 0."},
		"scope_to":   {Type: "integer", Description: "Last week of an exam's scope, or 0."},
		"scope_text": {Type: "string", Description: "The scope in the syllabus's words (chapters, topics), or empty.", MaxLength: 1000},
	}}
)

// Syllabus reads a syllabus or a picture of a timetable into course
// information. It has no tools: the whole input is in the task. Its result is
// only a proposal; the student checks it before anything is saved.
var Syllabus = agent.Kind{
	Name: "syllabus",
	System: `You read a university course's syllabus, or a picture of a student's timetable, and fill in the course's information. Call ` + agent.SubmitTool + ` once with the result.

` + untrusted + `

Take only what the input says; leave a field empty (or 0, or an empty list) where it says nothing. Do not guess dates.
- Dates are YYYY-MM-DD. Where the input gives a month and day without a year, take the year that puts the date in the term around the date the task calls today.
- meetings are the weekly class times of this course. A timetable may show several courses: take only the times of the course named in the task, matching its name loosely; if none matches, leave meetings empty.
- weeks is the week-by-week plan; events are exams, quizzes and assignments with their dates. For an exam give its scope as a range of weeks when the syllabus says which weeks, and in its own words in scope_text.
- grading lists the parts of the grade with their percentages.
Write overview, topics and questions in the language of the syllabus.

` + memoryRule + ` Use it only to read the input better; take the course's information from the input alone.`,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"title", "overview", "textbook", "grading", "meetings", "weeks", "events"},
		Properties: map[string]agent.Schema{
			"title":    {Type: "string", Description: "The course's name as the input gives it.", MaxLength: 200},
			"overview": {Type: "string", Description: "What the course is about, two or three sentences.", MaxLength: 4000},
			"textbook": {Type: "string", Description: "The textbook, or empty.", MaxLength: 1000},
			"grading":  {Type: "array", Items: &grade, MaxItems: maxGrades},
			"meetings": {Type: "array", Items: &meeting, MaxItems: maxMeetings},
			"weeks":    {Type: "array", Items: &week, MaxItems: maxWeeks},
			"events":   {Type: "array", Items: &event, MaxItems: maxEvents},
		},
	},
	// MaxOutputTokens is the model's own limit (jobModel.input).
	Limits: agent.Limits{MaxSteps: 4, MaxTokens: 400_000, MaxToolOutput: 1 << 16},
}

// ImportView is an upload as the page sees it.
type ImportView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	CreatedAt int64  `json:"created_at"`
}

// sniffImage reports the media type of a PNG, JPEG or WebP picture.
func sniffImage(head []byte) (string, bool) {
	switch {
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", true
	case bytes.HasPrefix(head, []byte("\xFF\xD8\xFF")):
		return "image/jpeg", true
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "image/webp", true
	}
	return "", false
}

// AddImport keeps an uploaded syllabus (PDF or text) or timetable picture
// for extraction. Nothing is read by a model here: that starts only with
// StartExtract, when the student asks.
func (s *Service) AddImport(ctx context.Context, us *store.UserStore, courseID int64, filename string, upload io.Reader) (ImportView, error) {
	if _, err := us.Course(ctx, courseID); err != nil {
		return ImportView{}, storeError(err)
	}
	temp, size, _, err := s.Files.receive(upload, MaxUploadBytes)
	if errors.Is(err, errUpload) {
		return ImportView{}, problem(http.StatusBadRequest, "upload_failed", "The upload did not arrive completely.")
	}
	if err != nil {
		return ImportView{}, err
	}
	defer s.Files.remove(temp)
	if size > MaxUploadBytes {
		return ImportView{}, problem(http.StatusRequestEntityTooLarge, "too_large", "The file is larger than %d MB.", MaxUploadBytes>>20)
	}
	file, err := s.Files.root.Open(temp)
	if err != nil {
		return ImportView{}, err
	}
	defer file.Close()
	head := make([]byte, 1024)
	n, _ := file.ReadAt(head, 0)
	im := store.Import{Name: displayName(filename)}
	if media, ok := sniffImage(head[:n]); ok {
		if size > MaxImageBytes {
			return ImportView{}, problem(http.StatusRequestEntityTooLarge, "too_large", "A picture may be at most %d MB.", MaxImageBytes>>20)
		}
		im.Kind, im.MediaType, im.Tokens = "image", media, imageTokens
		im.Data = make([]byte, size)
		if _, err := file.ReadAt(im.Data, 0); err != nil {
			return ImportView{}, err
		}
	} else {
		kind, ok := extract.Sniff(head[:n])
		if !ok {
			return ImportView{}, problem(http.StatusUnsupportedMediaType, "unsupported_type", "Only PDF, plain text and PNG, JPEG or WebP pictures can be uploaded here.")
		}
		var doc extract.Document
		switch kind {
		case extract.KindPDF:
			doc, err = extract.PDF(ctx, file, extract.Limits{MaxPages: MaxPDFPages, MaxChars: MaxChars, Timeout: ExtractTimeout})
		case extract.KindText:
			if size > MaxTextBytes {
				return ImportView{}, problem(http.StatusRequestEntityTooLarge, "too_large", "A text file may be at most %d MB.", MaxTextBytes>>20)
			}
			data := make([]byte, size)
			if _, err := file.ReadAt(data, 0); err != nil {
				return ImportView{}, err
			}
			doc, err = extract.Text(data, MaxChars)
		}
		if err != nil {
			return ImportView{}, extractError(err)
		}
		im.Kind, im.Text, im.Tokens = string(kind), doc.Text, llm.EstimateTokens(doc.Text)
		if im.Tokens > MaxImportTokens {
			return ImportView{}, problem(http.StatusUnprocessableEntity, "syllabus_too_long", "This is too long for a syllabus. Upload it as course material instead.")
		}
	}
	saved, err := us.AddImport(ctx, courseID, im)
	if err != nil {
		return ImportView{}, storeError(err)
	}
	return ImportView{ID: saved.ID, Name: saved.Name, Kind: saved.Kind, CreatedAt: saved.CreatedAt}, nil
}

// StartExtract queues the reading of an upload with the student's key. The
// student starts it; a failed one is started again the same way, from the
// same upload.
func (s *Service) StartExtract(ctx context.Context, us *store.UserStore, courseID, importID int64, provider, today string) (queue.Job, error) {
	if _, ok := s.provider(provider); !ok {
		return queue.Job{}, problem(http.StatusBadRequest, "unknown_provider", "This provider is not available.")
	}
	if !validDate(today) {
		return queue.Job{}, problem(http.StatusBadRequest, "invalid_request", "today must be YYYY-MM-DD.")
	}
	if _, err := us.Import(ctx, courseID, importID); err != nil {
		return queue.Job{}, storeError(err)
	}
	if _, _, err := us.SealedKey(ctx, provider); errors.Is(err, store.ErrNotFound) {
		return queue.Job{}, problem(http.StatusConflict, "key_missing", "No API key is stored for this provider.")
	} else if err != nil {
		return queue.Job{}, err
	}
	job, err := s.Queue.ForUser(us.UserID()).Enqueue(ctx, Syllabus.Name, CourseSubject(courseID),
		JobInput{CourseID: courseID, MaterialIDs: []int64{}, Provider: provider, ImportID: importID, Today: today})
	if errors.Is(err, queue.ErrTooMany) {
		return queue.Job{}, problem(http.StatusTooManyRequests, "too_many_jobs", "Too many jobs are waiting. Wait for one to finish.")
	}
	return job, err
}

// runSyllabus reads one upload in one run and keeps the result as a
// proposal in the job; nothing of the course changes.
func (s *Service) runSyllabus(ctx context.Context, job queue.Job) (json.RawMessage, error) {
	var in JobInput
	if err := json.Unmarshal(job.Payload, &in); err != nil {
		return nil, fmt.Errorf("study: job payload: %w", err)
	}
	us := s.Store.ForUser(job.UserID)
	course, err := us.Course(ctx, in.CourseID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, &queue.Failure{Code: "course_missing", Message: "The course no longer exists."}
	}
	if err != nil {
		return nil, err
	}
	im, err := us.Import(ctx, in.CourseID, in.ImportID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, &queue.Failure{Code: "import_missing", Message: "The uploaded file no longer exists. Upload it again."}
	}
	if err != nil {
		return nil, err
	}
	m, err := s.jobModel(ctx, us, fmt.Sprintf("job %d", job.ID), in.Provider)
	if err != nil {
		return nil, err
	}
	if im.Tokens+m.maxOutput()+overheadTokens > m.info.ContextWindow(m.model) {
		return nil, &queue.Failure{Code: "context_overflow", Message: "The content does not fit the model's context window."}
	}
	heading, _ := json.Marshal(map[string]string{"course": course.Name, "today": in.Today, "file": im.Name})
	memory, err := s.memory(ctx, us, in.CourseID, "exam", "other")
	if err != nil {
		return nil, err
	}
	task := string(heading) + "\n"
	if memory != "" {
		task += memory + "\n\n"
	}
	var images []llm.Image
	if im.Kind == "image" {
		task += "The input is the attached picture."
		images = []llm.Image{{MediaType: im.MediaType, Data: im.Data}}
	} else {
		task += "=== input ===\n" + im.Text + "\n=== end of input ==="
	}
	res, err := agent.Run(ctx, m.input(agent.Input{Kind: Syllabus, Task: task, Images: images}))
	out := JobOutput{Provider: in.Provider, Model: m.model, Parts: 1}
	if res != nil {
		out.InputTokens, out.OutputTokens = res.Usage.InputTokens, res.Usage.OutputTokens
	}
	if err != nil {
		return nil, failure(job, err)
	}
	var raw struct {
		Title string `json:"title"`
		store.Syllabus
	}
	if err := json.Unmarshal(res.Value, &raw); err != nil {
		return nil, fmt.Errorf("study: syllabus result: %w", err)
	}
	clean, _ := normalize(raw.Syllabus, false, nil)
	clean.Importance = store.DefaultImportance // the student's to say, not the syllabus's
	out.Title = cleanName(raw.Title, 200)
	out.Syllabus = &clean
	return json.Marshal(out)
}
