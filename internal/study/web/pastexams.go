package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"harness/internal/queue"
	"harness/internal/study"
	"harness/internal/study/store"
)

// Past exams of a course ("기출문제"): uploading them, reading their
// questions with the student's key, checking and correcting the questions,
// and answering them. See study/pastexam.go.

func (s *Server) pastExamRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/courses/{id}/past-exams", s.authed(s.listPastExams))
	mux.HandleFunc("POST /api/courses/{id}/past-exams", s.authed(s.uploadPastExam))
	mux.HandleFunc("POST /api/courses/{id}/past-exams/text", s.authed(s.pastePastExam))
	mux.HandleFunc("POST /api/courses/{id}/past-predict", s.authed(s.predictPastExam))
	mux.HandleFunc("GET /api/courses/{id}/past-wrong", s.authed(s.listPastWrong))
	mux.HandleFunc("POST /api/courses/{id}/past-runs", s.authed(s.startPastRun))
	mux.HandleFunc("GET /api/past-runs/{id}", s.authed(s.getPastRun))

	mux.HandleFunc("GET /api/past-exams/{id}", s.authed(s.getPastExam))
	mux.HandleFunc("PATCH /api/past-exams/{id}", s.authed(s.updatePastExam))
	mux.HandleFunc("DELETE /api/past-exams/{id}", s.authed(s.deletePastExam))
	mux.HandleFunc("POST /api/past-exams/{id}/files", s.authed(s.addPastExamPicture))
	mux.HandleFunc("GET /api/past-exams/{id}/files/{file}", s.authed(s.pastExamFile))
	mux.HandleFunc("POST /api/past-exams/{id}/extract", s.authed(s.extractPastExam))
	mux.HandleFunc("DELETE /api/past-exams/{id}/extract", s.authed(s.stopPastExtract))
	mux.HandleFunc("POST /api/past-exams/{id}/questions", s.authed(s.addPastQuestion))

	mux.HandleFunc("GET /api/past-questions/{id}", s.authed(s.getPastQuestion))
	mux.HandleFunc("PUT /api/past-questions/{id}", s.authed(s.updatePastQuestion))
	mux.HandleFunc("DELETE /api/past-questions/{id}", s.authed(s.deletePastQuestion))
	mux.HandleFunc("GET /api/past-questions/{id}/refs", s.authed(s.pastQuestionRefs))
	mux.HandleFunc("POST /api/past-questions/{id}/attempts", s.authed(s.answerPastQuestion))
	mux.HandleFunc("PATCH /api/past-attempts/{id}", s.authed(s.remarkPastAttempt))
	mux.HandleFunc("POST /api/past-attempts/{id}/appeals", s.authed(s.appealPastAttempt))
}

type pastFileView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"` // pdf, image or text
	MediaType string `json:"media_type,omitempty"`
	Pages     int    `json:"pages"`
	Size      int64  `json:"size"`
}

