package web

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"harness/internal/agent"
	"harness/internal/extract/pdftest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/llm/providers"
)

// chatModel streams scripted answers and keeps every request.
type chatModel struct {
	mu       sync.Mutex
	requests []llm.Request
	answers  []string // the answer of each call in turn; the last one repeats
	fail     int      // the call (from 1) that breaks off with a provider error
	// held, when set, is closed once the first piece of the next answer is
	// out; the answer then waits until it is stopped.
	held chan struct{}
	// Titles are asked for without streaming. title is the reply to each;
	// "" fails the call. beforeTitle, when set, runs as a call comes in.
	title       string
	beforeTitle func()
	titles      []llm.Request
	// The AI keeping the memory is asked without streaming too: memory gives
	// the changes it submits for a task (none when nil).
	memory      func(task string) []map[string]any
	memoryCalls []llm.Request
}

func (m *chatModel) provider(string, string) (llm.Provider, error) { return m, nil }

func (m *chatModel) Complete(_ context.Context, req llm.Request) (*llm.Response, error) {
	if strings.HasPrefix(req.System, "You keep the memory") {
		m.mu.Lock()
		m.memoryCalls = append(m.memoryCalls, req)
		script := m.memory
		m.mu.Unlock()
		changes := []map[string]any{}
		if script != nil {
			changes = script(req.Messages[0].Text)
		}
		return fake.Reply("", fake.Call("m", agent.SubmitTool, map[string]any{"changes": changes})), nil
	}
	m.mu.Lock()
	m.titles = append(m.titles, req)
	reply, hook := m.title, m.beforeTitle
	m.mu.Unlock()
	if hook != nil {
		hook()
	}
	if reply == "" {
		return nil, &llm.Error{Provider: "anthropic", Kind: llm.KindUnavailable, Status: 529}
	}
	return &llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Text: reply}, Stop: llm.StopEnd, Usage: llm.Usage{InputTokens: 50, OutputTokens: 8}}, nil
}

func (m *chatModel) memoryTasks() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, req := range m.memoryCalls {
		out = append(out, req.Messages[0].Text)
	}
	return out
}

func (m *chatModel) titleCalls() []llm.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]llm.Request(nil), m.titles...)
}

func (m *chatModel) Stream(ctx context.Context, req llm.Request, text func(string)) (*llm.Response, error) {
	m.mu.Lock()
	m.requests = append(m.requests, req)
	n := len(m.requests)
	answer := m.answers[min(n, len(m.answers))-1]
	held := m.held
	m.held = nil
	m.mu.Unlock()
	if n == m.fail {
		text("half ")
		return nil, &llm.Error{Provider: "anthropic", Kind: llm.KindUnavailable, Status: 529}
	}
	for i, piece := range strings.SplitAfter(answer, " ") {
		text(piece)
		if i == 0 && held != nil {
			close(held)
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	return &llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Text: answer}, Stop: llm.StopEnd, Usage: llm.Usage{InputTokens: 10, OutputTokens: 5}}, nil
}

func (m *chatModel) last() llm.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.requests[len(m.requests)-1]
}

// turns writes a request's conversation as "role: text" lines.
func turns(req llm.Request) []string {
	var out []string
	for _, m := range req.Messages {
		out = append(out, string(m.Role)+": "+m.Text)
	}
	return out
}

type streamed struct {
	question *chatMessageView
	memory   []memoryChangeView
	text     string
	answer   *chatMessageView
	title    *chatSessionView
	code     string
}

func readStream(t *testing.T, rec *httptest.ResponseRecorder) streamed {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("stream: %d %s: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	var out streamed
	lines := bufio.NewScanner(bytes.NewReader(rec.Body.Bytes()))
	for lines.Scan() {
		var e chatEvent
		if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
			t.Fatalf("event %q: %v", lines.Text(), err)
		}
		switch e.Type {
		case "question":
			out.question = e.Message
		case "memory":
			out.memory = e.Memory
		case "text":
			out.text += e.Text
		case "answer":
			out.answer = e.Message
		case "title":
			out.title = e.Session
		case "error":
			out.code = e.Code
		}
	}
	return out
}

// chatEnv is Alice with a three-page lecture PDF and a model to talk to.
type chatEnv struct {
	*env
	alice    *client
	model    *chatModel
	material int64
}

