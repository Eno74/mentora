package study

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/llm/providers"
	"harness/internal/queue"
	"harness/internal/study/store"
)

// JobInput is the stored payload of a job: which materials (or, for a
// syllabus, which upload), with whose key. The key itself is not in it; a run
// looks the key up when it starts.
type JobInput struct {
	CourseID    int64   `json:"course_id"`
	MaterialIDs []int64 `json:"material_ids"`
	Provider    string  `json:"provider"`
	ImportID    int64   `json:"import_id,omitempty"`
	// Today is the student's date when a syllabus job was started, so the
	// model can tell the year of a date written without one.
	Today string `json:"today,omitempty"`
	// NoteID is the lecture note a LectureNote job writes.
	NoteID int64 `json:"note_id,omitempty"`
	// Page is a failed page of that note the job writes again first.
	Page int `json:"page,omitempty"`
	// TranscriptID is the transcript a TranscriptMap job places.
	TranscriptID int64 `json:"transcript_id,omitempty"`
	// InboxIDs are the waiting uploads an InboxSort job asks about.
	InboxIDs []int64 `json:"inbox_ids,omitempty"`
	// ExamID is the past exam a PastExam job reads the questions of, and
	// QuestionID the question it reads again alone (0: all of them).
	ExamID     int64 `json:"exam_id,omitempty"`
	QuestionID int64 `json:"question_id,omitempty"`
}

