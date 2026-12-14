package web

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/agent"
	"harness/internal/extract/pdftest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
)

// pastModel plays the model of the past exams: it reads an exam's questions
// and marks answers with scripted results, and keeps every request. Anything
// else it is asked (a summary job) goes to the summary reader.
type pastModel struct {
	mu       sync.Mutex
	requests []llm.Request
	// read answers a run that reads a past exam, from its task; grade one
	// that marks an answer.
	read  func(task string) any
	grade func(task string) any
	// memory answers the AI keeping the memory: the changes it submits (none
	// when nil).
	memory func(task string) []map[string]any
	// predict answers a run that writes expected questions.
	predict func(task string) any
	// appeal answers a run that looks again at an appealed marking.
	appeal func(task string) any
	other  reader
}

func (m *pastModel) provider(name, key string) (llm.Provider, error) {
	fallback, _ := m.other.provider(name, key)
	return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
		var result any
		switch {
		case strings.Contains(req.System, "take the questions out of a past exam"):
			result = m.read(req.Messages[0].Text)
		case strings.Contains(req.System, "You mark a university student's answer"):
			result = m.grade(req.Messages[0].Text)
		case strings.HasPrefix(req.System, "You keep the memory"):
			changes := []map[string]any{}
			if m.memory != nil {
				changes = m.memory(req.Messages[0].Text)
			}
			result = map[string]any{"changes": changes}
		case strings.Contains(req.System, "You write practice questions"):
			result = m.predict(req.Messages[0].Text)
		case strings.HasPrefix(req.System, "You look again at how"):
			result = m.appeal(req.Messages[0].Text)
		default:
			return fallback.Complete(ctx, req)
		}
		m.mu.Lock()
		m.requests = append(m.requests, req)
		m.mu.Unlock()
		return fake.Reply("", fake.Call("s", agent.SubmitTool, result)), nil
	}), nil
}

func (m *pastModel) calls() []llm.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]llm.Request(nil), m.requests...)
}

// found is what a scripted reading submits.
type found struct {
	Questions []foundQuestion `json:"questions"`
	Answers   []foundAnswer   `json:"answers,omitempty"`
}

type foundQuestion struct {
	Number      string   `json:"number"`
	Kind        string   `json:"kind"`
	Topic       string   `json:"topic,omitempty"`
	Points      float64  `json:"points,omitempty"`
	Body        string   `json:"body"`
	Choices     []string `json:"choices,omitempty"`
	Answer      string   `json:"answer,omitempty"`
	Explanation string   `json:"explanation,omitempty"`
	FromLine    int      `json:"from_line"`
	ToLine      int      `json:"to_line"`
	Page        int      `json:"page,omitempty"`
	Box         []int    `json:"box,omitempty"`
}

type foundAnswer struct {
	Number string `json:"number"`
	Answer string `json:"answer"`
}

type graded struct {
	Result      string `json:"result"`
	Score       int    `json:"score"`
	Feedback    string `json:"feedback"`
	ModelAnswer string `json:"model_answer"`
}

type pastOverviewBody struct {
	Exams     []pastExamView `json:"exams"`
	Runs      []pastRunView  `json:"runs"`
	Questions int            `json:"questions"`
	Answered  int            `json:"answered"`
	Correct   int            `json:"correct"`
	Wrong     int            `json:"wrong"`
	Topics    []string       `json:"topics"`
	Years     []int          `json:"years"`
}

type pastExamBody struct {
	Exam      pastExamView       `json:"exam"`
	Questions []pastQuestionView `json:"questions"`
	Text      string             `json:"text"`
}

type pastRunBody struct {
	Run       pastRunView         `json:"run"`
	Questions []pastSolveQuestion `json:"questions"`
	Attempts  []pastAttemptView   `json:"attempts"`
}

type pastAnswerBody struct {
	Attempt  pastAttemptView  `json:"attempt"`
	Question pastQuestionView `json:"question"`
}

// pastForm sends a file of a past exam as the page does: the fields, then
// the file.
func (c *client) pastForm(path string, fields map[string]string, filename string, data []byte) *httptest.ResponseRecorder {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, name := range []string{"name", "year", "term", "kind", "credit"} {
		if v, ok := fields[name]; ok {
			_ = form.WriteField(name, v)
		}
	}
	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		c.e.t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = form.Close()
	return c.send(http.MethodPost, path, form.FormDataContentType(), &body)
}

func (c *client) pastUpload(courseID int64, fields map[string]string, filename string, data []byte) *httptest.ResponseRecorder {
	return c.pastForm(fmt.Sprintf("/api/courses/%d/past-exams", courseID), fields, filename, data)
}

