package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/extract/pdftest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
)

type memoryList struct {
	Memories []memoryView       `json:"memories"`
	Auto     bool               `json:"auto"`
	Recent   []memoryChangeView `json:"recent"`
}

// remember adds a memory for a course, or for every course with course 0.
func (c *client) remember(course int64, kind, text string) memoryView {
	c.e.t.Helper()
	return expect[memoryView](c.e.t, c.do(http.MethodPost, "/api/memories", map[string]any{"course_id": course, "kind": kind, "text": text, "enabled": true}), http.StatusCreated)
}

// memories lists the memories of a course, or those for every course with course 0.
func (c *client) memories(course int64) memoryList {
	c.e.t.Helper()
	path := "/api/memories"
	if course != 0 {
		path += fmt.Sprintf("?course=%d", course)
	}
	return expect[memoryList](c.e.t, c.do(http.MethodGet, path, nil), http.StatusOK)
}

func (c *client) memoryAuto(on bool) {
	c.e.t.Helper()
	expect[map[string]bool](c.e.t, c.do(http.MethodPut, "/api/memory-settings", map[string]bool{"auto": on}), http.StatusOK)
}

func memoryTexts(list []memoryView) []string {
	out := []string{}
	for _, m := range list {
		out = append(out, m.Text)
	}
	return out
}

// review runs the AI keeping the memory as if every conversation and every
// past exam sitting had ended.
func (e *env) review() {
	later := time.Now().Add(time.Hour)
	e.svc.ReviewMemories(context.Background(), later, later)
}