// JobOutput is the stored result of a finished job.
type JobOutput struct {
	Title    string `json:"title"`
	NotesMD  string `json:"notes_md"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Parts    int    `json:"parts"` // runs the materials were split into
	// Next is the job that goes on with the rest of the work (a transcript
	// job whose time ran short).
	Next         int64 `json:"next,omitempty"`
	InputTokens  int   `json:"input_tokens"`
	OutputTokens int   `json:"output_tokens"`
	// Syllabus is what a syllabus job read, for the student to check before
	// anything is saved.
	Syllabus *store.Syllabus `json:"syllabus,omitempty"`
	// Questions counts the questions a PastExam job read.
	Questions int `json:"questions,omitempty"`
}

// jobTokenLimit caps what one job may spend over all its runs, whatever the
// number of parts.
const jobTokenLimit = 5_000_000

// CourseSubject is the queue subject of a course's jobs.
func CourseSubject(courseID int64) string { return "course:" + strconv.FormatInt(courseID, 10) }

// StartJob queues a job of the given kind over materials of the user's course.
func (s *Service) StartJob(ctx context.Context, us *store.UserStore, courseID int64, kind, provider string, materialIDs []int64) (queue.Job, error) {
	if _, ok := Kinds[kind]; !ok {
		return queue.Job{}, problem(http.StatusBadRequest, "unknown_kind", "This kind of job is not available.")
	}
	if _, ok := s.provider(provider); !ok {
		return queue.Job{}, problem(http.StatusBadRequest, "unknown_provider", "This provider is not available.")
	}
	ids := slices.Clone(materialIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 || len(ids) > MaxMaterialsPerJob {
		return queue.Job{}, problem(http.StatusBadRequest, "invalid_materials", "Select between 1 and %d materials.", MaxMaterialsPerJob)
	}
	if _, err := us.Course(ctx, courseID); err != nil {
		return queue.Job{}, storeError(err)
	}
	// The course's own list is the reference: an ID from another course or
	// another user is simply not in it.
	materials, err := us.Materials(ctx, courseID)
	if err != nil {
		return queue.Job{}, err
	}
	tokens := 0
	for _, id := range ids {
		i := slices.IndexFunc(materials, func(m store.Material) bool { return m.ID == id })
		if i < 0 {
			return queue.Job{}, errNotFound
		}
		tokens += materials[i].Tokens
	}
	if tokens > MaxJobTokens {
		return queue.Job{}, problem(http.StatusUnprocessableEntity, "job_too_large", "The selected materials are too long for one job. Select fewer.")
	}
	if _, _, err := us.SealedKey(ctx, provider); errors.Is(err, store.ErrNotFound) {
		return queue.Job{}, problem(http.StatusConflict, "key_missing", "No API key is stored for this provider.")
	} else if err != nil {
		return queue.Job{}, err
	}
	job, err := s.Queue.ForUser(us.UserID()).Enqueue(ctx, kind, CourseSubject(courseID), JobInput{CourseID: courseID, MaterialIDs: ids, Provider: provider})
	if errors.Is(err, queue.ErrTooMany) {
		return queue.Job{}, problem(http.StatusTooManyRequests, "too_many_jobs", "Too many jobs are waiting. Wait for one to finish.")
	}
	return job, err
}

// Handlers returns the queue handler of every job kind.
func (s *Service) Handlers() map[string]queue.Handler {
	handlers := map[string]queue.Handler{Syllabus.Name: s.runSyllabus}
	for name := range Kinds {
		handlers[name] = s.run
	}
	handlers[LectureNote.Name] = s.runLectureNote
	handlers[TranscriptMap.Name] = s.runTranscriptMap
	s.lmsHandlers(handlers)
	handlers[InboxSort.Name] = s.runInboxSort
	handlers[PastExam.Name] = s.runPastExam
	handlers[PastPredict.Name] = s.runPastPredict
	for name, h := range handlers {
		handlers[name] = s.watchKey(s.startsWaiting(h))
	}
	return handlers
}

// jobModel is what the runs of a job go to: a provider built with the owner's
// key, or a local CLI that takes each run whole.
type jobModel struct {
	info     providers.Info
	model    string
	provider llm.Provider
	delegate agent.Delegate
}

// input sends a run to the job's model, which may write as much in one answer
// as the model allows: what a run is given is sized by the answer it is
// expected to take, and the limit is only for an answer that runs away.
func (m jobModel) input(in agent.Input) agent.Input {
	in.Provider, in.Model, in.Delegate = m.provider, m.model, m.delegate
	in.Kind.Limits.MaxOutputTokens = m.maxOutput()
	return in
}

// maxOutput is the most a model call of the job may write.
func (m jobModel) maxOutput() int { return m.info.MaxOutput(m.model) }

// jobModel opens the owner's key for the provider called name and builds the
// provider with it. A local CLI has no key: its row only says the owner turned
// it on, and which model to ask for. what names the work in the log.
func (s *Service) jobModel(ctx context.Context, us *store.UserStore, what string, name string) (jobModel, error) {
	unknown := &queue.Failure{Code: "unknown_provider", Message: "This provider is not available."}
	info, ok := s.provider(name)
	if ok && info.Local {
		model, _, err := us.SealedKey(ctx, name)
		if errors.Is(err, store.ErrNotFound) {
			return jobModel{}, &queue.Failure{Code: "cli_off", Message: "This local CLI is not turned on."}
		}
		if err != nil {
			return jobModel{}, err
		}
		if s.Delegate == nil {
			return jobModel{}, unknown
		}
		return jobModel{info: info, model: model, delegate: s.Delegate(name, model)}, nil
	}
	key, err := s.openKey(ctx, us, name)
	if errors.Is(err, errNoKey) {
		return jobModel{}, &queue.Failure{Code: "key_missing", Message: "No API key is stored for this provider."}
	}
	if err != nil {
		// A key sealed under another master key. Logged without the key or its row.
		log.Printf("study: %s: stored key cannot be opened", what)
		return jobModel{}, &queue.Failure{Code: "key_unreadable", Message: "The stored API key cannot be read. Save it again."}
	}
	provider, err := s.build(name, key)
	if err != nil {
		return jobModel{}, unknown
	}
	return jobModel{info: info, model: key.model, provider: provider}, nil
}

// AgentModel returns what sends a run to the provider called name with the
// user's key, or to the user's local CLI of that name, for work the desktop
// app runs outside the queue (learning how to read a school's LMS).
func (s *Service) AgentModel(ctx context.Context, us *store.UserStore, name string) (func(agent.Input) agent.Input, error) {
	return s.modelNow(ctx, us, "lms", name)
}

// modelNow is what sends a run to the provider called name for work done
// while the student waits, with the reasons it cannot as problems; what
// names the work in the log.
func (s *Service) modelNow(ctx context.Context, us *store.UserStore, what, name string) (func(agent.Input) agent.Input, error) {
	m, err := s.jobModel(ctx, us, what, name)
	var f *queue.Failure
	if errors.As(err, &f) {
		return nil, problem(http.StatusConflict, f.Code, "%s", f.Message)
	}
	if err != nil {
		return nil, err
	}
	return m.input, nil
}

// run executes one job: load the materials under the owner's scope, split
// them to fit the model, run the kind on each part, merge.
func (s *Service) run(ctx context.Context, job queue.Job) (json.RawMessage, error) {
	kind, ok := Kinds[job.Kind]
	if !ok {
		return nil, fmt.Errorf("study: no kind %q", job.Kind)
	}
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
	materials, err := us.MaterialTexts(ctx, in.CourseID, in.MaterialIDs)
	if errors.Is(err, store.ErrNotFound) {
		return nil, &queue.Failure{Code: "material_missing", Message: "A selected material no longer exists."}
	}
	if err != nil {
		return nil, err
	}
	m, err := s.jobModel(ctx, us, fmt.Sprintf("job %d", job.ID), in.Provider)
	if err != nil {
		return nil, err
	}

	budget := partBudget(m.info.ContextWindow(m.model), m.maxOutput())
	if budget < 2_000 {
		return nil, &queue.Failure{Code: "context_overflow", Message: "The content does not fit the model's context window."}
	}
	parts := Plan(materials, budget)
	out := JobOutput{Provider: in.Provider, Model: m.model}
	spend := func(res *agent.Result) {
		if res != nil {
			out.InputTokens += res.Usage.InputTokens
			out.OutputTokens += res.Usage.OutputTokens
		}
	}
	// left bounds the next run by what the job as a whole may still spend.
	left := func() agent.Kind {
		k := kind
		k.Limits.MaxTokens = min(k.Limits.MaxTokens, jobTokenLimit-out.InputTokens-out.OutputTokens)
		return k
	}
	heading, _ := json.Marshal(map[string]any{"course": course.Name, "job": kind.Name})

	// A part whose notes do not fit one answer is read again as two smaller
	// parts, in its place; the merge takes them like any other.
	results := make([]agent.Part, 0, len(parts))
	for len(parts) > 0 {
		part := parts[0]
		k := left()
		if k.Limits.MaxTokens <= 0 {
			return nil, failure(job, &agent.StopError{Reason: agent.ReasonTokens})
		}
		i, n := len(results), len(results)+len(parts)
		task := fmt.Sprintf("%s\nThis run covers part %d of %d.", heading, i+1, n)
		tools := partTools(part, i, n)
		if m.delegate != nil {
			// A local CLI cannot call these tools: it gets what they hold.
			task += "\n\n" + toolOutputs(ctx, tools, part)
			tools = nil
		}
		res, err := agent.Run(ctx, m.input(agent.Input{Kind: k, Toolbox: tools, Task: task}))
		spend(res)
		if agent.TooLong(err) {
			if halves := halve(part); len(halves) > 1 {
				parts = append(halves, parts[1:]...)
				continue
			}
		}
		if err != nil {
			return nil, failure(job, err)
		}
		results = append(results, agent.Part{Label: fmt.Sprintf("part %d of %d: %s", i+1, n, part.Label()), Value: res.Value})
		parts = parts[1:]
	}
	out.Parts = len(results)
	final := results[0].Value
	if len(results) > 1 {
		k := left()
		if k.Limits.MaxTokens <= 0 {
			return nil, failure(job, &agent.StopError{Reason: agent.ReasonTokens})
		}
		// A merge call holds the partial results once and reads no tools, so it
		// may use the window up to the same safety margin without the part cap.
		mergeBudget := (m.info.ContextWindow(m.model) - m.maxOutput() - overheadTokens) / 2
		res, err := agent.Merge(ctx, m.input(agent.Input{Kind: k, Task: string(heading)}), results, mergeBudget)
		spend(res)
		if err != nil {
			return nil, failure(job, err)
		}
		final = res.Value
	}
	if err := json.Unmarshal(final, &out); err != nil {
		return nil, fmt.Errorf("study: job result: %w", err)
	}
	return json.Marshal(out)
}

// failure turns the error of a run into what the queue stores. Cancellation
// and deadline pass through for the queue to name. Everything else becomes a
// fixed sentence; the error itself goes to the log, and it is safe there
// because llm.Error carries no upstream text and no credential.
func failure(job queue.Job, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	code, message := agent.Describe(err)
	if code == "internal" {
		return err
	}
	var provider *llm.Error
	if errors.As(err, &provider) {
		log.Printf("study: job %d: provider call failed: %v", job.ID, err)
	}
	return &queue.Failure{Code: code, Message: message}
}