func (c *client) pastPaste(courseID int64, body map[string]any) pastExamView {
	c.e.t.Helper()
	return expect[pastExamView](c.e.t, c.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-exams/text", courseID), body), http.StatusCreated)
}

// pastRead starts reading an exam's questions and waits for the job.
func (c *client) pastRead(examID int64, provider string) pastExamBody {
	c.e.t.Helper()
	started := expect[pastExamView](c.e.t, c.do(http.MethodPost, fmt.Sprintf("/api/past-exams/%d/extract", examID), map[string]string{"provider": provider}), http.StatusAccepted)
	if started.Job == nil {
		c.e.t.Fatalf("no job: %+v", started)
	}
	if job := c.await(started.Job.ID); job.Status != "done" {
		c.e.t.Fatalf("reading the exam: %+v", job)
	}
	return c.pastExam(examID)
}

func (c *client) pastExam(examID int64) pastExamBody {
	c.e.t.Helper()
	return expect[pastExamBody](c.e.t, c.do(http.MethodGet, fmt.Sprintf("/api/past-exams/%d", examID), nil), http.StatusOK)
}

func (c *client) pastOverview(courseID int64) pastOverviewBody {
	c.e.t.Helper()
	return expect[pastOverviewBody](c.e.t, c.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/past-exams", courseID), nil), http.StatusOK)
}

func (c *client) pastRun(courseID int64, body map[string]any) pastRunView {
	c.e.t.Helper()
	return expect[pastRunView](c.e.t, c.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-runs", courseID), body), http.StatusCreated)
}

func (c *client) pastAnswer(questionID int64, body map[string]any) *httptest.ResponseRecorder {
	return c.do(http.MethodPost, fmt.Sprintf("/api/past-questions/%d/attempts", questionID), body)
}

func close2(a, b float64) bool { return math.Abs(a-b) < 0.02 }

// The exam of the test: a title, a question about a program with a figure
// under it, a true-or-false question, and an answer key at the foot. Lines
// (as the reader numbers them): 1 the title, 2 and 3 the first question, 4
// the second, 5 the key.
func examPDF() []byte {
	rgb := bytes.Repeat([]byte{30, 30, 200}, 40*40)
	return pdftest.Pages(pdftest.Page{
		Content: "BT /F1 12 Tf 72 720 Td (Midterm 2023) Tj ET " +
			"BT /F1 12 Tf 72 680 Td (1. What does this print?) Tj 0 -14 Td (int main\\(\\) { return 0; }) Tj ET " +
			"q 100 0 0 60 72 560 cm /Im1 Do Q " +
			"BT /F1 12 Tf 72 500 Td (2. True or false: a process is a program in execution.) Tj ET " +
			"BT /F1 12 Tf 72 440 Td (Answer key: 2 O) Tj ET",
		Images: map[string]string{"Im1": pdftest.FlateImage(40, 40, rgb)},
	})
}

var examFound = found{
	Questions: []foundQuestion{
		{Number: "1", Kind: "code_output", Topic: "Processes", Points: 3, Body: "What does this print?\n\n```c\nint main() { return 0; }\n```\n\n⟦그림 1⟧", FromLine: 2, ToLine: 4},
		{Number: "2", Kind: "ox", Topic: "Processes", Body: "True or false: a process is a program in execution.", FromLine: 5, ToLine: 5},
		// The title is not a question, and one that starts nowhere is dropped.
		{Number: "9", Kind: "short", Body: "Invented.", FromLine: 0, ToLine: 0},
	},
	Answers: []foundAnswer{{Number: "2", Answer: "O"}},
}

// pastEnv is Alice with a course and a model that reads examPDF.
type pastEnv struct {
	*env
	alice  *client
	model  *pastModel
	course int64
}

func newPastEnv(t *testing.T) *pastEnv {
	t.Helper()
	model := &pastModel{
		read: func(string) any { return examFound },
		grade: func(string) any {
			return graded{"partial", 50, "The program prints nothing: main only returns.", "(no output)"}
		},
	}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	p := &pastEnv{env: e, alice: e.signIn("alice@example.com"), model: model}
	p.course = p.alice.course("Operating Systems")
	p.alice.key("anthropic", testKey("alice")) // reads pictures
	p.alice.key("deepseek", testKey("alice"))  // text only
	return p
}

// A past exam is uploaded with its year, semester and kind; its questions
// are read only when the student asks, each with the area of the page it
// stands on, the figure under its last line included, and the answer the
// exam gives apart from it.
func TestPastExamUploadAndReadingOfItsQuestions(t *testing.T) {
	p := newPastEnv(t)
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2023", "term": "2", "kind": "midterm", "credit": "에타"},
		"[2023 Fall] OS_midterm.pdf", examPDF()), http.StatusCreated)
	if exam.Name != "[2023 Fall] OS_midterm" || exam.Label != "2023 2학기 중간" || exam.Credit != "에타" || exam.Origin != "upload" ||
		len(exam.Files) != 1 || exam.Files[0].Kind != "pdf" || exam.Files[0].Pages != 1 || exam.Pictures || exam.Job != nil {
		t.Fatalf("uploaded: %+v", exam)
	}
	if calls := p.model.calls(); len(calls) != 0 {
		t.Fatalf("a model was asked at upload: %d calls", len(calls))
	}

	read := p.alice.pastRead(exam.ID, "deepseek")
	if read.Exam.Job == nil || read.Exam.Job.Status != "done" || read.Exam.Job.Questions != 2 || read.Exam.Job.InputTokens == 0 || len(read.Questions) != 2 {
		t.Fatalf("read: %+v", read)
	}
	calls := p.model.calls()
	if len(calls) != 1 {
		t.Fatalf("%d model calls", len(calls))
	}
	task := calls[0].Messages[0].Text
	// The picture under the first question is a figure where it stands, which
	// a model that reads no pictures is told it cannot see.
	for _, want := range []string{"=== page 1 ===", "L1: Midterm 2023", "L2: 1. What does this print?", "L3: int main() { return 0; }",
		"L4: ⟦그림 1⟧ (a picture you cannot see)", "L6: Answer key: 2 O", `"exam":"2023 2학기 중간"`} {
		if !strings.Contains(task, want) {
			t.Errorf("the task lacks %q:\n%s", want, task)
		}
	}
	if len(calls[0].Messages[0].Images) != 0 {
		t.Errorf("a model that reads no pictures got %d", len(calls[0].Messages[0].Images))
	}
	first, second := read.Questions[0], read.Questions[1]
	if first.Number != "1" || first.Kind != "code_output" || first.Points != 3 || first.HasAnswer || first.Instant || first.Answer != "" ||
		!strings.Contains(first.Body, "```c\nint main() { return 0; }\n```\n\n⟦그림 1⟧") {
		t.Errorf("first question: %+v", first)
	}
	// Its figure: the picture, x 72..172 and y 560..620 of the page.
	if len(first.Figures) != 1 {
		t.Fatalf("figures of the first question: %+v", first.Figures)
	}
	if f := first.Figures[0]; f.Page != 1 || !close2(f.X, 72.0/612) || !close2(f.W, 100.0/612) || !close2(f.Y, 1-620.0/792) || !close2(f.H, 60.0/792) {
		t.Errorf("the figure: %+v", f)
	}
	// Its area: from its first line (baseline 680 of 792 points) down past
	// the figure that ends at 560, as wide as its lines and the figure.
	if len(first.Regions) != 1 {
		t.Fatalf("regions of the first question: %+v", first.Regions)
	}
	r := first.Regions[0]
	if r.Page != 1 || !close2(r.X, 72.0/612) || !close2(r.Y, 1-690.0/792) || !close2(r.Y+r.H, 1-560.0/792) || r.W < 0.2 || r.W > 0.5 {
		t.Errorf("area of the first question: %+v", r)
	}
	// The second question got the answer the key gives for its number, and
	// its area stops short of the key.
	if second.Kind != "ox" || second.Answer != "O" || !second.HasAnswer || !second.Instant || len(second.Regions) != 1 {
		t.Fatalf("second question: %+v", second)
	}
	if r := second.Regions[0]; !close2(r.Y, 1-510.0/792) || r.Y+r.H > 1-460.0/792 {
		t.Errorf("area of the second question: %+v", r)
	}

	// The original goes to its owner as bytes, never as a document to open.
	rec := p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-exams/%d/files/%d", exam.ID, exam.Files[0].ID), nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/octet-stream" || rec.Header().Get("Content-Disposition") != "attachment" ||
		!strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") || !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF-")) {
		t.Errorf("the original: %d %v", rec.Code, rec.Header())
	}

	overview := p.alice.pastOverview(p.course)
	if len(overview.Exams) != 1 || overview.Exams[0].Questions != 2 || overview.Questions != 2 || overview.Answered != 0 ||
		fmt.Sprint(overview.Years) != "[2023]" || fmt.Sprint(overview.Topics) != "[Processes]" {
		t.Errorf("overview: %+v", overview)
	}
}