func TestMemoriesByScope(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	stats, os := alice.course("Statistics"), alice.course("OS")

	every := alice.remember(0, "style", "  답은   짧게\n해 줘 ")
	if every.Text != "답은 짧게 해 줘" || every.Source != "user" || !every.Enabled || every.Locked || every.CourseID != 0 || every.Kind != "style" {
		t.Fatalf("memory for every course: %+v", every)
	}
	rule := alice.remember(stats, "note_rule", "용어는 영어 병기")
	concept := expect[memoryView](t, alice.do(http.MethodPost, "/api/memories", map[string]any{"course_id": stats, "kind": "concept", "concept": " 표준 오차 ", "level": "confused", "text": "표본분포와 헷갈림", "enabled": true, "locked": true}), http.StatusCreated)
	if concept.Concept != "표준 오차" || concept.Level != "confused" || !concept.Locked || len(concept.Evidence) != 0 {
		t.Fatalf("concept: %+v", concept)
	}
	alice.remember(os, "exam", "자료 밖 내용도 출제")

	if got := memoryTexts(alice.memories(0).Memories); fmt.Sprint(got) != "[답은 짧게 해 줘]" {
		t.Errorf("for every course: %v", got)
	}
	if got := memoryTexts(alice.memories(stats).Memories); fmt.Sprint(got) != "[용어는 영어 병기 표본분포와 헷갈림]" {
		t.Errorf("for Statistics: %v", got)
	}

	// Turned off, locked, changed, moved to every course.
	changed := expect[memoryView](t, alice.do(http.MethodPut, fmt.Sprintf("/api/memories/%d", rule.ID), map[string]any{"course_id": 0, "kind": "other", "text": "표로 정리", "enabled": false, "locked": true}), http.StatusOK)
	if changed.Enabled || !changed.Locked || changed.CourseID != 0 || changed.Kind != "other" || changed.Text != "표로 정리" || changed.CreatedAt != rule.CreatedAt || changed.Source != "user" {
		t.Fatalf("changed: %+v", changed)
	}
	if got := alice.memories(stats).Memories; len(got) != 1 {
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
		{"a concept for every course", map[string]any{"kind": "concept", "concept": "x", "text": "x"}, "invalid_memory"},
		{"a level of no concept", map[string]any{"course_id": stats, "kind": "mistake", "level": "known", "text": "x"}, "invalid_memory"},
		{"no such level", map[string]any{"course_id": stats, "kind": "concept", "level": "half", "text": "x"}, "invalid_memory"},
	} {
		refused(t, c.what, alice.do(http.MethodPost, "/api/memories", c.body), http.StatusBadRequest, c.code)
	}
	refused(t, "no such course", alice.do(http.MethodPost, "/api/memories", map[string]any{"course_id": os + 100, "kind": "other", "text": "x"}), http.StatusNotFound, "not_found")

	// The AI keeps the memory unless told not to.
	if !alice.memories(0).Auto {
		t.Error("the AI does not keep the memory at first")
	}
	alice.memoryAuto(false)
	if alice.memories(stats).Auto {
		t.Error("turned off, still on")
	}

	// A course takes its memories with it.
	expect[struct{}](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/courses/%d", os), nil), http.StatusNoContent)
	refused(t, "a deleted course", alice.do(http.MethodGet, fmt.Sprintf("/api/memories?course=%d", os), nil), http.StatusNotFound, "not_found")
}

// A question that asks to remember or forget something is done at once, by
// the small model, beside the answer, whether the AI keeps the memory by
// itself or not; the change comes in the answer's stream and stays with the
// conversation. Other questions are left for when the conversation ends.
func TestChatRequestToRememberIsDoneAtOnce(t *testing.T) {
	c := newChatEnv(t)
	s := c.session(c.alice, 1)
	var forget int64
	c.model.memory = func(task string) []map[string]any {
		switch {
		case strings.Contains(task, "앞으로 답은 표로 정리해 줘"):
			return []map[string]any{{"op": "add", "id": 0, "scope": "common", "kind": "style", "concept": "", "level": "", "text": "답을 표로 정리해 주길 원함", "evidence": []string{fmt.Sprintf("chat:%d", s.ID)}}}
		case strings.Contains(task, "잊어"):
			return []map[string]any{{"op": "delete", "id": forget, "scope": "common", "kind": "style", "concept": "", "level": "", "text": "", "evidence": []string{}}}
		}
		return nil
	}

	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "표준오차가 뭐야? 앞으로 답은 표로 정리해 줘."}))
	if got.answer == nil || got.answer.Status != "done" {
		t.Fatalf("answer: %+v", got.answer)
	}
	if len(got.memory) != 1 || got.memory[0].Action != "add" || got.memory[0].Kind != "style" || got.memory[0].SessionID != s.ID || got.memory[0].MessageID != got.question.ID {
		t.Fatalf("memory in the stream: %+v", got.memory)
	}
	tasks := c.model.memoryTasks()
	if len(tasks) != 1 || !strings.Contains(tasks[0], "표준오차가 뭐야? 앞으로 답은 표로 정리해 줘.") || !strings.Contains(tasks[0], fmt.Sprintf("(chat:%d)", s.ID)) ||
		!strings.Contains(tasks[0], "=== memory ===\nThis course:\n(nothing yet)\nEvery course:\n(nothing yet)\n=== end of memory ===") {
		t.Fatalf("the memory task: %q", tasks)
	}
	if model := c.model.memoryCalls[0].Model; model != "claude-haiku-5-5" {
		t.Errorf("the memory was kept by %s, want the provider's small model", model)
	}
	list := c.alice.memories(0)
	if len(list.Memories) != 1 || list.Memories[0].Source != "chat" || list.Memories[0].Locked || len(list.Memories[0].Evidence) != 1 ||
		list.Memories[0].Evidence[0].Label != "week6.pdf · 표준오차가 뭐야? 앞으로 답은 표로 정리해 줘." || len(list.Recent) != 1 {
		t.Fatalf("memories: %+v", list)
	}
	forget = list.Memories[0].ID
	if detail := c.alice.chat(s.ID); len(detail.Memory) != 1 || detail.Memory[0].MessageID != got.question.ID {
		t.Errorf("the conversation's memory: %+v", detail.Memory)
	}

	// The next answer is given it; a plain question asks nothing of the memory.
	plain := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "다시 설명해 줄래?"}))
	if plain.memory != nil || len(c.model.memoryTasks()) != 1 {
		t.Errorf("a plain question changed the memory: %+v", plain.memory)
	}
	if sys := c.model.last().System; !strings.Contains(sys, "=== memory ===\nEvery course:\n- [explanations] 답을 표로 정리해 주길 원함\n=== end of memory ===") {
		t.Errorf("the memory in the instructions:\n%s", sys)
	}

	// Done also when the AI does not keep the memory by itself.
	c.alice.memoryAuto(false)
	gone := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "표로 정리해 달라고 한 건 잊어 줘."}))
	if len(gone.memory) != 1 || gone.memory[0].Action != "delete" || gone.memory[0].Text != "답을 표로 정리해 주길 원함" {
		t.Fatalf("forgotten: %+v", gone.memory)
	}
	if list := c.alice.memories(0); len(list.Memories) != 0 || len(list.Recent) != 2 {
		t.Errorf("after forgetting: %+v", list)
	}
}