func newChatEnv(t *testing.T) *chatEnv {
	t.Helper()
	model := &chatModel{answers: []string{"answer"}}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	c := &chatEnv{env: e, alice: e.signIn("alice@example.com"), model: model}
	course := c.alice.course("Statistics")
	c.material = c.alice.pdf(course, "week6.pdf", pdftest.Text(
		"Sampling error\nThe standard error shrinks as the sample grows.",
		"Standard error equals the standard deviation over the square root of n.",
		"Summary of week six.",
	))
	c.alice.key("anthropic", testKey("alice")) // claude-sonnet-5-5: reads pictures
	c.alice.key("deepseek", testKey("alice"))  // deepseek-flash: text only
	return c
}

func (c *chatEnv) session(cl *client, page int) chatSessionView {
	c.t.Helper()
	return expect[chatSessionView](c.t, cl.do(http.MethodPost, fmt.Sprintf("/api/materials/%d/chats", c.material), map[string]int{"page": page}), http.StatusCreated)
}

func (cl *client) ask(sessionID int64, body map[string]any) *httptest.ResponseRecorder {
	if body["provider"] == nil {
		body["provider"] = "anthropic"
	}
	if body["page"] == nil {
		body["page"] = 1
	}
	return cl.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/messages", sessionID), body)
}

type chatDetail struct {
	Session   chatSessionView    `json:"session"`
	Inherited []chatMessageView  `json:"inherited"`
	Messages  []chatMessageView  `json:"messages"`
	Memory    []memoryChangeView `json:"memory"`
}

func (cl *client) chat(sessionID int64) chatDetail {
	cl.e.t.Helper()
	return expect[chatDetail](cl.e.t, cl.do(http.MethodGet, fmt.Sprintf("/api/chats/%d", sessionID), nil), http.StatusOK)
}

func texts(list []chatMessageView) []string {
	out := []string{}
	for _, m := range list {
		out = append(out, m.Text)
	}
	return out
}

func TestChatStreamsAnAnswerFromThePagesAndCitesOnlyPagesItRead(t *testing.T) {
	c := newChatEnv(t)
	c.model.answers = []string{"It falls with the square root of n [p.2], as page one says [p.1][p.2]; see also [p.7]."}
	s := c.session(c.alice, 2)
	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "왜 줄어들어?", "page": 2, "attachments": []map[string]any{
		{"kind": "text", "source": "pdf", "page": 1, "text": "The standard error shrinks as the sample grows."},
	}}))
	if got.question == nil || got.question.Text != "왜 줄어들어?" || len(got.question.Attachments) != 1 || got.question.Attachments[0].Page != 1 {
		t.Fatalf("question: %+v", got.question)
	}
	if got.answer == nil || got.answer.Status != "done" || got.text != got.answer.Text || got.answer.Text != c.model.answers[0] {
		t.Fatalf("answer %+v, streamed %q", got.answer, got.text)
	}
	// Page 7 does not exist, so the model was not given it: no citation.
	if !slices.Equal(got.answer.Cites, []int{2, 1}) || !slices.Equal(got.answer.ReadPages, []int{1, 2, 3}) {
		t.Fatalf("cites %v of read %v", got.answer.Cites, got.answer.ReadPages)
	}
	req := c.model.last()
	if !strings.Contains(req.System, "=== page 2 ===\nStandard error equals") || !strings.Contains(req.System, "The student is on page 2.") {
		t.Errorf("the pages are not in the instructions:\n%s", req.System)
	}
	if q := req.Messages[len(req.Messages)-1].Text; !strings.Contains(q, "selected in the original PDF, page 1") || !strings.Contains(q, "shrinks as the sample grows") || !strings.HasSuffix(q, "왜 줄어들어?") {
		t.Errorf("the question as sent: %q", q)
	}
	detail := c.alice.chat(s.ID)
	if len(detail.Messages) != 2 || detail.Session.Title != "왜 줄어들어?" {
		t.Errorf("saved: %+v", detail)
	}
	// A session started on another page is in the same tree; the newest talk comes first.
	later := c.session(c.alice, 3)
	readStream(t, c.alice.ask(later.ID, map[string]any{"text": "그럼 3쪽은?", "page": 1}))
	list := expect[[]chatSessionView](t, c.alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d/chats", c.material), nil), http.StatusOK)
	if len(list) != 2 || list[0].ID != later.ID || list[0].StartPage != 3 || list[1].ID != s.ID || list[1].StartPage != 2 {
		t.Errorf("sessions of the material: %+v", list)
	}
}