// What the student corrects is kept; a question can be added and deleted;
// reading the exam again replaces the questions the student did not change.
func TestPastExamQuestionsAreCheckedAndCorrected(t *testing.T) {
	p := newPastEnv(t)
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, nil, "os.pdf", examPDF()), http.StatusCreated)
	read := p.alice.pastRead(exam.ID, "deepseek")
	first := read.Questions[0]

	edit := map[string]any{"number": "1-a", "kind": "choice", "topic": "Syscalls", "points": 4, "body": "What does this print?",
		"choices": []string{"nothing", "0", "an error"}, "answer": "1", "explanation": "main only returns.",
		"regions": []map[string]any{{"page": 1, "x": 0.1, "y": 0.1, "w": 0.5, "h": 0.2}}}
	path := fmt.Sprintf("/api/past-questions/%d", first.ID)
	saved := expect[pastQuestionView](t, p.alice.do(http.MethodPut, path, edit), http.StatusOK)
	if saved.Number != "1-a" || saved.Kind != "choice" || len(saved.Choices) != 3 || saved.Answer != "1" || !saved.Edited || !saved.Instant ||
		len(saved.Regions) != 1 || saved.Regions[0].W != 0.5 {
		t.Errorf("saved: %+v", saved)
	}
	for what, bad := range map[string]map[string]any{
		"an unknown kind":             {"kind": "riddle", "body": "x"},
		"no text":                     {"kind": "short", "body": "  "},
		"an area on a page it has no": {"kind": "short", "body": "x", "regions": []map[string]any{{"page": 2, "x": 0, "y": 0, "w": 1, "h": 1}}},
		"an area outside the page":    {"kind": "short", "body": "x", "regions": []map[string]any{{"page": 1, "x": 0.8, "y": 0, "w": 0.5, "h": 1}}},
		"lines of a text it is not":   {"kind": "short", "body": "x", "line_from": 1, "line_to": 2},
	} {
		refused(t, what, p.alice.do(http.MethodPut, path, bad), http.StatusBadRequest, "invalid_question")
	}

	added := expect[pastQuestionView](t, p.alice.do(http.MethodPost, fmt.Sprintf("/api/past-exams/%d/questions", exam.ID),
		map[string]any{"number": "3", "kind": "essay", "body": "Explain a context switch."}), http.StatusCreated)
	if added.Position != 3 || !added.Edited {
		t.Errorf("added: %+v", added)
	}
	expect[struct{}](t, p.alice.do(http.MethodDelete, fmt.Sprintf("/api/past-questions/%d", read.Questions[1].ID), nil), http.StatusNoContent)
	if got := p.alice.pastExam(exam.ID); len(got.Questions) != 2 || got.Questions[0].Number != "1-a" || got.Questions[1].Number != "3" {
		t.Errorf("after the changes: %+v", got.Questions)
	}

	meta := expect[pastExamView](t, p.alice.do(http.MethodPatch, fmt.Sprintf("/api/past-exams/%d", exam.ID),
		map[string]any{"name": "OS midterm", "year": 2022, "term": "1", "kind": "final", "credit": "직접 정리"}), http.StatusOK)
	if meta.Label != "2022 1학기 기말" || meta.Credit != "직접 정리" {
		t.Errorf("meta: %+v", meta)
	}
	refused(t, "a year that is none", p.alice.do(http.MethodPatch, fmt.Sprintf("/api/past-exams/%d", exam.ID), map[string]any{"name": "x", "year": 12}), http.StatusBadRequest, "invalid_past_exam")

	// Read again: what the model finds, and after it what the student
	// changed or wrote, as they left it.
	again := p.alice.pastRead(exam.ID, "deepseek").Questions
	var numbers []string
	for _, q := range again {
		numbers = append(numbers, fmt.Sprintf("%s:%v", q.Number, q.Edited))
	}
	if strings.Join(numbers, " ") != "1:false 2:false 1-a:true 3:true" || again[2].Body != "What does this print?" {
		t.Errorf("read again: %q", numbers)
	}

	// One question alone, read again by a model that reads pictures: only its
	// lines are read and only it changes.
	before := len(p.model.calls())
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{{Number: "2", Kind: "ox", Body: "True or false, read again.", FromLine: 5, ToLine: 5}}}
	}
	started := expect[pastExamView](t, p.alice.do(http.MethodPost, fmt.Sprintf("/api/past-exams/%d/extract", exam.ID),
		map[string]any{"provider": "anthropic", "question_id": again[1].ID}), http.StatusAccepted)
	if started.Job == nil || started.Job.QuestionID != again[1].ID {
		t.Fatalf("started: %+v", started)
	}
	if job := p.alice.await(started.Job.ID); job.Status != "done" {
		t.Fatalf("reading one question: %+v", job)
	}
	calls := p.model.calls()[before:]
	if len(calls) != 1 || !strings.Contains(calls[0].Messages[0].Text, "This run covers lines L5 to L5 of 6.") {
		t.Fatalf("the task of one question: %+v", calls)
	}
	one := p.alice.pastExam(exam.ID).Questions
	if len(one) != 4 || one[1].ID != again[1].ID || one[1].Body != "True or false, read again." || one[0].Body != again[0].Body || one[2].Body != again[2].Body {
		t.Errorf("after reading one again: %+v", one)
	}
	refused(t, "a question of another set", p.alice.do(http.MethodPost, fmt.Sprintf("/api/past-exams/%d/extract", exam.ID),
		map[string]any{"provider": "anthropic", "question_id": 999}), http.StatusNotFound, "not_found")

	// A model that reads pictures sees the figure where it stands.
	p.model.read = func(string) any { return examFound }
	before = len(p.model.calls())
	p.alice.pastRead(exam.ID, "anthropic")
	if calls := p.model.calls()[before:]; len(calls) != 1 || len(calls[0].Messages[0].Images) != 1 ||
		!strings.Contains(calls[0].Messages[0].Text, "L4: ⟦그림 1⟧ (a picture: the attached picture #1)") {
		t.Errorf("the task for a model that reads pictures: %+v", calls)
	}
}

// Text pasted in, or a Markdown file, is a past exam too: its questions keep
// their Markdown and refer to their lines of the text, and where it is from
// is kept beside it.
func TestPastExamFromPastedTextAndMarkdown(t *testing.T) {
	p := newPastEnv(t)
	text := "# 2024 기말 (에타에서 복사)\n\n## 1번\n다음 표를 보고 답하시오.\n\n| x | y |\n|---|---|\n| 1 | 2 |\n\n$f(x) = x^2$ 일 때 $f(3)$ 은?\n\n정답: 9\n\n## 2번\n```python\nprint(1 + 1)\n```\n출력은?\n"
	p.model.read = func(task string) any {
		if !strings.Contains(task, "L6: | x | y |") || !strings.Contains(task, "L15: ```python") || strings.Contains(task, "=== page") {
			t.Errorf("the task of a text:\n%s", task)
		}
		return found{Questions: []foundQuestion{
			{Number: "1", Kind: "short", Body: "다음 표를 보고 답하시오.\n\n| x | y |\n|---|---|\n| 1 | 2 |\n\n$f(x) = x^2$ 일 때 $f(3)$ 은?", Answer: "9", FromLine: 3, ToLine: 12},
			{Number: "2", Kind: "code_output", Body: "```python\nprint(1 + 1)\n```\n출력은?", FromLine: 14, ToLine: 40},
		}}
	}
	exam := p.alice.pastPaste(p.course, map[string]any{"name": "", "year": 2024, "term": "2", "kind": "final", "credit": "에타", "text": text})
	if exam.Origin != "paste" || exam.Name != "붙여넣은 기출" || exam.Credit != "에타" || len(exam.Files) != 1 || exam.Files[0].Kind != "text" || exam.Pictures {
		t.Fatalf("pasted: %+v", exam)
	}
	before := len(storedFiles(t, p.env))
	read := p.alice.pastRead(exam.ID, "deepseek")
	if strings.TrimSpace(read.Text) != strings.TrimSpace(text) || len(read.Questions) != 2 {
		t.Fatalf("read: %+v", read)
	}
	first, second := read.Questions[0], read.Questions[1]
	if first.LineFrom != 3 || first.LineTo != 12 || len(first.Regions) != 0 || first.Answer != "9" ||
		!strings.Contains(first.Body, "| x | y |\n|---|---|") || !strings.Contains(first.Body, "$f(x) = x^2$") {
		t.Errorf("first: %+v", first)
	}
	// The last line of the text is 18: a range past it is cut to it.
	if second.LineFrom != 14 || second.LineTo != 18 || !strings.Contains(second.Body, "```python\nprint(1 + 1)\n```") {
		t.Errorf("second: %+v", second)
	}
	if len(storedFiles(t, p.env)) != before {
		t.Errorf("a text left a file on disk")
	}
	// In a sitting, a question of a text comes with its lines of it.
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	sitting := expect[pastRunBody](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-runs/%d", run.ID), nil), http.StatusOK)
	if len(sitting.Questions) != 2 || !strings.HasPrefix(sitting.Questions[0].Lines, "## 1번\n다음 표를") || !strings.HasSuffix(sitting.Questions[0].Lines, "정답: 9") {
		t.Errorf("lines in a sitting: %q", sitting.Questions[0].Lines)
	}

	// A Markdown file is the same thing, uploaded.
	md := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"credit": "직접 정리"}, "2023 중간 정리.md", []byte(text)), http.StatusCreated)
	if md.Origin != "upload" || md.Name != "2023 중간 정리" || md.Files[0].Kind != "text" || md.Credit != "직접 정리" {
		t.Errorf("markdown file: %+v", md)
	}
	if got := p.alice.pastExam(md.ID); strings.TrimSpace(got.Text) != strings.TrimSpace(text) {
		t.Errorf("text of the file: %q", got.Text)
	}
	refused(t, "an empty paste", p.alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-exams/text", p.course), map[string]any{"text": " \n "}), http.StatusUnprocessableEntity, "no_text")
	refused(t, "a paste that is too long", p.alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-exams/text", p.course),
		map[string]any{"text": strings.Repeat("가나다라마바사아자차 ", 30_000)}), http.StatusUnprocessableEntity, "past_exam_too_long")
}