// pastJobView is the job that reads, or last read, the questions of a set.
type pastJobView struct {
	ID     int64     `json:"id"`
	Status string    `json:"status"`
	Error  *jobError `json:"error,omitempty"`
	// QuestionID is the question it reads again alone; 0: the whole set.
	QuestionID int64 `json:"question_id"`
	// What a finished one found and took: for the student to see the cost.
	Questions    int    `json:"questions"`
	Model        string `json:"model,omitempty"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
}

type pastExamView struct {
	ID       int64  `json:"id"`
	CourseID int64  `json:"course_id"`
	Name     string `json:"name"`
	// Label is how the set is called beside its questions: "2023 2학기 중간".
	Label     string         `json:"label"`
	Year      int            `json:"year"`
	Term      string         `json:"term"`
	Kind      string         `json:"kind"`
	Origin    string         `json:"origin"`
	Credit    string         `json:"credit"`
	CreatedAt int64          `json:"created_at"`
	Files     []pastFileView `json:"files"`
	// Pictures: the set can only be read by a model that reads pictures.
	Pictures bool `json:"pictures"`
	// Waiting is its place in the student's line of sets whose questions are
	// to be read, 1 for the next; 0 when it does not wait. WaitQuestion is
	// the question it waits to read again alone (0: the whole set).
	Waiting      int   `json:"waiting"`
	WaitQuestion int64 `json:"wait_question"`
	// Questions counts its questions; Answered, Correct and Wrong those by
	// the last answer the student gave to each.
	Questions int          `json:"questions"`
	Answered  int          `json:"answered"`
	Correct   int          `json:"correct"`
	Wrong     int          `json:"wrong"`
	Job       *pastJobView `json:"job"`
	// Plan is what the student asked of a generated set (study.PredictPlan);
	// absent for one uploaded or pasted.
	Plan json.RawMessage `json:"plan,omitempty"`
}

func viewPastExam(e store.PastExam) pastExamView {
	v := pastExamView{ID: e.ID, CourseID: e.CourseID, Name: e.Name, Label: study.PastLabel(e), Year: e.Year, Term: e.Term, Kind: e.Kind,
		Origin: e.Origin, Credit: e.Credit, CreatedAt: e.CreatedAt, Files: make([]pastFileView, len(e.Files)), Questions: e.Questions,
		Pictures: study.PastNeedsPictures(e), Waiting: e.Waiting, WaitQuestion: e.WaitQuestion}
	if e.Plan != "" && json.Valid([]byte(e.Plan)) {
		v.Plan = json.RawMessage(e.Plan)
	}
	for i, f := range e.Files {
		v.Files[i] = pastFileView{f.ID, f.Name, f.Kind, f.MediaType, f.Pages, f.Size}
	}
	return v
}

// viewPastJob reads the job of a set as the page shows it; nil when the set
// was never read or the job is gone.
func viewPastJob(ctx context.Context, q *queue.UserQueue, jobID int64) (*pastJobView, error) {
	if jobID == 0 {
		return nil, nil
	}
	job, err := q.Get(ctx, jobID)
	if errors.Is(err, queue.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := &pastJobView{ID: job.ID, Status: string(job.Status)}
	var in study.JobInput
	if json.Unmarshal(job.Payload, &in) == nil {
		v.QuestionID = in.QuestionID
	}
	if job.Status == queue.Failed {
		v.Error = &jobError{job.ErrorCode, job.ErrorMessage}
	}
	if job.Status == queue.Done {
		var out study.JobOutput
		_ = json.Unmarshal(job.Result, &out)
		v.Questions, v.Model, v.InputTokens, v.OutputTokens = out.Questions, out.Model, out.InputTokens, out.OutputTokens
	}
	return v, nil
}

type pastRegionView = store.PastRegion

// pastQuestionView is a question. Answer, Explanation and EstAnswer are left
// out while Revealed is false: in a sitting, before the student answered it.
type pastQuestionView struct {
	ID       int64            `json:"id"`
	ExamID   int64            `json:"exam_id"`
	Position int              `json:"position"`
	Number   string           `json:"number"`
	Kind     string           `json:"kind"`
	Topic    string           `json:"topic"`
	Points   float64          `json:"points"`
	Body     string           `json:"body"`
	Choices  []string         `json:"choices"`
	Regions  []pastRegionView `json:"regions"`
	Figures  []pastRegionView `json:"figures"`
	LineFrom int              `json:"line_from"`
	LineTo   int              `json:"line_to"`
	// Refs are the pages of the course's materials a written question is
	// based on, Similar the past questions it is most like.
	Refs    []chatRefView       `json:"refs"`
	Similar []store.PastSimilar `json:"similar"`
	Edited  bool                `json:"edited"`
	// HasAnswer: the exam gives an answer. Instant: an answer to it is marked
	// at once by comparing, without a model.
	HasAnswer   bool   `json:"has_answer"`
	Instant     bool   `json:"instant"`
	Revealed    bool   `json:"revealed"`
	Answer      string `json:"answer"`
	Explanation string `json:"explanation"`
	EstAnswer   string `json:"est_answer"`
}

func viewPastQuestion(q store.PastQuestion, reveal bool) pastQuestionView {
	v := pastQuestionView{ID: q.ID, ExamID: q.ExamID, Position: q.Position, Number: q.Number, Kind: q.Kind, Topic: q.Topic, Points: q.Points,
		Body: q.Body, Choices: q.Choices, Regions: q.Regions, Figures: q.Figures, LineFrom: q.LineFrom, LineTo: q.LineTo, Edited: q.Edited,
		HasAnswer: strings.TrimSpace(q.Answer) != "", Instant: study.PastInstant(q), Revealed: reveal, Refs: viewChatRefs(q.Refs), Similar: q.Similar}
	if v.Similar == nil {
		v.Similar = []store.PastSimilar{}
	}
	if v.Choices == nil {
		v.Choices = []string{}
	}
	if v.Regions == nil {
		v.Regions = []pastRegionView{}
	}
	if v.Figures == nil {
		v.Figures = []pastRegionView{}
	}
	if reveal {
		v.Answer, v.Explanation, v.EstAnswer = q.Answer, q.Explanation, q.EstAnswer
	}
	return v
}

type pastAttemptView struct {
	ID           int64         `json:"id"`
	RunID        int64         `json:"run_id"`
	QuestionID   int64         `json:"question_id"`
	Answer       string        `json:"answer"`
	Result       string        `json:"result"`
	Score        int           `json:"score"`
	GradedBy     string        `json:"graded_by"`
	Estimated    bool          `json:"estimated"`
	Feedback     string        `json:"feedback"`
	ModelAnswer  string        `json:"model_answer"`
	Refs         []chatRefView `json:"refs"`
	Provider     string        `json:"provider,omitempty"`
	Model        string        `json:"model,omitempty"`
	InputTokens  int           `json:"input_tokens"`
	OutputTokens int           `json:"output_tokens"`
	CreatedAt    int64         `json:"created_at"`
	// Appeals are the student's appeals of its marking, the oldest first.
	Appeals []pastAppealView `json:"appeals"`
	// Solved is how a right answer stands among the answers to its
	// question: first (right at the first try), retry (right on try Tries
	// after ones that were not), appeal (made right by an appeal); "" when
	// it is not right.
	Solved string `json:"solved"`
	Tries  int    `json:"tries"`
}

func viewPastAttempt(a store.PastAttempt) pastAttemptView {
	v := pastAttemptView{a.ID, a.RunID, a.QuestionID, a.Answer, a.Result, a.Score, a.GradedBy, a.Estimated, a.Feedback, a.ModelAnswer,
		viewChatRefs(a.Refs), a.Provider, a.Model, a.InputTokens, a.OutputTokens, a.CreatedAt, make([]pastAppealView, len(a.Appeals)), a.Solved, a.Tries}
	for i, p := range a.Appeals {
		v.Appeals[i] = pastAppealView{p.ID, p.Reason, p.Outcome, p.BeforeResult, p.BeforeScore, p.AfterResult, p.AfterScore, p.Reply,
			p.AnswerBefore, p.AnswerAfter, viewChatRefs(p.Refs), p.Model, p.InputTokens, p.OutputTokens, p.CreatedAt}
	}
	return v
}

type pastAppealView struct {
	ID           int64         `json:"id"`
	Reason       string        `json:"reason"`
	Outcome      string        `json:"outcome"`
	BeforeResult string        `json:"before_result"`
	BeforeScore  int           `json:"before_score"`
	AfterResult  string        `json:"after_result"`
	AfterScore   int           `json:"after_score"`
	Reply        string        `json:"reply"`
	AnswerBefore string        `json:"answer_before"`
	AnswerAfter  string        `json:"answer_after"`
	Refs         []chatRefView `json:"refs"`
	Model        string        `json:"model,omitempty"`
	InputTokens  int           `json:"input_tokens"`
	OutputTokens int           `json:"output_tokens"`
	CreatedAt    int64         `json:"created_at"`
}

type pastRunView struct {
	ID        int64   `json:"id"`
	CourseID  int64   `json:"course_id"`
	Mode      string  `json:"mode"`
	ExamID    int64   `json:"exam_id"`
	Title     string  `json:"title"`
	Questions []int64 `json:"questions"`
	CreatedAt int64   `json:"created_at"`
	Answered  int     `json:"answered"`
	Correct   int     `json:"correct"`
	Partial   int     `json:"partial"`
}

func viewPastRun(r store.PastRun) pastRunView {
	v := pastRunView{r.ID, r.CourseID, r.Mode, r.ExamID, r.Title, r.Questions, r.CreatedAt, r.Answered, r.Correct, r.Partial}
	if v.Questions == nil {
		v.Questions = []int64{}
	}
	return v
}

// listPastExams returns the past exams of a course with how the student
// stands with them: what the exam page shows and polls while one is read.
func (s *Server) listPastExams(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	type overview struct {
		Exams     []pastExamView `json:"exams"`
		Runs      []pastRunView  `json:"runs"`
		Questions int            `json:"questions"`
		Answered  int            `json:"answered"`
		Correct   int            `json:"correct"`
		Wrong     int            `json:"wrong"`
		Topics    []string       `json:"topics"`
		Years     []int          `json:"years"`
	}
	var out overview
	err := s.snapshot(r.Context(), a, func(us *store.UserStore, q *queue.UserQueue) error {
		o, err := s.svc.PastOverviewOf(r.Context(), us, id)
		if err != nil {
			return err
		}
		out = overview{Exams: make([]pastExamView, len(o.Exams)), Runs: make([]pastRunView, len(o.Runs)),
			Questions: o.Questions, Answered: o.Answered, Correct: o.Correct, Wrong: o.Wrong, Topics: o.Topics, Years: o.Years}
		for i, e := range o.Exams {
			v := viewPastExam(e.PastExam)
			v.Answered, v.Correct, v.Wrong = e.Answered, e.Correct, e.Wrong
			if v.Job, err = viewPastJob(r.Context(), q, e.JobID); err != nil {
				return err
			}
			out.Exams[i] = v
		}
		for i, run := range o.Runs {
			out.Runs[i] = viewPastRun(run)
		}
		return nil
	})
	if err != nil {
		fail(w, "list past exams", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// predictPastExam makes a set of expected questions for the coming exam and
// puts it in the student's line, where it is written with their key: at once
// when its turn has come, else later (Waiting), with the page open or not.
func (s *Server) predictPastExam(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Provider    string         `json:"provider"`
		Kind        string         `json:"kind"`
		Weeks       []int          `json:"weeks"`
		MaterialIDs []int64        `json:"material_ids"`
		Count       int            `json:"count"`
		Mix         map[string]int `json:"mix"`
		Difficulty  string         `json:"difficulty"`
		Weak        bool           `json:"weak"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if ok, wait := s.pastLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return
	}
	exam, err := s.svc.PredictPastExam(r.Context(), a.us, id, study.PredictInput{Provider: in.Provider, Kind: in.Kind, Weeks: in.Weeks,
		MaterialIDs: in.MaterialIDs, Count: in.Count, Weights: in.Mix, Difficulty: in.Difficulty, Weak: in.Weak})
	if err != nil {
		fail(w, "start expected questions", err)
		return
	}
	s.writePastExamJob(w, r, a, http.StatusAccepted, exam)
}