func TestChatQuestionMayQuoteTheConversation(t *testing.T) {
	c := newChatEnv(t)
	c.model.answers = []string{"It is the value f(x) comes near.", "Because the limit looks only near a."}
	s := c.session(c.alice, 1)
	readStream(t, c.alice.ask(s.ID, map[string]any{"text": "극한이 뭐야?"}))

	quote := map[string]any{"kind": "text", "source": "chat", "page": 0, "text": "the value f(x) comes near"}
	refused(t, "quote of a page", c.alice.ask(s.ID, map[string]any{"text": "x", "attachments": []any{
		map[string]any{"kind": "text", "source": "chat", "page": 1, "text": "y"}}}), http.StatusBadRequest, "invalid_attachment")
	refused(t, "picture of the conversation", c.alice.ask(s.ID, map[string]any{"text": "x", "attachments": []any{
		map[string]any{"kind": "image", "source": "chat", "page": 0, "media_type": "image/png", "data": pngPicture(t)}}}),
		http.StatusBadRequest, "invalid_attachment")

	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "왜?", "attachments": []any{quote}}))
	if got.answer == nil || got.answer.Status != "done" {
		t.Fatalf("answer: %+v", got)
	}
	if q := c.model.last().Messages; !strings.Contains(q[len(q)-1].Text, "selected in an earlier message of this conversation:]\n<<<\nthe value f(x) comes near\n>>>") {
		t.Errorf("the question as sent: %q", q[len(q)-1].Text)
	}
	saved := c.alice.chat(s.ID).Messages
	if a := saved[len(saved)-2].Attachments; len(a) != 1 || a[0].Source != "chat" || a[0].Page != 0 || a[0].Text != "the value f(x) comes near" {
		t.Errorf("saved quote: %+v", a)
	}
}

// A part of a past exam's original cut out as a picture (its tab's "영역
// 선택") is a quote of the past exam: of no page of the material.
func TestChatQuestionMayCarryAPartOfAPastExam(t *testing.T) {
	c := newChatEnv(t)
	c.model.answers = []string{"The box is where the loop's body goes."}
	s := c.session(c.alice, 1)
	cut := map[string]any{"kind": "image", "source": "exam", "page": 0, "media_type": "image/png", "data": pngPicture(t)}
	refused(t, "a cut-out of a past exam on a page", c.alice.ask(s.ID, map[string]any{"text": "x", "attachments": []any{
		map[string]any{"kind": "image", "source": "exam", "page": 1, "media_type": "image/png", "data": pngPicture(t)}}}),
		http.StatusBadRequest, "invalid_attachment")
	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "(A)에 뭐가 들어가?", "attachments": []any{cut}}))
	if got.answer == nil || got.answer.Status != "done" {
		t.Fatalf("answer: %+v", got)
	}
	saved := c.alice.chat(s.ID).Messages
	if a := saved[len(saved)-2].Attachments; len(a) != 1 || a[0].Source != "exam" || a[0].Kind != "image" || a[0].Page != 0 {
		t.Errorf("saved cut-out: %+v", a)
	}
}

