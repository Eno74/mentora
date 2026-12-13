package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"harness/internal/study"
)

// After its first answer a session gets a short title from the small model of
// the provider it talks to, made from the question and the start of the
// answer only. Later answers do not rename it.
func TestChatTitleIsMadeAfterTheFirstAnswer(t *testing.T) {
	c := newChatEnv(t)
	c.model.answers = []string{"Because n grows [p.2]. " + strings.Repeat("표본이 커질수록 흩어짐이 줄어든다. ", 60) + "TAIL", "later"}
	c.model.title = "**제목: \"표준오차가 줄어드는 이유\".**\n설명은 생략"
	s := c.session(c.alice, 2)
	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "4번 문제 답 왜 줄어들어? 근데 표본이 커지면 항상 그래?", "page": 2, "attachments": []map[string]any{
		{"kind": "text", "source": "pdf", "page": 1, "text": "The standard error shrinks as the sample grows."},
	}}))
	if got.answer == nil || got.answer.Status != "done" {
		t.Fatalf("answer: %+v", got.answer)
	}
	if got.title == nil || got.title.ID != s.ID || got.title.Title != "표준오차가 줄어드는 이유" || got.title.Named {
		t.Fatalf("title event: %+v", got.title)
	}
	if d := c.alice.chat(s.ID); d.Session.Title != "표준오차가 줄어드는 이유" || d.Session.Named {
		t.Errorf("saved session: %+v", d.Session)
	}

	calls := c.model.titleCalls()
	if len(calls) != 1 {
		t.Fatalf("%d title calls", len(calls))
	}
	req := calls[0]
	if req.Model != "claude-haiku-5-5" || req.System != study.ChatTitleSystem || len(req.Messages) != 1 {
		t.Fatalf("title request: model %q, %d messages, system %q", req.Model, len(req.Messages), req.System)
	}
	prompt := req.Messages[0].Text
	for _, want := range []string{"4번 문제 답 왜 줄어들어?", "The standard error shrinks", "Because n grows [p.2]."} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the title prompt lacks %q:\n%s", want, prompt)
		}
	}
	// Only the start of the answer, and nothing of the material's pages.
	if strings.Contains(prompt, "TAIL") || strings.Contains(prompt, "Standard error equals") || strings.Contains(prompt, "Summary of week six") {
		t.Errorf("the title prompt carries too much:\n%s", prompt)
	}

	again := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "그럼 3쪽은?", "page": 3}))
	if again.title != nil || len(c.model.titleCalls()) != 1 || c.alice.chat(s.ID).Session.Title != "표준오차가 줄어드는 이유" {
		t.Errorf("a later answer renamed the session: %+v, %d title calls", again.title, len(c.model.titleCalls()))
	}
}

// A name the student gave stays: given before the first question, or while
// the title was being made.
func TestChatTitleKeepsTheStudentsName(t *testing.T) {
	c := newChatEnv(t)
	c.model.title = "표준오차"
	rename := func(id int64, title string) {
		t.Helper()
		expect[chatSessionView](t, c.alice.do(http.MethodPatch, fmt.Sprintf("/api/chats/%d", id), map[string]any{"title": title}), http.StatusOK)
	}

	before := c.session(c.alice, 1)
	rename(before.ID, "내가 지은 이름")
	got := readStream(t, c.alice.ask(before.ID, map[string]any{"text": "q"}))
	if got.title != nil || len(c.model.titleCalls()) != 0 {
		t.Errorf("a named session was titled: %+v, %d calls", got.title, len(c.model.titleCalls()))
	}
	if d := c.alice.chat(before.ID); d.Session.Title != "내가 지은 이름" || !d.Session.Named {
		t.Errorf("named before: %+v", d.Session)
	}

	during := c.session(c.alice, 1)
	c.model.beforeTitle = func() { rename(during.ID, "도중에 지은 이름") }
	got = readStream(t, c.alice.ask(during.ID, map[string]any{"text": "q"}))
	if got.title != nil || len(c.model.titleCalls()) != 1 {
		t.Errorf("titled over the student's name: %+v, %d calls", got.title, len(c.model.titleCalls()))
	}
	if d := c.alice.chat(during.ID); d.Session.Title != "도중에 지은 이름" || !d.Session.Named {
		t.Errorf("named while titling: %+v", d.Session)
	}
}

// When no title comes, the first question stays the name, and the key is not
// marked as failing for it.
func TestChatTitleFallsBackToTheFirstQuestion(t *testing.T) {
	for name, reply := range map[string]string{
		"provider error": "",
		"empty reply":    "\"\" .",
		"no title":       strings.Repeat("이 대화는 표준오차에 관한 긴 설명입니다 ", 4),
	} {
		t.Run(name, func(t *testing.T) {
			c := newChatEnv(t)
			c.model.title = reply
			s := c.session(c.alice, 1)
			got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "4번 문제 답 컴파일 에러지?"}))
			if got.answer == nil || got.answer.Status != "done" || got.title != nil || len(c.model.titleCalls()) != 1 {
				t.Fatalf("answer %+v, title %+v, %d title calls", got.answer, got.title, len(c.model.titleCalls()))
			}
			if d := c.alice.chat(s.ID); d.Session.Title != "4번 문제 답 컴파일 에러지?" || d.Session.Named {
				t.Errorf("session: %+v", d.Session)
			}
			for _, k := range expect[[]keyView](t, c.alice.do(http.MethodGet, "/api/keys", nil), http.StatusOK) {
				if k.Problem != "" {
					t.Errorf("key %s marked: %q", k.Provider, k.Problem)
				}
			}
		})
	}
}

// A failed first answer gets no title; the answer given again does. A branch
// is "갈래: " and its parent's title until its own first answer, then gets a
// title of its own conversation, without what it inherited.
func TestChatTitleAfterARetryAndInABranch(t *testing.T) {
	c := newChatEnv(t)
	c.model.fail = 1
	c.model.answers = []string{"a1", "a2"}
	c.model.title = "극한의 정의"
	root := c.session(c.alice, 1)
	if got := readStream(t, c.alice.ask(root.ID, map[string]any{"text": "극한이 뭐야?"})); got.title != nil || len(c.model.titleCalls()) != 0 {
		t.Fatalf("a failed answer was titled: %+v", got.title)
	}
	again := readStream(t, c.alice.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/retry", root.ID), map[string]any{"provider": "anthropic", "page": 1}))
	if again.title == nil || again.title.Title != "극한의 정의" {
		t.Fatalf("answered again: %+v", again.title)
	}

	branch := expect[chatSessionView](t, c.alice.do(http.MethodPost, fmt.Sprintf("/api/chats/%d/branch", root.ID), map[string]int64{"message_id": again.answer.ID}), http.StatusCreated)
	if branch.Title != "갈래: 극한의 정의" {
		t.Fatalf("new branch: %q", branch.Title)
	}
	c.model.title = "좌극한과 우극한"
	got := readStream(t, c.alice.ask(branch.ID, map[string]any{"text": "왼쪽에서 다가가면?"}))
	if got.title == nil || got.title.ID != branch.ID || got.title.Title != "좌극한과 우극한" {
		t.Fatalf("branch title: %+v", got.title)
	}
	calls := c.model.titleCalls()
	if prompt := calls[len(calls)-1].Messages[0].Text; strings.Contains(prompt, "극한이 뭐야?") || !strings.Contains(prompt, "왼쪽에서 다가가면?") {
		t.Errorf("branch title prompt:\n%s", prompt)
	}
}
