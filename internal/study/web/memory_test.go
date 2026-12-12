package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"harness/internal/llm"
	"harness/internal/llm/fake"
)

type memoryList struct {
	Memories    []memoryView           `json:"memories"`
	Suggestions []memorySuggestionView `json:"suggestions"`
}

// remember adds a memory for a course, or for every course with course 0.
func (c *client) remember(course int64, kind, text string) memoryView {
	c.e.t.Helper()
	return expect[memoryView](c.e.t, c.do(http.MethodPost, "/api/memories", map[string]any{"course_id": course, "kind": kind, "text": text, "enabled": true}), http.StatusCreated)
}

// memories lists the memories and suggestions of a course, or those for every course with course 0.
func (c *client) memories(course int64) memoryList {
	c.e.t.Helper()
	path := "/api/memories"
	if course != 0 {
		path += fmt.Sprintf("?course=%d", course)
	}
	return expect[memoryList](c.e.t, c.do(http.MethodGet, path, nil), http.StatusOK)
}

func memoryTexts(list []memoryView) []string {
	out := []string{}
	for _, m := range list {
		out = append(out, m.Text)
	}
	return out
}

func TestMemoriesByScope(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	stats, os := alice.course("Statistics"), alice.course("OS")

	every := alice.remember(0, "other", "  답은   짧게\n해 줘 ")
	if every.Text != "답은 짧게 해 줘" || every.Source != "user" || !every.Enabled || every.CourseID != 0 {
		t.Fatalf("memory for every course: %+v", every)
	}
	rule := alice.remember(stats, "note_rule", "용어는 영어 병기")
	alice.remember(os, "exam", "자료 밖 내용도 출제")

	if got := memoryTexts(alice.memories(0).Memories); fmt.Sprint(got) != "[답은 짧게 해 줘]" {
		t.Errorf("for every course: %v", got)
	}
	if got := memoryTexts(alice.memories(stats).Memories); fmt.Sprint(got) != "[용어는 영어 병기]" {
		t.Errorf("for Statistics: %v", got)
	}

	// Turned off, changed, moved to every course.
	changed := expect[memoryView](t, alice.do(http.MethodPut, fmt.Sprintf("/api/memories/%d", rule.ID), map[string]any{"course_id": 0, "kind": "other", "text": "표로 정리", "enabled": false}), http.StatusOK)
	if changed.Enabled || changed.CourseID != 0 || changed.Kind != "other" || changed.Text != "표로 정리" || changed.CreatedAt != rule.CreatedAt || changed.Source != "user" {
		t.Fatalf("changed: %+v", changed)
	}
	if got := alice.memories(stats).Memories; len(got) != 0 {
		t.Errorf("Statistics after the move: %+v", got)
	}
	expect[struct{}](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/memories/%d", changed.ID), nil), http.StatusNoContent)
	refused(t, "deleted twice", alice.do(http.MethodDelete, fmt.Sprintf("/api/memories/%d", changed.ID), nil), http.StatusNotFound, "not_found")

	for _, c := range []struct {
		what string
		body map[string]any
		code string
	}{
		{"empty", map[string]any{"kind": "other", "text": " \n "}, "empty_memory"},
		{"too long", map[string]any{"kind": "other", "text": strings.Repeat("가", 501)}, "memory_too_long"},
		{"unknown kind", map[string]any{"kind": "mood", "text": "x"}, "invalid_memory"},
	} {
		refused(t, c.what, alice.do(http.MethodPost, "/api/memories", c.body), http.StatusBadRequest, c.code)
	}
	refused(t, "no such course", alice.do(http.MethodPost, "/api/memories", map[string]any{"course_id": os + 100, "kind": "other", "text": "x"}), http.StatusNotFound, "not_found")

	// A course takes its memories with it.
	expect[struct{}](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/courses/%d", os), nil), http.StatusNoContent)
	refused(t, "a deleted course", alice.do(http.MethodGet, fmt.Sprintf("/api/memories?course=%d", os), nil), http.StatusNotFound, "not_found")
}

func TestIsolationMemories(t *testing.T) {
	c := newChatEnv(t)
	bob := c.signIn("bob@example.com")
	course := c.alice.course("Mine")
	mine := c.alice.remember(course, "exam", "자료 밖 출제")
	s := c.session(c.alice, 1)
	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "앞으로 답은 표로 정리해 줘."}))
	if got.suggestion == nil {
		t.Fatal("no suggestion")
	}
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, fmt.Sprintf("/api/memories?course=%d", course), nil},
		{http.MethodPost, "/api/memories", map[string]any{"course_id": course, "kind": "other", "text": "x"}},
		{http.MethodPut, fmt.Sprintf("/api/memories/%d", mine.ID), map[string]any{"kind": "other", "text": "x"}},
		{http.MethodDelete, fmt.Sprintf("/api/memories/%d", mine.ID), nil},
		{http.MethodPost, fmt.Sprintf("/api/memory-suggestions/%d/accept", got.suggestion.ID), map[string]any{"kind": "other", "text": "x"}},
		{http.MethodDelete, fmt.Sprintf("/api/memory-suggestions/%d", got.suggestion.ID), nil},
	} {
		refused(t, "bob: "+r.method+" "+r.path, bob.do(r.method, r.path, r.body), http.StatusNotFound, "not_found")
	}
	if list := bob.memories(0); len(list.Memories)+len(list.Suggestions) != 0 {
		t.Errorf("bob sees %+v", list)
	}
	if list := c.alice.memories(course); len(list.Memories) != 1 || list.Memories[0].Text != "자료 밖 출제" {
		t.Errorf("alice's after bob: %+v", list)
	}
}