// pastMeta reads what the student says of a set from form fields or JSON.
type pastMetaInput struct {
	Name   string `json:"name"`
	Year   int    `json:"year"`
	Term   string `json:"term"`
	Kind   string `json:"kind"`
	Credit string `json:"credit"`
}

func (m pastMetaInput) meta() study.PastMeta {
	return study.PastMeta{Name: m.Name, Year: m.Year, Term: m.Term, Kind: m.Kind, Credit: m.Credit}
}

// pastUploadForm reads a multipart form up to its file: the fields before it
// (name, year, term, kind, credit), then the file part, which the caller
// streams to disk.
func (s *Server) pastUploadForm(w http.ResponseWriter, r *http.Request, a account) (pastMetaInput, *multipart.Part, bool) {
	var meta pastMetaInput
	if ok, wait := s.pastLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return meta, nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, study.MaxUploadBytes+1<<20)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "multipart/form-data" {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file as multipart/form-data.")
		return meta, nil, false
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file as multipart/form-data.")
		return meta, nil, false
	}
	for {
		part, err := reader.NextPart()
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "The form needs a field named file.")
			return meta, nil, false
		}
		name := part.FormName()
		if name == "file" {
			return meta, part, true
		}
		value, err := io.ReadAll(io.LimitReader(part, 1024))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "The form could not be read.")
			return meta, nil, false
		}
		switch name {
		case "name":
			meta.Name = string(value)
		case "term":
			meta.Term = string(value)
		case "kind":
			meta.Kind = string(value)
		case "credit":
			meta.Credit = string(value)
		case "year":
			if meta.Year, err = strconv.Atoi(string(value)); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_request", "year is not a number.")
				return meta, nil, false
			}
		default:
			writeError(w, http.StatusBadRequest, "invalid_request", "Unknown form field.")
			return meta, nil, false
		}
	}
}