// When a conversation ends, the AI reads it with the memory as it is and
// keeps what it shows: a concept the student finds confusing, with the
// conversation it came from. It cannot change a locked memory, it reads
// nothing twice, nothing of a conversation going on, and nothing when it is
// turned off.
func TestMemoryIsKeptWhenTheConversationEnds(t *testing.T) {
	c := newChatEnv(t)
	s := c.session(c.alice, 1)
	course := s.CourseID
	locked := expect[memoryView](t, c.alice.do(http.MethodPost, "/api/memories", map[string]any{"course_id": course, "kind": "exam", "text": "기말은 서술형", "enabled": true, "locked": true}), http.StatusCreated)
	c.model.memory = func(task string) []map[string]any {
		return []map[string]any{
			{"op": "add", "id": 0, "scope": "course", "kind": "concept", "concept": "표준오차", "level": "confused", "text": "표준오차와 표준편차를 헷갈려 함", "evidence": []string{fmt.Sprintf("chat:%d", s.ID)}},
			{"op": "delete", "id": locked.ID, "scope": "course", "kind": "exam", "concept": "", "level": "", "text": "", "evidence": []string{}},
			{"op": "update", "id": locked.ID, "scope": "course", "kind": "exam", "concept": "", "level": "", "text": "객관식", "evidence": []string{}},
		}
	}
	readStream(t, c.alice.ask(s.ID, map[string]any{"text": "표준오차가 표준편차랑 같은 거야?"}))
	last := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "아직도 잘 모르겠어. 표준오차가 뭐라고?"})).answer
	if n := len(c.model.memoryTasks()); n != 0 {
		t.Fatalf("the memory was kept during the conversation: %d calls", n)
	}
	// Still going on: nothing is read.
	soon := time.Now().Add(-time.Hour)
	c.svc.ReviewMemories(context.Background(), soon, soon)
	if n := len(c.model.memoryTasks()); n != 0 {
		t.Fatalf("a conversation going on was read: %d calls", n)
	}

	c.review()
	tasks := c.model.memoryTasks()
	if len(tasks) != 1 {
		t.Fatalf("%d memory calls, want 1", len(tasks))
	}
	for _, want := range []string{
		fmt.Sprintf("#%d [exam] 기말은 서술형 (locked)", locked.ID),
		fmt.Sprintf("=== conversation chat:%d:", s.ID),
		"student (on page 1): 표준오차가 표준편차랑 같은 거야?",
		"student (on page 1): 아직도 잘 모르겠어. 표준오차가 뭐라고?",
		"tutor: answer",
	} {
		if !strings.Contains(tasks[0], want) {
			t.Errorf("the task lacks %q:\n%s", want, tasks[0])
		}
	}
	list := c.alice.memories(course)
	if len(list.Memories) != 2 || list.Memories[0].Text != "기말은 서술형" {
		t.Fatalf("memories: %+v", list.Memories)
	}
	concept := list.Memories[1]
	if concept.Kind != "concept" || concept.Concept != "표준오차" || concept.Level != "confused" || concept.Source != "chat" || concept.Locked ||
		len(concept.Evidence) != 1 || concept.Evidence[0].Kind != "chat" || concept.Evidence[0].ID != s.ID || concept.Evidence[0].Material != c.material {
		t.Errorf("the concept: %+v", concept)
	}
	if detail := c.alice.chat(s.ID); len(detail.Memory) != 1 || detail.Memory[0].MessageID != last.ID || detail.Memory[0].Action != "add" {
		t.Errorf("the conversation's memory: %+v", detail.Memory)
	}
	if marks := expect[[]memoryChangeView](t, c.alice.do(http.MethodGet, fmt.Sprintf("/api/chats/%d/memory", s.ID), nil), http.StatusOK); len(marks) != 1 {
		t.Errorf("the conversation's marks: %+v", marks)
	}

	// Read once.
	c.review()
	if n := len(c.model.memoryTasks()); n != 1 {
		t.Errorf("read again: %d calls", n)
	}
	// The next answer about it is given the concept.
	readStream(t, c.alice.ask(s.ID, map[string]any{"text": "표준오차 예를 들어 줘"}))
	if sys := c.model.last().System; !strings.Contains(sys, "- [concept: 표준오차 — confused] 표준오차와 표준편차를 헷갈려 함") || !strings.Contains(sys, "- [exam] 기말은 서술형") {
		t.Errorf("the memory in the instructions:\n%s", sys)
	}
	// Turned off: nothing is read.
	c.alice.memoryAuto(false)
	c.review()
	if n := len(c.model.memoryTasks()); n != 1 {
		t.Errorf("read while off: %d calls", n)
	}
}