// Pictures of the pages are a past exam of several pages. Only a model that
// reads pictures can read it; the model marks each question with a box on
// the picture, which becomes its area.
func TestPastExamOfPictures(t *testing.T) {
	p := newPastEnv(t)
	picture := pngPicture(t)
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2022", "kind": "quiz"}, "quiz-1.png", picture), http.StatusCreated)
	if !exam.Pictures || exam.Files[0].Kind != "image" || exam.Files[0].MediaType != "image/png" {
		t.Fatalf("picture exam: %+v", exam)
	}
	more := expect[pastExamView](t, p.alice.pastForm(fmt.Sprintf("/api/past-exams/%d/files", exam.ID), nil, "quiz-2.png", picture), http.StatusCreated)
	if len(more.Files) != 2 {
		t.Fatalf("two pictures: %+v", more.Files)
	}
	refused(t, "a document added to pictures", p.alice.pastForm(fmt.Sprintf("/api/past-exams/%d/files", exam.ID), nil, "more.pdf", examPDF()), http.StatusBadRequest, "past_exam_mixed")
	doc := expect[pastExamView](t, p.alice.pastUpload(p.course, nil, "doc.pdf", examPDF()), http.StatusCreated)
	refused(t, "a picture added to a document", p.alice.pastForm(fmt.Sprintf("/api/past-exams/%d/files", doc.ID), nil, "p.png", picture), http.StatusBadRequest, "past_exam_mixed")

	refused(t, "a model that reads no pictures", p.alice.do(http.MethodPost, fmt.Sprintf("/api/past-exams/%d/extract", exam.ID), map[string]string{"provider": "deepseek"}),
		http.StatusUnprocessableEntity, "no_vision")
	p.model.read = func(task string) any {
		if !strings.Contains(task, "=== page 1 (a picture: the attached picture #1) ===") || !strings.Contains(task, "=== page 2 (a picture: the attached picture #2) ===") {
			t.Errorf("the task of pictures:\n%s", task)
		}
		return found{Questions: []foundQuestion{
			{Number: "1", Kind: "short", Body: "Name the scheduler.", Page: 1, Box: []int{100, 200, 900, 400}},
			{Number: "2", Kind: "essay", Body: "Explain paging.", Page: 2, Box: []int{50, 500, 950, 800}},
		}}
	}
	read := p.alice.pastRead(exam.ID, "anthropic")
	if len(read.Questions) != 2 {
		t.Fatalf("read: %+v", read.Questions)
	}
	calls := p.model.calls()
	if got := calls[len(calls)-1].Messages[0].Images; len(got) != 2 || got[0].MediaType != "image/png" {
		t.Errorf("the pictures sent: %d", len(got))
	}
	// The box, with a little room around it.
	if r := read.Questions[0].Regions; len(r) != 1 || r[0].Page != 1 || !close2(r[0].X, 0.09) || !close2(r[0].Y, 0.2) || !close2(r[0].W, 0.82) || !close2(r[0].H, 0.21) {
		t.Errorf("area on the first picture: %+v", r)
	}
	if r := read.Questions[1].Regions; len(r) != 1 || r[0].Page != 2 || !close2(r[0].Y, 0.5) {
		t.Errorf("area on the second picture: %+v", r)
	}
}