// Asking the chat to keep something in mind proposes a memory; only accepting
// it makes it one that the next answers are given. The course's memories come
// before those for every course.
func TestChatSuggestionIsKeptOnlyWhenAccepted(t *testing.T) {
	c := newChatEnv(t)
	if start := c.alice.memories(0); len(start.Memories)+len(start.Suggestions) != 0 {
		t.Fatalf("at the start: %+v", start)
	}
	s := c.session(c.alice, 1)
	courseID := s.CourseID

	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "표준오차가 뭐야? 앞으로 답은 표로 정리해 줘."}))
	sg := got.suggestion
	if sg == nil || sg.Text != "앞으로 답은 표로 정리해 줘." || sg.Kind != "other" || sg.Source != "chat" || sg.CourseID != courseID || sg.Origin != "week6.pdf" {
		t.Fatalf("suggestion: %+v", sg)
	}
	if got.answer == nil || got.answer.Status != "done" {
		t.Fatalf("answer: %+v", got.answer)
	}
	if list := c.alice.memories(courseID); len(list.Memories) != 0 || len(list.Suggestions) != 1 {
		t.Fatalf("before accepting: %+v", list)
	}
	if sys := c.model.last().System; strings.Contains(sys, "=== memory ===\n") {
		t.Fatalf("a suggestion was given to the model:\n%s", sys)
	}
	// The same words again are not proposed twice; a plain question proposes nothing.
	if again := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "앞으로 답은 표로 정리해 줘."})); again.suggestion != nil {
		t.Errorf("proposed twice: %+v", again.suggestion)
	}
	if plain := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "앞으로 배울 내용은 뭐야?"})); plain.suggestion != nil {
		t.Errorf("proposed from a plain question: %+v", plain.suggestion)
	}

	// Accepted for every course, in the student's words.
	kept := expect[memoryView](t, c.alice.do(http.MethodPost, fmt.Sprintf("/api/memory-suggestions/%d/accept", sg.ID), map[string]any{"course_id": 0, "kind": "other", "text": "답은 표로 정리"}), http.StatusCreated)
	if kept.Source != "chat" || kept.CourseID != 0 || kept.Text != "답은 표로 정리" || !kept.Enabled {
		t.Fatalf("accepted: %+v", kept)
	}
	refused(t, "accepted twice", c.alice.do(http.MethodPost, fmt.Sprintf("/api/memory-suggestions/%d/accept", sg.ID), map[string]any{"kind": "other", "text": "x"}), http.StatusNotFound, "not_found")
	if list := c.alice.memories(courseID); len(list.Suggestions) != 0 {
		t.Errorf("suggestions after accepting: %+v", list.Suggestions)
	}
	c.alice.remember(courseID, "exam", "이 과목은 자료 밖도 출제")
	off := c.alice.remember(courseID, "other", "꺼 둔 메모리")
	expect[memoryView](t, c.alice.do(http.MethodPut, fmt.Sprintf("/api/memories/%d", off.ID), map[string]any{"course_id": courseID, "kind": "other", "text": off.Text, "enabled": false}), http.StatusOK)

	readStream(t, c.alice.ask(s.ID, map[string]any{"text": "다시 설명해 줄래?"}))
	want := "=== memory ===\nThis course:\n- [exam] 이 과목은 자료 밖도 출제\nEvery course:\n- [preference] 답은 표로 정리\n=== end of memory ==="
	if sys := c.model.last().System; !strings.Contains(sys, want) || strings.Contains(sys, "꺼 둔") {
		t.Errorf("the memory in the instructions:\n%s", sys)
	}

	// Declined: gone, and nothing remembered.
	next := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "이건 기억해 둬: 시험은 서술형이야"})).suggestion
	if next == nil || next.Kind != "exam" {
		t.Fatalf("second suggestion: %+v", next)
	}
	expect[struct{}](t, c.alice.do(http.MethodDelete, fmt.Sprintf("/api/memory-suggestions/%d", next.ID), nil), http.StatusNoContent)
	if list := c.alice.memories(courseID); len(list.Suggestions) != 0 || len(list.Memories) != 2 {
		t.Errorf("after declining: %+v", list)
	}
}