// Marked past exam answers are read when the student stops answering: what
// they get wrong becomes a memory, with the question that showed it, and
// marking by a model is given it.
func TestPastExamAnswersShapeTheMemory(t *testing.T) {
	p := newPastEnv(t)
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{
			{Number: "1", Kind: "short", Topic: "Processes", Body: "The call that makes a process.", Answer: "fork", FromLine: 2, ToLine: 3},
			{Number: "2", Kind: "essay", Topic: "Processes", Body: "Explain what fork returns.", Answer: "The child's PID to the parent, 0 to the child.", FromLine: 4, ToLine: 4},
		}}
	}
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2023", "kind": "midterm"}, "os.pdf", examPDF()), http.StatusCreated)
	questions := p.alice.pastRead(exam.ID, "deepseek").Questions
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	wrong := expect[pastAnswerBody](t, p.alice.pastAnswer(questions[0].ID, map[string]any{"run_id": run.ID, "answer": "exec"}), http.StatusCreated)
	if wrong.Attempt.Result != "wrong" || wrong.Attempt.GradedBy != "exact" {
		t.Fatalf("answer: %+v", wrong.Attempt)
	}
	var task string
	p.model.memory = func(given string) []map[string]any {
		task = given
		return []map[string]any{{"op": "add", "id": 0, "scope": "course", "kind": "mistake", "concept": "fork", "level": "", "text": "프로세스를 만드는 호출을 exec로 답함", "evidence": []string{fmt.Sprintf("exam:%d", wrong.Attempt.ID)}}}
	}
	p.review()
	for _, want := range []string{
		fmt.Sprintf("=== past exam answer exam:%d: 2023 중간 1번 (short; topic Processes) ===", wrong.Attempt.ID),
		"question: The call that makes a process.", "the exam's answer: fork", "the student's answer: exec",
		"marked by comparing with the exam's answer: wrong, 0/100",
	} {
		if !strings.Contains(task, want) {
			t.Errorf("the task lacks %q:\n%s", want, task)
		}
	}
	list := p.alice.memories(p.course)
	if len(list.Memories) != 1 || list.Memories[0].Kind != "mistake" || list.Memories[0].Source != "exam" || len(list.Memories[0].Evidence) != 1 {
		t.Fatalf("memories: %+v", list)
	}
	if ref := list.Memories[0].Evidence[0]; ref.Kind != "exam" || ref.ID != questions[0].ID || ref.Exam != exam.ID || ref.Label != "2023 중간 1번" {
		t.Errorf("evidence: %+v", ref)
	}

	var marking string
	p.model.grade = func(task string) any {
		marking = task
		return graded{"partial", 50, "Half.", ""}
	}
	expect[pastAnswerBody](t, p.alice.pastAnswer(questions[1].ID, map[string]any{"run_id": run.ID, "answer": "A PID.", "provider": "deepseek"}), http.StatusCreated)
	if !strings.Contains(marking, "=== memory ===\nThis course:\n- [mistake: fork] 프로세스를 만드는 호출을 exec로 답함\n=== end of memory ===") {
		t.Errorf("the marking was not given the memory:\n%s", marking)
	}
}