// A choice, true or false and a short answer are marked at once, without a
// model. What cannot be compared is marked by a model; where the exam gives
// no answer the model writes one, kept with the question and said to be
// estimated. The record of answers gives the share of right ones, the wrong
// ones to do again, and the pages of the course the question is about.
func TestPastExamAnsweringMarkingAndRecord(t *testing.T) {
	p := newPastEnv(t)
	// A page of the course's material the first question is about.
	material := p.alice.material(p.course, "week3.txt", "Week three: processes.\nA program whose main only returns prints nothing at all. What does this print is a common question.\n")
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{
			{Number: "1", Kind: "code_output", Topic: "Processes", Body: "What does this print? main only returns.", FromLine: 2, ToLine: 3},
			{Number: "2", Kind: "ox", Body: "A process is a program in execution.", Answer: "O", FromLine: 4, ToLine: 4},
			{Number: "3", Kind: "choice", Body: "Which one is a scheduler?", Choices: []string{"FIFO", "malloc", "printf"}, Answer: "1", FromLine: 4, ToLine: 4},
			{Number: "4", Kind: "short", Body: "The call that makes a process.", Answer: "fork", Explanation: "fork() copies the caller.", FromLine: 4, ToLine: 4},
			{Number: "5", Kind: "essay", Body: "Explain a context switch.", Answer: "Saving one process's state and loading another's.", FromLine: 4, ToLine: 4},
		}}
	}
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2023", "kind": "midterm"}, "os.pdf", examPDF()), http.StatusCreated)
	questions := p.alice.pastRead(exam.ID, "deepseek").Questions
	reading := len(p.model.calls())
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	if run.Title != "2023 중간" || len(run.Questions) != 5 || run.ExamID != exam.ID {
		t.Fatalf("run: %+v", run)
	}
	// Before an answer, a sitting does not show the answers.
	sitting := expect[pastRunBody](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-runs/%d", run.ID), nil), http.StatusOK)
	for _, q := range sitting.Questions {
		if q.Revealed || q.Answer != "" || q.Explanation != "" {
			t.Errorf("a sitting shows the answer of %s before it is answered: %+v", q.Number, q)
		}
	}
	if sitting.Questions[0].ExamLabel != "2023 중간" || len(sitting.Questions[0].Files) != 1 {
		t.Errorf("the set of a question in a sitting: %+v", sitting.Questions[0])
	}
	answer := func(q int, body map[string]any) pastAnswerBody {
		t.Helper()
		body["run_id"] = run.ID
		return expect[pastAnswerBody](t, p.alice.pastAnswer(questions[q].ID, body), http.StatusCreated)
	}

	// Compared at once, whatever provider is named: no model call.
	for _, c := range []struct {
		q      int
		answer string
		want   string
	}{
		{1, "x", "wrong"}, {1, "참", "correct"},
		{2, "2", "wrong"}, {2, "①", "correct"}, {2, "FIFO", "correct"},
		{3, " Fork. ", "correct"}, {3, "exec", "wrong"},
	} {
		got := answer(c.q, map[string]any{"answer": c.answer, "provider": "deepseek"})
		if got.Attempt.Result != c.want || got.Attempt.GradedBy != "exact" || got.Attempt.Estimated || !got.Question.Revealed {
			t.Errorf("question %d answered %q: %+v", c.q+1, c.answer, got.Attempt)
		}
	}
	if got := answer(3, map[string]any{"answer": "exec"}); got.Question.Answer != "fork" || got.Question.Explanation != "fork() copies the caller." {
		t.Errorf("the answer is shown after answering: %+v", got.Question)
	}
	if n := len(p.model.calls()); n != reading {
		t.Fatalf("comparing asked a model %d times", n-reading)
	}
	// A wrong mark of the comparison can be put right by the student.
	wrong := answer(3, map[string]any{"answer": "fork()"})
	if wrong.Attempt.Result != "wrong" {
		t.Fatalf("fork(): %+v", wrong.Attempt)
	}
	fixed := expect[pastAttemptView](t, p.alice.do(http.MethodPatch, fmt.Sprintf("/api/past-attempts/%d", wrong.Attempt.ID), map[string]string{"result": "correct"}), http.StatusOK)
	if fixed.Result != "correct" || fixed.Score != 100 || fixed.GradedBy != "self" {
		t.Errorf("marked again: %+v", fixed)
	}

	// An essay is marked by a model, against the exam's own answer: no
	// excerpts, and not estimated.
	p.model.grade = func(task string) any {
		for _, want := range []string{"=== question ===\nExplain a context switch.", "=== the exam's own answer ===\nSaving one process's state", "=== student's answer ===\nIt saves registers."} {
			if !strings.Contains(task, want) {
				t.Errorf("the marking task lacks %q:\n%s", want, task)
			}
		}
		if strings.Contains(task, "=== excerpt") {
			t.Errorf("excerpts were given though the exam has its answer:\n%s", task)
		}
		return graded{"partial", 60, "It also loads the next process's state.", "Saving one process's state and loading another's."}
	}
	refused(t, "an essay without a model", p.alice.pastAnswer(questions[4].ID, map[string]any{"run_id": run.ID, "answer": "It saves registers."}), http.StatusConflict, "grader_needed")
	essay := answer(4, map[string]any{"answer": "It saves registers.", "provider": "deepseek"})
	if essay.Attempt.Result != "partial" || essay.Attempt.Score != 60 || essay.Attempt.GradedBy != "model" || essay.Attempt.Estimated ||
		essay.Attempt.Feedback == "" || essay.Attempt.ModelAnswer != "" || essay.Attempt.InputTokens == 0 {
		t.Errorf("essay: %+v", essay.Attempt)
	}
	calls := p.model.calls()
	if last := calls[len(calls)-1]; last.MaxTokens <= 0 || last.MaxTokens > 6_000 {
		t.Errorf("a marking may write %d tokens", last.MaxTokens)
	}
	// The student says the model's mark is wrong: theirs is kept.
	if self := expect[pastAttemptView](t, p.alice.do(http.MethodPatch, fmt.Sprintf("/api/past-attempts/%d", essay.Attempt.ID), map[string]string{"result": "correct"}),
		http.StatusOK); self.Result != "correct" || self.GradedBy != "self" {
		t.Errorf("marked again by the student: %+v", self)
	}
	// An answer is only marked by comparing or by a model: a mark the
	// student gives with it is refused.
	refused(t, "an essay marked by the student with the answer", p.alice.pastAnswer(questions[4].ID, map[string]any{"run_id": run.ID, "answer": "x", "self": "correct"}),
		http.StatusBadRequest, "invalid_request")

	// The exam gives no answer for the first question: the model gets the
	// pages of the course a search finds, writes the answer, and it is kept.
	p.model.grade = func(task string) any {
		if !strings.Contains(task, "The exam gives no answer.") || !strings.Contains(task, "=== excerpt [#") || !strings.Contains(task, "prints nothing at all") {
			t.Errorf("the marking task of a question without an answer:\n%s", task)
		}
		return graded{"wrong", 0, "main only returns, so nothing is printed.", "(no output)"}
	}
	estimated := answer(0, map[string]any{"answer": "0", "provider": "deepseek"})
	if estimated.Attempt.Result != "wrong" || !estimated.Attempt.Estimated || estimated.Attempt.ModelAnswer != "(no output)" || estimated.Question.EstAnswer != "(no output)" ||
		len(estimated.Attempt.Refs) != 1 || estimated.Attempt.Refs[0].MaterialID != material {
		t.Errorf("estimated: %+v\n%+v", estimated.Attempt, estimated.Question)
	}
	// Next time the estimate is given, not searched for again.
	p.model.grade = func(task string) any {
		if !strings.Contains(task, "=== a model answer written earlier by a model, not by the exam ===\n(no output)") || strings.Contains(task, "=== excerpt") {
			t.Errorf("the second marking of it:\n%s", task)
		}
		return graded{"correct", 100, "Right.", "(no output)"}
	}
	if again := answer(0, map[string]any{"answer": "nothing", "provider": "deepseek"}); again.Attempt.Result != "correct" || !again.Attempt.Estimated {
		t.Errorf("marked against the estimate: %+v", again.Attempt)
	}
	refused(t, "an answer that is too long", p.alice.pastAnswer(questions[4].ID, map[string]any{"run_id": run.ID, "answer": strings.Repeat("a", 6_001), "provider": "deepseek"}),
		http.StatusBadRequest, "answer_too_long")

	// The pages of the course a question is about, without a model.
	before := len(p.model.calls())
	refs := expect[struct {
		Refs []chatRefView `json:"refs"`
	}](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-questions/%d/refs", questions[0].ID), nil), http.StatusOK)
	if len(refs.Refs) != 1 || refs.Refs[0].MaterialID != material || refs.Refs[0].Name != "week3.txt" || len(p.model.calls()) != before {
		t.Errorf("refs: %+v", refs)
	}

	// The record: by the last answer to each question, 1 right, 2 O right,
	// 3 right, 4 marked right by the student, 5 right by the student.
	overview := p.alice.pastOverview(p.course)
	if overview.Questions != 5 || overview.Answered != 5 || overview.Correct != 5 || overview.Wrong != 0 || len(overview.Runs) != 1 ||
		overview.Runs[0].Answered != 5 || overview.Runs[0].Correct != 5 || overview.Exams[0].Correct != 5 {
		t.Errorf("record: %+v", overview)
	}
	// A wrong answer puts a question among the wrong ones, with that answer.
	answer(1, map[string]any{"answer": "X"})
	p.model.grade = func(string) any { return graded{"partial", 40, "Half of it.", ""} }
	answer(4, map[string]any{"answer": "No idea.", "provider": "deepseek"})
	wrongOnes := expect[struct {
		Items []struct {
			Question pastSolveQuestion `json:"question"`
			Attempt  pastAttemptView   `json:"attempt"`
		} `json:"items"`
	}](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/past-wrong", p.course), nil), http.StatusOK)
	if len(wrongOnes.Items) != 2 || wrongOnes.Items[0].Question.Number != "2" || wrongOnes.Items[0].Attempt.Answer != "X" || !wrongOnes.Items[0].Question.Revealed ||
		wrongOnes.Items[0].Question.Answer != "O" || wrongOnes.Items[1].Attempt.Result != "partial" {
		t.Errorf("the wrong ones: %+v", wrongOnes.Items)
	}
	if o := p.alice.pastOverview(p.course); o.Correct != 3 || o.Wrong != 2 || o.Exams[0].Wrong != 2 {
		t.Errorf("record after two wrong answers: %+v", o)
	}
	again := p.alice.pastRun(p.course, map[string]any{"mode": "wrong"})
	if again.Mode != "wrong" || len(again.Questions) != 2 {
		t.Errorf("the wrong ones again: %+v", again)
	}
	// A mix is narrowed by year, kind of exam, topic and kind of question.
	if mix := p.alice.pastRun(p.course, map[string]any{"mode": "mix", "years": []int{2023}, "kinds": []string{"midterm"}, "types": []string{"ox", "choice"}}); len(mix.Questions) != 2 {
		t.Errorf("mix: %+v", mix)
	}
	if mix := p.alice.pastRun(p.course, map[string]any{"mode": "mix", "topics": []string{"Processes"}, "limit": 3}); len(mix.Questions) != 1 {
		t.Errorf("mix by topic: %+v", mix)
	}
	refused(t, "a mix nothing matches", p.alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-runs", p.course), map[string]any{"mode": "mix", "years": []int{1999}}),
		http.StatusUnprocessableEntity, "no_questions")
}

// A long exam is read in parts: each run is given a bounded stretch of lines
// and the lines after it as context, and a question is taken once, by the run
// whose lines it starts in.
func TestPastExamLongTextIsReadInParts(t *testing.T) {
	p := newPastEnv(t)
	var text strings.Builder
	const count = 120
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&text, "%d. Question number %d asks the student to explain topic %d in two or three sentences of their own.\n(answer here)\n\n", i, i, i)
	}
	line := regexp.MustCompile(`(?m)^L(\d+): (\d+)\. Question number`)
	covers := regexp.MustCompile(`This run covers lines L(\d+) to L(\d+) of`)
	var mu sync.Mutex
	longest := 0
	p.model.read = func(task string) any {
		mu.Lock()
		longest = max(longest, llm.EstimateTokens(task))
		mu.Unlock()
		var out found
		// A model that takes every question it sees, those of the context too.
		for _, m := range line.FindAllStringSubmatch(task, -1) {
			var from int
			fmt.Sscan(m[1], &from)
			out.Questions = append(out.Questions, foundQuestion{Number: m[2], Kind: "essay", Body: "Explain topic " + m[2] + ".", FromLine: from, ToLine: from + 1})
		}
		if covers.FindStringSubmatch(task) == nil {
			t.Errorf("a run without its range:\n%s", task[:200])
		}
		return out
	}
	exam := p.alice.pastPaste(p.course, map[string]any{"name": "long", "text": text.String()})
	read := p.alice.pastRead(exam.ID, "deepseek")
	runs := len(p.model.calls())
	if runs < 2 {
		t.Fatalf("a long exam was read in %d run", runs)
	}
	if len(read.Questions) != count {
		t.Fatalf("%d questions of %d", len(read.Questions), count)
	}
	for i, q := range read.Questions {
		if q.Number != fmt.Sprint(i+1) || q.LineFrom != i*3+1 {
			t.Fatalf("question %d: %+v", i+1, q)
		}
	}
	if longest > 6_000 {
		t.Errorf("a run was given %d tokens", longest)
	}
	if read.Exam.Job.InputTokens != runs*100 || read.Exam.Job.OutputTokens != runs*20 {
		t.Errorf("tokens of %d runs: %+v", runs, read.Exam.Job)
	}
}