func pngPicture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestChatPicturesGoOnlyToAModelThatReadsThem(t *testing.T) {
	c := newChatEnv(t)
	s := c.session(c.alice, 1)
	picture := pngPicture(t)
	region := map[string]any{"kind": "image", "source": "pdf", "page": 1, "media_type": "image/png", "data": picture}

	refused(t, "picture to a text-only model", c.alice.ask(s.ID, map[string]any{"text": "이 그림은?", "provider": "deepseek", "attachments": []any{region}}),
		http.StatusUnprocessableEntity, "no_vision")
	if d := c.alice.chat(s.ID); len(d.Messages) != 0 {
		t.Fatalf("a refused question was saved: %+v", d.Messages)
	}
	wrongType := map[string]any{"kind": "image", "source": "pdf", "page": 1, "media_type": "image/jpeg", "data": picture}
	refused(t, "picture of another type than said", c.alice.ask(s.ID, map[string]any{"text": "x", "attachments": []any{wrongType}}), http.StatusBadRequest, "invalid_attachment")

	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "이 그림은?", "attachments": []any{region}}))
	if got.answer == nil || got.answer.Status != "done" {
		t.Fatalf("answer: %+v", got)
	}
	sent := c.model.last().Messages
	if images := sent[len(sent)-1].Images; len(images) != 1 || !bytes.Equal(images[0].Data, picture) || images[0].MediaType != "image/png" {
		t.Fatalf("pictures sent: %d", len(images))
	}
	a := got.question.Attachments[0]
	rec := c.alice.do(http.MethodGet, fmt.Sprintf("/api/chat-attachments/%d", a.ID), nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), picture) {
		t.Fatalf("stored picture: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}

	// The same conversation later on a text-only model: the earlier picture
	// is described, not sent.
	readStream(t, c.alice.ask(s.ID, map[string]any{"text": "다시", "provider": "deepseek"}))
	sent = c.model.last().Messages
	if len(sent[0].Images) != 0 || !strings.Contains(sent[0].Text, "which this model cannot see") {
		t.Errorf("earlier picture to a text-only model: %d pictures, %q", len(sent[0].Images), sent[0].Text)
	}
	keys := expect[[]keyView](t, c.alice.do(http.MethodGet, "/api/keys", nil), http.StatusOK)
	for _, k := range keys {
		if k.Images != (k.Provider == "anthropic") {
			t.Errorf("key %s says images=%v", k.Provider, k.Images)
		}
	}
}

// A branch's questions reach the model with the conversation up to the
// answer it was made at, and still do after the session it came from is
// deleted; the branch then hangs at the top of the tree.
func TestChatBranchContextSurvivesDeletingItsParent(t *testing.T) {
	c := newChatEnv(t)
	c.model.answers = []string{"a1", "a2", "a3", "a4"}
	root := c.session(c.alice, 2)
	a1 := readStream(t, c.alice.ask(root.ID, map[string]any{"text": "q1"})).answer
	readStream(t, c.alice.ask(root.ID, map[string]any{"text": "q2"}))

	branch := expect[chatSessionView](t, c.alice.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/branch", root.ID), map[string]int64{"message_id": a1.ID}), http.StatusCreated)
	if branch.ParentID != root.ID || branch.BranchMessageID != a1.ID || branch.StartPage != 2 {
		t.Fatalf("branch: %+v", branch)
	}
	refused(t, "branch from a question", c.alice.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/branch", root.ID), map[string]int64{"message_id": a1.ID - 1}),
		http.StatusConflict, "not_an_answer")

	readStream(t, c.alice.ask(branch.ID, map[string]any{"text": "q3"}))
	if got := turns(c.model.last()); !slices.Equal(got, []string{"user: q1", "assistant: a1", "user: q3"}) {
		t.Fatalf("branch's first question went with %q", got)
	}

	if rec := c.alice.do(http.MethodDelete, fmt.Sprintf("/api/chats/%d", root.ID), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	refused(t, "read the deleted session", c.alice.do(http.MethodGet, fmt.Sprintf("/api/chats/%d", root.ID), nil), http.StatusNotFound, "not_found")
	d := c.alice.chat(branch.ID)
	if d.Session.ParentID != 0 || !slices.Equal(texts(d.Inherited), []string{"q1", "a1"}) || !slices.Equal(texts(d.Messages), []string{"q3", "a3"}) {
		t.Fatalf("branch after the delete: parent %d, inherited %q, own %q", d.Session.ParentID, texts(d.Inherited), texts(d.Messages))
	}
	readStream(t, c.alice.ask(branch.ID, map[string]any{"text": "q4"}))
	if got := turns(c.model.last()); !slices.Equal(got, []string{"user: q1", "assistant: a1", "user: q3", "assistant: a3", "user: q4"}) {
		t.Fatalf("after the delete the branch's question went with %q", got)
	}
	list := expect[[]chatSessionView](t, c.alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d/chats", c.material), nil), http.StatusOK)
	if len(list) != 1 || list[0].ID != branch.ID {
		t.Errorf("sessions listed: %+v", list)
	}

	// Rename and fold.
	title, folded := "표본 크기 비교", true
	v := expect[chatSessionView](t, c.alice.do(http.MethodPatch, fmt.Sprintf("/api/chats/%d", branch.ID), map[string]any{"title": title, "collapsed": folded}), http.StatusOK)
	if v.Title != title || !v.Named || !v.Collapsed {
		t.Errorf("after rename and fold: %+v", v)
	}
}

// Rewriting the last question, or asking it again for another answer, makes
// a new session beside the old answer: the old conversation stays as it was.
func TestChatLastQuestionIsAskedAgainInANewSession(t *testing.T) {
	c := newChatEnv(t)
	c.model.answers = []string{"a1", "a2", "a2 again", "a2 third", "solo"}
	root := c.session(c.alice, 2)
	first := readStream(t, c.alice.ask(root.ID, map[string]any{"text": "q1"}))
	q1, a1 := first.question, first.answer
	q2 := readStream(t, c.alice.ask(root.ID, map[string]any{"text": "q2", "attachments": []any{
		map[string]any{"kind": "text", "source": "pdf", "page": 2, "text": "standard error"}}})).question
	reask := func(sessionID int64, body map[string]any) *httptest.ResponseRecorder {
		return c.alice.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/reask", sessionID), body)
	}
	retry := func(sessionID int64) streamed {
		return readStream(t, c.alice.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/retry", sessionID), map[string]any{"provider": "anthropic", "page": 2}))
	}

	refused(t, "ask a question that is not the last again", reask(root.ID, map[string]any{"message_id": q1.ID}), http.StatusConflict, "not_last_question")
	refused(t, "ask an answer", reask(root.ID, map[string]any{"message_id": a1.ID}), http.StatusNotFound, "not_found")

	// Rewritten: a branch at the answer before it, with the question's attachment.
	edited := expect[chatSessionView](t, reask(root.ID, map[string]any{"message_id": q2.ID, "text": "q2 rewritten"}), http.StatusCreated)
	if edited.ParentID != root.ID || edited.BranchMessageID != a1.ID || edited.Title != "q2 rewritten" || edited.StartPage != 2 {
		t.Fatalf("rewritten: %+v", edited)
	}
	if got := retry(edited.ID); got.answer == nil || got.answer.Text != "a2 again" {
		t.Fatalf("rewritten question's answer: %+v", got)
	}
	if got := turns(c.model.last()); len(got) != 3 || got[0] != "user: q1" || got[1] != "assistant: a1" || !strings.HasSuffix(got[2], "q2 rewritten") ||
		!strings.Contains(got[2], "standard error") {
		t.Fatalf("rewritten question went with %q", got)
	}
	if d := c.alice.chat(root.ID); !slices.Equal(texts(d.Messages), []string{"q1", "a1", "q2", "a2"}) {
		t.Errorf("the old conversation: %q", texts(d.Messages))
	}
	d := c.alice.chat(edited.ID)
	if !slices.Equal(texts(d.Inherited), []string{"q1", "a1"}) || !slices.Equal(texts(d.Messages), []string{"q2 rewritten", "a2 again"}) ||
		len(d.Messages[0].Attachments) != 1 || d.Messages[0].Attachments[0].Text != "standard error" {
		t.Fatalf("rewritten session: inherited %q, own %+v", texts(d.Inherited), d.Messages)
	}

	// The first question of a branch, asked as it was: beside the branch, from the same answer.
	again := expect[chatSessionView](t, reask(edited.ID, map[string]any{"message_id": d.Messages[0].ID}), http.StatusCreated)
	if again.ParentID != root.ID || again.BranchMessageID != a1.ID || again.Title != "q2 rewritten" {
		t.Fatalf("asked again: %+v", again)
	}
	if got := retry(again.ID); got.answer == nil || got.answer.Text != "a2 third" {
		t.Fatalf("answer asked again: %+v", got)
	}
	if got := turns(c.model.last()); len(got) != 3 || got[1] != "assistant: a1" || !strings.HasSuffix(got[2], "q2 rewritten") {
		t.Fatalf("asked again with %q", got)
	}

	// The first question of a root: a new conversation hanging below it.
	solo := c.session(c.alice, 3)
	only := readStream(t, c.alice.ask(solo.ID, map[string]any{"text": "only"})).question
	refused(t, "rewrite to nothing", reask(solo.ID, map[string]any{"message_id": only.ID, "text": " "}), http.StatusBadRequest, "empty_question")
	beside := expect[chatSessionView](t, reask(solo.ID, map[string]any{"message_id": only.ID}), http.StatusCreated)
	if beside.ParentID != solo.ID || beside.BranchMessageID != 0 || beside.StartPage != 3 {
		t.Fatalf("first question asked again: %+v", beside)
	}
	if d := c.alice.chat(beside.ID); len(d.Inherited) != 0 || !slices.Equal(texts(d.Messages), []string{"only"}) {
		t.Fatalf("first question asked again: inherited %q, own %q", texts(d.Inherited), texts(d.Messages))
	}
}

func TestChatStopKeepsWhatWasWritten(t *testing.T) {
	c := newChatEnv(t)
	c.model.answers = []string{"first second third"}
	held := make(chan struct{})
	c.model.held = held
	s := c.session(c.alice, 1)
	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- c.alice.ask(s.ID, map[string]any{"text": "long one"}) }()
	<-held
	refused(t, "a second question while answering", c.alice.ask(s.ID, map[string]any{"text": "another"}), http.StatusConflict, "chat_busy")
	if rec := c.alice.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/stop", s.ID), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("stop: %d", rec.Code)
	}
	got := readStream(t, <-done)
	if got.answer == nil || got.answer.Status != "stopped" || got.answer.Text != "first " {
		t.Fatalf("stopped answer: %+v", got.answer)
	}
	if d := c.alice.chat(s.ID); len(d.Messages) != 2 || d.Messages[1].Status != "stopped" {
		t.Errorf("saved: %+v", d.Messages)
	}
	// Stopped is an answer: the next question goes on after it.
	readStream(t, c.alice.ask(s.ID, map[string]any{"text": "next"}))
	if got := turns(c.model.last()); len(got) != 3 || !strings.HasPrefix(got[1], "assistant: first") {
		t.Errorf("after a stopped answer: %q", got)
	}
}

func TestChatFailedAnswerIsAnsweredAgain(t *testing.T) {
	c := newChatEnv(t)
	c.model.fail = 1
	c.model.answers = []string{"recovered"}
	s := c.session(c.alice, 1)
	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "q"}))
	if got.answer == nil || got.answer.Status != "failed" || got.answer.Error != "provider_unavailable" || got.answer.Text != "half " {
		t.Fatalf("failed answer: %+v", got.answer)
	}
	again := readStream(t, c.alice.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/retry", s.ID), map[string]any{"provider": "anthropic", "page": 1}))
	if again.question != nil || again.answer == nil || again.answer.Status != "done" || again.answer.Text != "recovered" {
		t.Fatalf("answered again: %+v", again)
	}
	if d := c.alice.chat(s.ID); !slices.Equal(texts(d.Messages), []string{"q", "recovered"}) {
		t.Errorf("saved: %q", texts(d.Messages))
	}
	refused(t, "answer an answered question again", c.alice.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/retry", s.ID), map[string]any{"provider": "anthropic", "page": 1}),
		http.StatusConflict, "nothing_to_answer")
}

func TestIsolationChats(t *testing.T) {
	c := newChatEnv(t)
	bob := c.signIn("bob@example.com")
	s := c.session(c.alice, 1)
	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "mine", "attachments": []any{
		map[string]any{"kind": "image", "source": "pdf", "page": 1, "media_type": "image/png", "data": pngPicture(t)},
	}}))
	bobCourse := bob.course("Bob's")
	bobMaterial := bob.material(bobCourse, "bob.txt", lecture)
	bob.key("anthropic", testKey("bob"))
	bobs := expect[chatSessionView](t, bob.do(http.MethodPost, fmt.Sprintf("/api/materials/%d/chats", bobMaterial), map[string]int{"page": 1}), http.StatusCreated)

	id := s.ID
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"list on her material":  bob.do(http.MethodGet, fmt.Sprintf("/api/materials/%d/chats", c.material), nil),
		"start on her material": bob.do(http.MethodPost, fmt.Sprintf("/api/materials/%d/chats", c.material), map[string]int{"page": 1}),
		"read":                  bob.do(http.MethodGet, fmt.Sprintf("/api/chats/%d", id), nil),
		"ask":                   bob.ask(id, map[string]any{"text": "x"}),
		"answer again":          bob.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/retry", id), map[string]any{"provider": "anthropic", "page": 1}),
		"branch":                bob.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/branch", id), map[string]int64{"message_id": got.answer.ID}),
		"branch into his own":   bob.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/branch", bobs.ID), map[string]int64{"message_id": got.answer.ID}),
		"ask hers again":        bob.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/reask", id), map[string]int64{"message_id": got.question.ID}),
		"ask hers again in his": bob.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/reask", bobs.ID), map[string]int64{"message_id": got.question.ID}),
		"rename":                bob.do(http.MethodPatch, fmt.Sprintf("/api/chats/%d", id), map[string]any{"title": "x"}),
		"stop":                  bob.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/stop", id), nil),
		"delete":                bob.do(http.MethodDelete, fmt.Sprintf("/api/chats/%d", id), nil),
		"read her picture":      bob.do(http.MethodGet, fmt.Sprintf("/api/chat-attachments/%d", got.question.Attachments[0].ID), nil),
	} {
		refused(t, name, rec, http.StatusNotFound, "not_found")
	}
	if d := c.alice.chat(id); len(d.Messages) != 2 || d.Session.Title != "mine" {
		t.Errorf("alice's chat changed: %+v", d)
	}
}