// Two accounts: Bob reaches none of Alice's memory, whatever he names, and
// what the AI reads and keeps for one never comes from or goes to the other.
func TestIsolationMemories(t *testing.T) {
	c := newChatEnv(t)
	bob := c.signIn("bob@example.com")
	course := c.alice.course("Mine")
	mine := c.alice.remember(course, "exam", "자료 밖 출제")
	s := c.session(c.alice, 1)
	c.model.memory = func(task string) []map[string]any {
		if strings.Contains(task, "ALICE") {
			return []map[string]any{{"op": "add", "id": 0, "scope": "common", "kind": "profile", "concept": "", "level": "", "text": "앨리스: 통계학과", "evidence": []string{}}}
		}
		// Bob's AI tries Alice's memory by its number.
		return []map[string]any{
			{"op": "delete", "id": mine.ID, "scope": "course", "kind": "exam", "concept": "", "level": "", "text": "", "evidence": []string{}},
			{"op": "add", "id": 0, "scope": "common", "kind": "profile", "concept": "", "level": "", "text": "밥: 경영학과", "evidence": []string{}},
		}
	}
	got := readStream(t, c.alice.ask(s.ID, map[string]any{"text": "ALICE: 내가 통계학과라는 걸 기억해 줘."}))
	if len(got.memory) != 1 {
		t.Fatalf("alice's memory change: %+v", got.memory)
	}
	aliceProfile := c.alice.memories(0).Memories[0]

	bobCourse := bob.course("Bob's")
	bobMaterial := bob.pdf(bobCourse, "bob.pdf", pdftest.Text("Bob's lecture.", "Page two of Bob's lecture."))
	bob.key("anthropic", testKey("bob"))
	bobSession := expect[chatSessionView](t, bob.do(http.MethodPost, fmt.Sprintf("/api/materials/%d/chats", bobMaterial), map[string]int{"page": 1}), http.StatusCreated)
	readStream(t, bob.ask(bobSession.ID, map[string]any{"text": "BOB: 내가 경영학과라는 걸 기억해 줘."}))
	readStream(t, bob.ask(bobSession.ID, map[string]any{"text": "BOB: 2쪽 설명해 줘"}))
	c.review()
	for _, task := range c.model.memoryTasks() {
		if strings.Contains(task, "BOB") && (strings.Contains(task, "ALICE") || strings.Contains(task, "자료 밖 출제") || strings.Contains(task, "통계학과")) {
			t.Errorf("bob's memory call was given alice's:\n%s", task)
		}
	}

	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, fmt.Sprintf("/api/memories?course=%d", course), nil},
		{http.MethodPost, "/api/memories", map[string]any{"course_id": course, "kind": "other", "text": "x"}},
		{http.MethodPut, fmt.Sprintf("/api/memories/%d", mine.ID), map[string]any{"kind": "other", "text": "x"}},
		{http.MethodPut, fmt.Sprintf("/api/memories/%d", aliceProfile.ID), map[string]any{"kind": "profile", "text": "x", "locked": true}},
		{http.MethodDelete, fmt.Sprintf("/api/memories/%d", mine.ID), nil},
		{http.MethodGet, fmt.Sprintf("/api/chats/%d/memory", s.ID), nil},
	} {
		refused(t, "bob: "+r.method+" "+r.path, bob.do(r.method, r.path, r.body), http.StatusNotFound, "not_found")
	}
	bob.memoryAuto(false)
	if got := memoryTexts(bob.memories(0).Memories); fmt.Sprint(got) != "[밥: 경영학과]" {
		t.Errorf("bob's memory: %v", got)
	}
	if list := bob.memories(bobCourse); len(list.Memories) != 0 || len(list.Recent) != 0 {
		t.Errorf("bob's course: %+v", list)
	}
	list := c.alice.memories(course)
	if len(list.Memories) != 1 || list.Memories[0].Text != "자료 밖 출제" || !list.Auto {
		t.Errorf("alice's after bob: %+v", list)
	}
	if got := memoryTexts(c.alice.memories(0).Memories); fmt.Sprint(got) != "[앨리스: 통계학과]" {
		t.Errorf("alice's for every course: %v", got)
	}
}

// What a lecture note or transcript job finds about the exam is kept as a
// memory of the course while the AI keeps the memory.
func TestTranscriptRemarksBecomeExamMemories(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	material := alice.pdf(course, "week1.pdf", osSlides())
	text := "오늘은 프로세스를 봅니다.\n\n이건 자료에 없는 내용인데 시험에 낼 거예요. 잘 들어 두세요.\n\n다음 시간에는 스레드를 봅니다.\n"
	alice.uploadTranscript(material, "class.txt", []byte(text))

	list := alice.memories(course)
	if len(list.Memories) != 1 {
		t.Fatalf("after the upload: %+v", list)
	}
	if m := list.Memories[0]; m.Text != "이건 자료에 없는 내용인데 시험에 낼 거예요." || m.Kind != "exam" || m.Source != "transcript" || m.Locked {
		t.Errorf("memory: %+v", m)
	}
	// The same said again is not kept twice; turned off, nothing is kept.
	alice.uploadTranscript(material, "again.txt", []byte(text))
	alice.memoryAuto(false)
	alice.uploadTranscript(material, "more.txt", []byte("교재에 안 나오는 것도 출제합니다.\n"))
	if list := alice.memories(course); len(list.Memories) != 1 {
		t.Errorf("after more: %+v", list.Memories)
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