func TestPastExamUploadLimitsAndDeleting(t *testing.T) {
	p := newPastEnv(t)
	before := len(storedFiles(t, p.env))
	refused(t, "a file that is no document", p.alice.pastUpload(p.course, nil, "x.bin", []byte{0, 1, 2, 3, 4}), http.StatusUnsupportedMediaType, "unsupported_type")
	refused(t, "an unknown kind", p.alice.pastUpload(p.course, map[string]string{"kind": "pop"}, "os.pdf", examPDF()), http.StatusBadRequest, "invalid_past_exam")
	refused(t, "an unknown semester", p.alice.pastUpload(p.course, map[string]string{"term": "3"}, "os.pdf", examPDF()), http.StatusBadRequest, "invalid_past_exam")
	refused(t, "a course that is not there", p.alice.pastUpload(p.course+99, nil, "os.pdf", examPDF()), http.StatusNotFound, "not_found")
	if len(storedFiles(t, p.env)) != before {
		t.Errorf("a refused upload left a file on disk")
	}
	// A PDF of scanned pages is kept, to be read as pictures.
	scan := expect[pastExamView](t, p.alice.pastUpload(p.course, nil, "scan.pdf", pdftest.Scanned(2)), http.StatusCreated)
	if !scan.Pictures || scan.Files[0].Pages != 2 {
		t.Errorf("scanned: %+v", scan)
	}
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, nil, "os.pdf", examPDF()), http.StatusCreated)
	if len(storedFiles(t, p.env)) != before+2 {
		t.Errorf("stored files: %d", len(storedFiles(t, p.env))-before)
	}
	p.alice.pastRead(exam.ID, "deepseek")
	expect[struct{}](t, p.alice.do(http.MethodDelete, fmt.Sprintf("/api/past-exams/%d", exam.ID), nil), http.StatusNoContent)
	if len(storedFiles(t, p.env)) != before+1 {
		t.Errorf("a deleted exam left its file")
	}
	refused(t, "a deleted exam", p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-exams/%d", exam.ID), nil), http.StatusNotFound, "not_found")
	// Deleting the course takes its past exams' files along.
	expect[struct{}](t, p.alice.do(http.MethodDelete, fmt.Sprintf("/api/courses/%d", p.course), nil), http.StatusNoContent)
	if len(storedFiles(t, p.env)) != before {
		t.Errorf("a deleted course left %d files of its past exams", len(storedFiles(t, p.env))-before)
	}
}