// A transcript in which the professor talks about questions from outside the
// material proposes that as a memory of the course, found by its words.
func TestTranscriptUploadSuggestsOffMaterialRemarks(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	material := alice.pdf(course, "week1.pdf", osSlides())
	text := "오늘은 프로세스를 봅니다.\n\n이건 자료에 없는 내용인데 시험에 낼 거예요. 잘 들어 두세요.\n\n다음 시간에는 스레드를 봅니다.\n"
	v := alice.uploadTranscript(material, "class.txt", []byte(text))

	list := alice.memories(course)
	if len(list.Memories) != 0 || len(list.Suggestions) != 1 {
		t.Fatalf("after the upload: %+v", list)
	}
	if sg := list.Suggestions[0]; sg.Text != "이건 자료에 없는 내용인데 시험에 낼 거예요." || sg.Kind != "exam" || sg.Source != "transcript" || sg.Origin != v.Name {
		t.Errorf("suggestion: %+v", sg)
	}
}

// Reading a syllabus is given the memories about the exam and the other
// preferences, not the note rules.
func TestSyllabusReadingIsGivenTheMemory(t *testing.T) {
	var mu sync.Mutex
	var tasks []string
	e := newEnv(t, func(o *options) {
		o.provider = func(name, key string) (llm.Provider, error) {
			read, _ := syllabusModel(name, key)
			return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
				mu.Lock()
				tasks = append(tasks, req.Messages[0].Text)
				mu.Unlock()
				return read.Complete(ctx, req)
			}), nil
		}
	})
	alice := e.signIn("alice@example.com")
	alice.key("anthropic", testKey("alice"))
	course := alice.course("OS")
	alice.remember(course, "exam", "기말은 누적 범위")
	alice.remember(course, "note_rule", "용어는 영어 병기")
	alice.remember(0, "other", "날짜는 학사 일정 기준")

	alice.extract(course, "Operating Systems\nmidterm: 2026-04-20\n")
	mu.Lock()
	defer mu.Unlock()
	want := "=== memory ===\nThis course:\n- [exam] 기말은 누적 범위\nEvery course:\n- [preference] 날짜는 학사 일정 기준\n=== end of memory ==="
	if len(tasks) != 1 || !strings.Contains(tasks[0], want) || strings.Contains(tasks[0], "영어 병기") {
		t.Fatalf("the task: %q", tasks)
	}
}