// A local AI CLI answers a question as one task: the conversation and the
// question in its task, the question's picture with it, and the answer in one
// piece. Its failures keep their own reason; turned off, it is refused.
func TestChatOnALocalCLI(t *testing.T) {
	var mu sync.Mutex
	var runs []agent.Input
	var failing atomic.Bool
	delegate := func(provider, model string) agent.Delegate {
		return func(_ context.Context, in agent.Input) (*agent.Result, error) {
			mu.Lock()
			runs = append(runs, in)
			mu.Unlock()
			if failing.Load() {
				return &agent.Result{Steps: 1}, limitReached{}
			}
			return &agent.Result{Value: json.RawMessage(`{"answer":"From the CLI [p.2]."}`), Usage: llm.Usage{InputTokens: 9, OutputTokens: 4}, Steps: 1}, nil
		}
	}
	model := &chatModel{answers: []string{"unused"}}
	e := newEnv(t, func(o *options) {
		o.provider = model.provider
		o.local = []providers.Info{providers.LocalInfo("cli-test", "Test CLI", 200_000)}
		o.delegate = delegate
	})
	alice := e.signIn("alice@example.com")
	course := alice.course("Statistics")
	material := alice.pdf(course, "week6.pdf", pdftest.Text("Sampling error.", "Standard error over the square root of n."))
	c := &chatEnv{env: e, alice: alice, model: model, material: material}
	s := c.session(alice, 2)

	refused(t, "a CLI that is off", alice.ask(s.ID, map[string]any{"text": "q", "provider": "cli-test", "page": 2}), http.StatusConflict, "cli_off")
	expect[keyView](t, alice.do(http.MethodPut, "/api/keys/cli-test", map[string]string{"key": ""}), http.StatusOK)

	alice.key("anthropic", testKey("alice"))
	model.answers = []string{"first answer"}
	readStream(t, alice.ask(s.ID, map[string]any{"text": "first", "page": 2}))
	got := readStream(t, alice.ask(s.ID, map[string]any{"text": "왜?", "provider": "cli-test", "page": 2, "attachments": []any{
		map[string]any{"kind": "image", "source": "pdf", "page": 2, "media_type": "image/png", "data": pngPicture(t)},
	}}))
	if got.answer == nil || got.answer.Status != "done" || got.text != "From the CLI [p.2]." || !slices.Equal(got.answer.Cites, []int{2}) || got.answer.Model != providers.LocalDefaultModel {
		t.Fatalf("answer %+v, text %q", got.answer, got.text)
	}
	mu.Lock()
	run := runs[0]
	mu.Unlock()
	if run.Kind.Name != "chat_answer" || run.Provider != nil || len(run.Images) != 1 ||
		!strings.Contains(run.Kind.System, "=== page 2 ===") || !strings.Contains(run.Task, "--- Student ---\nfirst") ||
		!strings.Contains(run.Task, "first answer") || !strings.Contains(run.Task, "question to answer now:\n\n[The attached picture #1") {
		t.Fatalf("run: kind %s, %d pictures, task:\n%s", run.Kind.Name, len(run.Images), run.Task)
	}

	failing.Store(true)
	failed := readStream(t, alice.ask(s.ID, map[string]any{"text": "again", "provider": "cli-test", "page": 2}))
	if failed.answer == nil || failed.answer.Status != "failed" || failed.answer.Error != "cli_limit" {
		t.Fatalf("failed answer: %+v", failed.answer)
	}
}