// Reading is refused while a reading is under way, and fails in words when
// the exam is deleted under it.
func TestPastExamReadingOnceAtATime(t *testing.T) {
	p := newPastEnv(t)
	hold := make(chan struct{})
	p.model.read = func(string) any {
		<-hold
		return examFound
	}
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, nil, "os.pdf", examPDF()), http.StatusCreated)
	path := fmt.Sprintf("/api/past-exams/%d/extract", exam.ID)
	started := expect[pastExamView](t, p.alice.do(http.MethodPost, path, map[string]string{"provider": "deepseek"}), http.StatusAccepted)
	refused(t, "a second reading", p.alice.do(http.MethodPost, path, map[string]string{"provider": "deepseek"}), http.StatusConflict, "past_exam_busy")
	refused(t, "a provider without a key", p.alice.do(http.MethodPost, path, map[string]string{"provider": "openai"}), http.StatusConflict, "key_missing")
	deadline := time.Now().Add(10 * time.Second)
	for p.alice.pastOverview(p.course).Exams[0].Job.Status != "running" {
		if time.Now().After(deadline) {
			t.Fatal("the reading never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	expect[struct{}](t, p.alice.do(http.MethodDelete, fmt.Sprintf("/api/past-exams/%d", exam.ID), nil), http.StatusNoContent)
	close(hold)
	if job := p.alice.await(started.Job.ID); job.Status != "failed" || job.Error.Code != "past_exam_missing" {
		t.Errorf("the job of a deleted exam: %+v", job)
	}
}

// "AI 튜터에 묻기": a question to the tutor can quote a past exam question.
func TestChatQuestionQuotesAPastExamQuestion(t *testing.T) {
	c := newChatEnv(t)
	session := c.session(c.alice, 1)
	out := readStream(t, c.alice.ask(session.ID, map[string]any{"text": "왜 답이 2번이야?", "attachments": []map[string]any{
		{"kind": "text", "source": "exam", "page": 0, "text": "[2023 중간 3번] Which one shrinks as the sample grows?"}}}))
	if out.question == nil || len(out.question.Attachments) != 1 || out.question.Attachments[0].Source != "exam" {
		t.Fatalf("question: %+v", out.question)
	}
	if got := c.model.last().Messages[0].Text; !strings.Contains(got, "a past exam of this course") || !strings.Contains(got, "Which one shrinks") {
		t.Errorf("what the model was given: %q", got)
	}
	refused(t, "a quote of a past exam with a page", c.alice.ask(session.ID, map[string]any{"text": "x", "attachments": []map[string]any{
		{"kind": "text", "source": "exam", "page": 2, "text": "q"}}}), http.StatusBadRequest, "invalid_attachment")
}

// Two accounts on one server. Alice has a past exam with its questions, a
// sitting and an answer. Bob has a course, an exam and a sitting of his own
// and tries every address of Alice's.
func TestIsolationPastExams(t *testing.T) {
	p := newPastEnv(t)
	bob := p.signIn("bob@example.com")
	bob.key("deepseek", testKey("bob"))
	bobCourse := bob.course("Bob: Databases")

	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2023"}, "alice-secret-exam.pdf", examPDF()), http.StatusCreated)
	questions := p.alice.pastRead(exam.ID, "deepseek").Questions
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	attempt := expect[pastAnswerBody](t, p.alice.pastAnswer(questions[1].ID, map[string]any{"run_id": run.ID, "answer": "X"}), http.StatusCreated).Attempt

	bobExam := bob.pastPaste(bobCourse, map[string]any{"name": "bob", "text": "1. Bob's own question about normal forms, long enough to be a text.\n"})
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{{Number: "1", Kind: "ox", Body: "Bob's own question.", Answer: "O", FromLine: 1, ToLine: 1}}}
	}
	bobQuestion := bob.pastRead(bobExam.ID, "deepseek").Questions[0]
	bobRun := bob.pastRun(bobCourse, map[string]any{"mode": "set", "exam_id": bobExam.ID})

	before := len(storedFiles(t, p.env))
	q := questions[0].ID
	probes := []struct {
		what, method, path string
		body               any
	}{
		{"list alice's past exams", http.MethodGet, fmt.Sprintf("/api/courses/%d/past-exams", p.course), nil},
		{"paste into alice's course", http.MethodPost, fmt.Sprintf("/api/courses/%d/past-exams/text", p.course), map[string]any{"text": "1. A question planted by Bob, long enough to count as text.\n"}},
		{"list alice's wrong ones", http.MethodGet, fmt.Sprintf("/api/courses/%d/past-wrong", p.course), nil},
		{"start a sitting in alice's course", http.MethodPost, fmt.Sprintf("/api/courses/%d/past-runs", p.course), map[string]any{"mode": "mix"}},
		{"sit alice's exam in his course", http.MethodPost, fmt.Sprintf("/api/courses/%d/past-runs", bobCourse), map[string]any{"mode": "set", "exam_id": exam.ID}},
		{"read alice's sitting", http.MethodGet, fmt.Sprintf("/api/past-runs/%d", run.ID), nil},
		{"read alice's exam", http.MethodGet, fmt.Sprintf("/api/past-exams/%d", exam.ID), nil},
		{"rename alice's exam", http.MethodPatch, fmt.Sprintf("/api/past-exams/%d", exam.ID), map[string]any{"name": "bob's now"}},
		{"delete alice's exam", http.MethodDelete, fmt.Sprintf("/api/past-exams/%d", exam.ID), nil},
		{"read alice's original", http.MethodGet, fmt.Sprintf("/api/past-exams/%d/files/%d", exam.ID, exam.Files[0].ID), nil},
		{"read alice's original through his exam", http.MethodGet, fmt.Sprintf("/api/past-exams/%d/files/%d", bobExam.ID, exam.Files[0].ID), nil},
		{"have alice's exam read", http.MethodPost, fmt.Sprintf("/api/past-exams/%d/extract", exam.ID), map[string]string{"provider": "deepseek"}},
		{"add a question to alice's exam", http.MethodPost, fmt.Sprintf("/api/past-exams/%d/questions", exam.ID), map[string]any{"kind": "short", "body": "planted"}},
		{"read alice's question", http.MethodGet, fmt.Sprintf("/api/past-questions/%d", q), nil},
		{"change alice's question", http.MethodPut, fmt.Sprintf("/api/past-questions/%d", q), map[string]any{"kind": "short", "body": "changed"}},
		{"delete alice's question", http.MethodDelete, fmt.Sprintf("/api/past-questions/%d", q), nil},
		{"find pages for alice's question", http.MethodGet, fmt.Sprintf("/api/past-questions/%d/refs", q), nil},
		{"answer alice's question in her sitting", http.MethodPost, fmt.Sprintf("/api/past-questions/%d/attempts", q), map[string]any{"run_id": run.ID, "answer": "x", "provider": "deepseek"}},
		{"answer alice's question in his sitting", http.MethodPost, fmt.Sprintf("/api/past-questions/%d/attempts", q), map[string]any{"run_id": bobRun.ID, "answer": "x", "provider": "deepseek"}},
		{"answer his question in alice's sitting", http.MethodPost, fmt.Sprintf("/api/past-questions/%d/attempts", bobQuestion.ID), map[string]any{"run_id": run.ID, "answer": "O"}},
		{"mark alice's answer again", http.MethodPatch, fmt.Sprintf("/api/past-attempts/%d", attempt.ID), map[string]string{"result": "correct"}},
		{"appeal alice's marking", http.MethodPost, fmt.Sprintf("/api/past-attempts/%d/appeals", attempt.ID), map[string]string{"reason": "planted", "provider": "deepseek"}},
	}
	for _, probe := range probes {
		rec := bob.do(probe.method, probe.path, probe.body)
		refused(t, probe.what, rec, http.StatusNotFound, "not_found")
		if strings.Contains(rec.Body.String(), "alice") || strings.Contains(rec.Body.String(), "What does this print") {
			t.Errorf("%s shows alice's data: %s", probe.what, rec.Body.String())
		}
	}
	refused(t, "add a picture to alice's exam", bob.pastForm(fmt.Sprintf("/api/past-exams/%d/files", exam.ID), nil, "p.png", pngPicture(t)), http.StatusNotFound, "not_found")
	refused(t, "upload into alice's course", bob.pastUpload(p.course, nil, "planted.pdf", examPDF()), http.StatusNotFound, "not_found")
	if len(storedFiles(t, p.env)) != before {
		t.Errorf("a refused upload left a file on disk")
	}
	// Every ID Bob can guess is his own or nothing.
	own := map[string]bool{
		fmt.Sprintf("/api/past-exams/%d", bobExam.ID): true, fmt.Sprintf("/api/past-questions/%d", bobQuestion.ID): true,
		fmt.Sprintf("/api/past-runs/%d", bobRun.ID): true, fmt.Sprintf("/api/past-questions/%d/refs", bobQuestion.ID): true,
	}
	for id := int64(0); id <= 12; id++ {
		for _, path := range []string{fmt.Sprintf("/api/past-exams/%d", id), fmt.Sprintf("/api/past-questions/%d", id), fmt.Sprintf("/api/past-runs/%d", id),
			fmt.Sprintf("/api/past-questions/%d/refs", id)} {
			rec := bob.do(http.MethodGet, path, nil)
			if !own[path] && rec.Code != http.StatusNotFound {
				t.Errorf("GET %s: %d, want 404", path, rec.Code)
			}
			if strings.Contains(rec.Body.String(), "alice") {
				t.Errorf("GET %s shows alice's data: %s", path, rec.Body.String())
			}
		}
	}
	// Bob's own lists hold only his.
	if o := bob.pastOverview(bobCourse); len(o.Exams) != 1 || o.Exams[0].ID != bobExam.ID || o.Questions != 1 {
		t.Errorf("bob's past exams: %+v", o)
	}
	// Signed out, nothing answers.
	anonymous := &client{e: p.env}
	for _, probe := range probes {
		refused(t, "signed out: "+probe.what, anonymous.do(probe.method, probe.path, nil), http.StatusUnauthorized, "login_required")
	}
	// Alice's are as she left them.
	got := p.alice.pastExam(exam.ID)
	if got.Exam.Name != "alice-secret-exam" || len(got.Questions) != 2 || got.Questions[0].Body != questions[0].Body {
		t.Errorf("alice's exam changed: %+v", got)
	}
	sitting := expect[pastRunBody](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-runs/%d", run.ID), nil), http.StatusOK)
	if len(sitting.Attempts) != 1 || sitting.Attempts[0].Result != "wrong" || sitting.Attempts[0].Answer != "X" || len(sitting.Attempts[0].Appeals) != 0 {
		t.Errorf("alice's answers changed: %+v", sitting.Attempts)
	}
	if o := p.alice.pastOverview(p.course); len(o.Exams) != 1 || o.Questions != 2 || len(o.Runs) != 1 {
		t.Errorf("alice's past exams changed: %+v", o)
	}
}

// Past exams asked to be read all at once wait in a line: two readings are
// in the queue at a time and each one that ends starts the next, with no
// page asking again. The line leaves the queue room for the student's other
// jobs. A set can leave the line, and a reading in the queue can be
// canceled; the next set takes its place.
func TestPastExamsWaitTheirTurnToBeRead(t *testing.T) {
	p := newPastEnv(t)
	hold := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	t.Cleanup(release) // a failure still lets the queue stop
	file := regexp.MustCompile(`"file":"([^"]+)"`)
	var mu sync.Mutex
	var read []string
	p.model.read = func(task string) any {
		<-hold
		mu.Lock()
		read = append(read, file.FindStringSubmatch(task)[1])
		mu.Unlock()
		return examFound
	}
	exams := map[string]pastExamView{}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		exam := expect[pastExamView](t, p.alice.pastUpload(p.course, nil, name+".pdf", examPDF()), http.StatusCreated)
		exams[name] = expect[pastExamView](t, p.alice.do(http.MethodPost, fmt.Sprintf("/api/past-exams/%d/extract", exam.ID),
			map[string]string{"provider": "deepseek"}), http.StatusAccepted)
	}
	a, b, c, d, e := exams["a"], exams["b"], exams["c"], exams["d"], exams["e"]
	if a.Job == nil || b.Job == nil || a.Waiting != 0 || b.Waiting != 0 || c.Job != nil || c.Waiting != 1 || d.Waiting != 2 || e.Waiting != 3 {
		t.Fatalf("after asking for five: %+v", exams)
	}
	extract := func(id int64) string { return fmt.Sprintf("/api/past-exams/%d/extract", id) }
	refused(t, "asking again for one that waits", p.alice.do(http.MethodPost, extract(c.ID), map[string]string{"provider": "deepseek"}),
		http.StatusConflict, "past_exam_busy")
	// The queue (MaxPending 3 here) still takes a summary.
	summary := p.alice.job(p.course, "deepseek", p.alice.material(p.course, "notes.txt", strings.Repeat("A process is a program in execution. ", 40)))

	stopped := expect[pastExamView](t, p.alice.do(http.MethodDelete, extract(d.ID), nil), http.StatusOK)
	if stopped.Waiting != 0 || stopped.Job != nil {
		t.Errorf("a set taken out of the line: %+v", stopped)
	}
	canceled := expect[pastExamView](t, p.alice.do(http.MethodDelete, extract(b.ID), nil), http.StatusOK)
	if canceled.Job == nil || canceled.Job.Status != "failed" || canceled.Job.Error.Code != "canceled" {
		t.Errorf("a reading canceled in the queue: %+v", canceled.Job)
	}
	byName := func() map[string]pastExamView {
		out := map[string]pastExamView{}
		for _, x := range p.alice.pastOverview(p.course).Exams {
			out[x.Name] = x
		}
		return out
	}
	now := byName()
	if now["c"].Job == nil || now["c"].Waiting != 0 || now["e"].Waiting != 1 || now["d"].Waiting != 0 || now["d"].Job != nil {
		t.Fatalf("after one left the line and one was canceled: c %+v, d %+v, e %+v", now["c"], now["d"], now["e"])
	}

	// The page is not asked again: each reading that ends starts the next,
	// also the one that found the queue full when the first ended.
	release()
	if job := p.alice.await(summary); job.Status != "done" {
		t.Errorf("the summary: %+v", job)
	}
	deadline := time.Now().Add(20 * time.Second)
	for now = byName(); now["e"].Job == nil || now["e"].Job.Status != "done"; now = byName() {
		if time.Now().After(deadline) {
			t.Fatalf("the last set was not read: %+v", now["e"])
		}
		time.Sleep(10 * time.Millisecond)
	}
	for name, questions := range map[string]int{"a": 2, "b": 0, "c": 2, "d": 0, "e": 2} {
		if now[name].Questions != questions || now[name].Waiting != 0 {
			t.Errorf("%s at the end: %d questions, waiting %d", name, now[name].Questions, now[name].Waiting)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(read, " ") != "a c e" {
		t.Errorf("read in the order %v", read)
	}
}

// The marking is written in Korean whatever the language of the question
// (the owner's English exams), and marking again keeps the newer model
// answer: one written in English before is replaced by the Korean one.
func TestPastExamMarkingIsInKorean(t *testing.T) {
	p := newPastEnv(t)
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{{Number: "1", Kind: "essay", Body: "Explain a deadlock.", FromLine: 2, ToLine: 3}}}
	}
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2023"}, "os.pdf", examPDF()), http.StatusCreated)
	question := p.alice.pastRead(exam.ID, "deepseek").Questions[0]
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	answer := func(modelAnswer string) pastAnswerBody {
		t.Helper()
		p.model.grade = func(string) any { return graded{"partial", 50, "피드백", modelAnswer} }
		return expect[pastAnswerBody](t, p.alice.pastAnswer(question.ID, map[string]any{"run_id": run.ID, "answer": "It stops.", "provider": "deepseek"}), http.StatusCreated)
	}
	if first := answer("Processes wait for each other forever."); first.Question.EstAnswer != "Processes wait for each other forever." {
		t.Fatalf("first marking: %+v", first.Question)
	}
	calls := p.model.calls()
	if system := calls[len(calls)-1].System; !strings.Contains(system, "Write in Korean, whatever the language of the question") {
		t.Errorf("the marking is not asked in Korean:\n%s", system)
	}
	again := answer("교착 상태(deadlock): 프로세스들이 서로의 자원을 영원히 기다린다.")
	if again.Question.EstAnswer != "교착 상태(deadlock): 프로세스들이 서로의 자원을 영원히 기다린다." {
		t.Errorf("marking again kept the older model answer: %+v", again.Question)
	}
	if kept := p.alice.pastExam(exam.ID).Questions[0]; kept.EstAnswer != again.Question.EstAnswer {
		t.Errorf("the question keeps %q", kept.EstAnswer)
	}
}