// uploadPastExam makes a past exam from one file sent as multipart/form-data:
// the fields name, year, term, kind and credit, then the field "file".
func (s *Server) uploadPastExam(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	meta, part, ok := s.pastUploadForm(w, r, a)
	if !ok {
		return
	}
	exam, err := s.svc.AddPastExam(r.Context(), a.us, id, meta.meta(), part.FileName(), part)
	if err != nil {
		fail(w, "add past exam", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewPastExam(exam))
}

// addPastExamPicture adds a picture of a further page to a past exam of
// pictures.
func (s *Server) addPastExamPicture(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	_, part, ok := s.pastUploadForm(w, r, a)
	if !ok {
		return
	}
	exam, err := s.svc.AddPastExamPicture(r.Context(), a.us, id, part.FileName(), part)
	if err != nil {
		fail(w, "add past exam picture", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewPastExam(exam))
}

// pastePastExam makes a past exam from text typed or pasted in.
func (s *Server) pastePastExam(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		pastMetaInput
		Text string `json:"text"`
	}
	// Four bytes a character at most, and the JSON around them.
	if !readJSONUpTo(w, r, &in, study.MaxPastExamChars*4+64<<10) {
		return
	}
	exam, err := s.svc.PastePastExam(r.Context(), a.us, id, in.meta(), in.Text)
	if err != nil {
		fail(w, "paste past exam", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewPastExam(exam))
}

// getPastExam returns a past exam with its questions, their answers too:
// what the screen that checks the questions shows. Text is the text of a
// text source, whose lines the questions refer to.
func (s *Server) getPastExam(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	out := struct {
		Exam      pastExamView       `json:"exam"`
		Questions []pastQuestionView `json:"questions"`
		Text      string             `json:"text"`
	}{Questions: []pastQuestionView{}}
	err := s.snapshot(r.Context(), a, func(us *store.UserStore, q *queue.UserQueue) error {
		exam, err := us.PastExamSources(r.Context(), id)
		if err != nil {
			return err
		}
		out.Exam = viewPastExam(exam)
		for _, f := range exam.Files {
			if f.Kind == "text" {
				out.Text = f.Text
			}
		}
		if out.Exam.Job, err = viewPastJob(r.Context(), q, exam.JobID); err != nil {
			return err
		}
		questions, err := us.PastQuestions(r.Context(), id)
		if err != nil {
			return err
		}
		out.Exam.Questions = len(questions)
		for _, question := range questions {
			out.Questions = append(out.Questions, viewPastQuestion(question, true))
		}
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read past exam", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) updatePastExam(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in pastMetaInput
	if !readJSON(w, r, &in) {
		return
	}
	exam, err := s.svc.SavePastMeta(r.Context(), a.us, id, in.meta())
	if err != nil {
		fail(w, "save past exam", err)
		return
	}
	writeJSON(w, http.StatusOK, viewPastExam(exam))
}

func (s *Server) deletePastExam(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DeletePastExam(r.Context(), a.us, id); err != nil {
		fail(w, "delete past exam", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pastExamFile sends the PDF or the picture of a past exam to its owner, as
// bytes for the page to draw: never as a document the browser opens, the
// same way as materialFile.
func (s *Server) pastExamFile(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	fileID, ok := pathID(w, r, "file")
	if !ok {
		return
	}
	file, f, err := s.svc.OpenPastFile(r.Context(), a.us, id, fileID)
	if err != nil {
		fail(w, "open past exam file", err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Length", strconv.FormatInt(file.Size, 10))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.CopyN(w, f, file.Size)
}

// extractPastExam puts a past exam in the student's line of sets whose
// questions are to be read: its job starts at once when its turn has come,
// else it waits (Waiting) and the server starts it later.
func (s *Server) extractPastExam(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
		// QuestionID asks for that question of the set alone to be read again.
		QuestionID int64 `json:"question_id"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	exam, err := s.svc.StartPastExtract(r.Context(), a.us, id, in.Provider, in.QuestionID)
	if err != nil {
		fail(w, "start reading a past exam", err)
		return
	}
	s.writePastExamJob(w, r, a, http.StatusAccepted, exam)
}

// stopPastExtract takes a past exam out of the line, or cancels the reading
// of its questions under way.
func (s *Server) stopPastExtract(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	exam, err := s.svc.StopPastExtract(r.Context(), a.us, id)
	if err != nil {
		fail(w, "stop reading a past exam", err)
		return
	}
	s.writePastExamJob(w, r, a, http.StatusOK, exam)
}

// writePastExamJob answers with a past exam and the job that reads, or last
// read, its questions.
func (s *Server) writePastExamJob(w http.ResponseWriter, r *http.Request, a account, status int, exam store.PastExam) {
	v := viewPastExam(exam)
	var err error
	if v.Job, err = viewPastJob(r.Context(), s.svc.Queue.ForUser(a.user.ID), exam.JobID); err != nil {
		fail(w, "read job", err)
		return
	}
	writeJSON(w, status, v)
}

// pastQuestionInput is a question as the student writes or changes it.
type pastQuestionInput struct {
	Number      string           `json:"number"`
	Kind        string           `json:"kind"`
	Topic       string           `json:"topic"`
	Points      float64          `json:"points"`
	Body        string           `json:"body"`
	Choices     []string         `json:"choices"`
	Answer      string           `json:"answer"`
	Explanation string           `json:"explanation"`
	Regions     []pastRegionView `json:"regions"`
	Figures     []pastRegionView `json:"figures"`
	LineFrom    int              `json:"line_from"`
	LineTo      int              `json:"line_to"`
}

func (in pastQuestionInput) question() store.PastQuestion {
	return store.PastQuestion{Number: in.Number, Kind: in.Kind, Topic: in.Topic, Points: in.Points, Body: in.Body, Choices: in.Choices,
		Answer: in.Answer, Explanation: in.Explanation, Regions: in.Regions, Figures: in.Figures, LineFrom: in.LineFrom, LineTo: in.LineTo}
}

func (s *Server) addPastQuestion(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in pastQuestionInput
	if !readJSONUpTo(w, r, &in, 512<<10) {
		return
	}
	q, err := s.svc.AddPastQuestion(r.Context(), a.us, id, in.question())
	if err != nil {
		fail(w, "add past question", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewPastQuestion(q, true))
}

// getPastQuestion returns a question with its answer.
func (s *Server) getPastQuestion(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q, _, err := a.us.PastQuestion(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read past question", err)
		return
	}
	writeJSON(w, http.StatusOK, viewPastQuestion(q, true))
}

func (s *Server) updatePastQuestion(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in pastQuestionInput
	if !readJSONUpTo(w, r, &in, 512<<10) {
		return
	}
	q := in.question()
	q.ID = id
	out, err := s.svc.UpdatePastQuestion(r.Context(), a.us, q)
	if err != nil {
		fail(w, "save past question", err)
		return
	}
	writeJSON(w, http.StatusOK, viewPastQuestion(out, true))
}

func (s *Server) deletePastQuestion(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DeletePastQuestion(r.Context(), a.us, id); err != nil {
		fail(w, "delete past question", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pastQuestionRefs names the pages of the course's materials a question is
// about, for the page to offer beside it.
func (s *Server) pastQuestionRefs(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	refs, err := s.svc.PastRefs(r.Context(), a.us, id)
	if err != nil {
		fail(w, "find pages for a past question", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Refs []chatRefView `json:"refs"`
	}{viewChatRefs(refs)})
}

func (s *Server) startPastRun(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Mode    string   `json:"mode"`
		ExamID  int64    `json:"exam_id"`
		ExamIDs []int64  `json:"exam_ids"`
		Years   []int    `json:"years"`
		Kinds   []string `json:"kinds"`
		Topics  []string `json:"topics"`
		Types   []string `json:"types"`
		Limit   int      `json:"limit"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	run, err := s.svc.StartPastRun(r.Context(), a.us, id, study.PastRunInput{Mode: in.Mode, ExamID: in.ExamID, ExamIDs: in.ExamIDs,
		Years: in.Years, Kinds: in.Kinds, Topics: in.Topics, Types: in.Types, Limit: in.Limit})
	if err != nil {
		fail(w, "start past run", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewPastRun(run))
}

// pastSolveQuestion is a question in a sitting, with the set it is of.
type pastSolveQuestion struct {
	pastQuestionView
	ExamLabel string `json:"exam_label"`
	ExamName  string `json:"exam_name"`
	// ExamOrigin is how its set came: upload, paste or generated ("예상").
	ExamOrigin string `json:"exam_origin"`
	// Files are the sources of its set, for the page to draw its areas from.
	Files []pastFileView `json:"files"`
	// Lines are its lines of a text source, as they are in it.
	Lines string `json:"lines"`
}

// getPastRun returns a sitting: its questions in order, without the answer
// of those not answered in it yet, and the answers given in it.
func (s *Server) getPastRun(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	sitting, err := s.svc.PastRunOf(r.Context(), a.us, id)
	if err != nil {
		fail(w, "read past run", err)
		return
	}
	out := struct {
		Run       pastRunView         `json:"run"`
		Questions []pastSolveQuestion `json:"questions"`
		Attempts  []pastAttemptView   `json:"attempts"`
	}{Run: viewPastRun(sitting.Run), Questions: []pastSolveQuestion{}, Attempts: make([]pastAttemptView, len(sitting.Attempts))}
	answered := map[int64]bool{}
	for i, at := range sitting.Attempts {
		out.Attempts[i] = viewPastAttempt(at)
		answered[at.QuestionID] = true
	}
	sources := map[int64]store.PastExam{}
	for _, st := range sitting.Questions {
		exam, ok := sources[st.Exam.ID]
		if !ok {
			if exam, err = a.us.PastExamSources(r.Context(), st.Exam.ID); err != nil {
				fail(w, "read past exam", err)
				return
			}
			sources[st.Exam.ID] = exam
		}
		out.Questions = append(out.Questions, solveQuestion(st.PastQuestion, exam, answered[st.ID]))
	}
	writeJSON(w, http.StatusOK, out)
}

func solveQuestion(q store.PastQuestion, exam store.PastExam, reveal bool) pastSolveQuestion {
	v := pastSolveQuestion{pastQuestionView: viewPastQuestion(q, reveal), ExamLabel: study.PastLabel(exam), ExamName: exam.Name, ExamOrigin: exam.Origin,
		Files: []pastFileView{}}
	for _, f := range exam.Files {
		v.Files = append(v.Files, pastFileView{f.ID, f.Name, f.Kind, f.MediaType, f.Pages, f.Size})
		if f.Kind == "text" && q.LineFrom > 0 {
			lines := strings.Split(f.Text, "\n")
			if q.LineFrom <= len(lines) {
				v.Lines = strings.Join(lines[q.LineFrom-1:min(q.LineTo, len(lines))], "\n")
			}
		}
	}
	return v
}

// answerPastQuestion keeps an answer to a question, marked: at once where it
// can be compared, else by a model with the student's key, which is a model
// call and counted like a chat question.
func (s *Server) answerPastQuestion(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		RunID    int64  `json:"run_id"`
		Answer   string `json:"answer"`
		Provider string `json:"provider"`
		Model    bool   `json:"model"`
	}
	if !readJSONUpTo(w, r, &in, 128<<10) {
		return
	}
	// Marking by a model is a model call on the student's key, counted with
	// the chat's questions; marking by comparing is not.
	attempt, q, err := s.svc.AnswerPast(r.Context(), a.us, id, study.PastAnswerInput{RunID: in.RunID, Answer: in.Answer, Provider: in.Provider,
		Model: in.Model, Allow: s.modelCallAllowed(w, a)})
	if err != nil {
		fail(w, "answer past question", err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Attempt  pastAttemptView  `json:"attempt"`
		Question pastQuestionView `json:"question"`
	}{viewPastAttempt(attempt), viewPastQuestion(q, true)})
}

// appealPastAttempt has a model look again at how an answer was marked, at
// the student's appeal: a model call, counted like a chat question.
func (s *Server) appealPastAttempt(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Reason   string `json:"reason"`
		Provider string `json:"provider"`
	}
	if !readJSONUpTo(w, r, &in, 64<<10) {
		return
	}
	attempt, q, err := s.svc.AppealPast(r.Context(), a.us, id, study.PastAppealInput{Reason: in.Reason, Provider: in.Provider, Allow: s.modelCallAllowed(w, a)})
	if err != nil {
		fail(w, "appeal past attempt", err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Attempt  pastAttemptView  `json:"attempt"`
		Question pastQuestionView `json:"question"`
	}{viewPastAttempt(attempt), viewPastQuestion(q, true)})
}

// modelCallAllowed is asked before a model marks a past exam answer: such a
// call on the student's key is counted with the chat's questions.
func (s *Server) modelCallAllowed(w http.ResponseWriter, a account) func() error {
	return func() error {
		if ok, wait := s.chatLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			return &study.Problem{Status: http.StatusTooManyRequests, Code: "rate_limited", Message: "Too many requests. Try again later."}
		}
		return nil
	}
}

func (s *Server) remarkPastAttempt(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Result string `json:"result"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	attempt, err := s.svc.RemarkPast(r.Context(), a.us, id, in.Result)
	if err != nil {
		fail(w, "remark past attempt", err)
		return
	}
	writeJSON(w, http.StatusOK, viewPastAttempt(attempt))
}

// listPastWrong returns the questions of a course last answered wrong or
// partly right (items), and those last answered right only after that
// (retried), each with that answer and its set.
func (s *Server) listPastWrong(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	wrong, retried, err := s.svc.PastWrongOf(r.Context(), a.us, id)
	if err != nil {
		fail(w, "list wrong past questions", err)
		return
	}
	type item struct {
		Question pastSolveQuestion `json:"question"`
		Attempt  pastAttemptView   `json:"attempt"`
	}
	sources := map[int64]store.PastExam{}
	items := func(list []study.PastWrong) ([]item, error) {
		out := []item{}
		for _, x := range list {
			exam, ok := sources[x.Exam.ID]
			if !ok {
				var err error
				if exam, err = a.us.PastExamSources(r.Context(), x.Exam.ID); err != nil {
					return nil, fmt.Errorf("read past exam %d: %w", x.Exam.ID, err)
				}
				sources[x.Exam.ID] = exam
			}
			out = append(out, item{solveQuestion(x.PastQuestion, exam, true), viewPastAttempt(x.Attempt)})
		}
		return out, nil
	}
	var out struct {
		Items   []item `json:"items"`
		Retried []item `json:"retried"`
	}
	if out.Items, err = items(wrong); err == nil {
		out.Retried, err = items(retried)
	}
	if err != nil {
		fail(w, "list wrong past questions", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
