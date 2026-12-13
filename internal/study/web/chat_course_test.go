package web

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"harness/internal/extract/pdftest"
)

// excerptsHead starts the excerpts in the instructions.
const excerptsHead = "Excerpts of the course's other materials and past exam questions, found by searching"

// "과목 전체 참고": a question also brings the pages of the course's other
// materials that match it, after the material on screen and within their
// budget; never those of another course or another user. An answer's
// citations of them are kept, the ones it was given only, and the student
// can turn it off.
func TestChatLooksInTheOtherMaterialsOfTheCourse(t *testing.T) {
	model := &chatModel{}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	stats := alice.course("통계학")
	week6 := alice.pdf(stats, "6주차 표본분포.pdf", pdftest.Text("표본평균의 분포", "표준오차는 표준편차를 루트 n으로 나눈 값이다."))
	week5 := alice.pdf(stats, "5주차 추정.pdf", pdftest.Text("점추정과 구간추정", "신뢰구간은 표본평균에 표준오차의 1.96배를 더하고 뺀다."))
	economics := alice.pdf(alice.course("경제학"), "수요.pdf", pdftest.Text("수요의 신뢰구간은 경제학 비밀이다. 가격 탄력성과 수요 곡선을 다룬다."))
	bobs := bob.pdf(bob.course("통계학"), "밥의 노트.pdf", pdftest.Text("신뢰구간은 밥의 비밀이다. 밥은 통계학을 혼자 공부한다."))
	alice.key("anthropic", testKey("alice"))
	c := &chatEnv{env: e, alice: alice, model: model, material: week6}
	s := c.session(alice, 2)

	model.answers = []string{fmt.Sprintf("표준오차의 1.96배를 더하고 뺍니다 [#%d p.2]. 표준오차는 [p.2]에 있습니다. [#%d p.1] [#%d p.1]", week5, bobs, economics)}
	got := readStream(t, alice.ask(s.ID, map[string]any{"text": "신뢰구간은 어떻게 구해?", "page": 2}))
	if got.answer == nil || got.answer.Status != "done" {
		t.Fatalf("answer: %+v", got)
	}
	system := model.last().System
	mark := fmt.Sprintf("=== excerpt [#%d p.2]: \"5주차 추정.pdf\", page 2, its text ===\n신뢰구간은 표본평균에", week5)
	if !strings.Contains(system, mark) {
		t.Fatalf("no excerpt of week 5 in the instructions:\n%s", system)
	}
	if strings.Index(system, "=== page 2 ===") > strings.Index(system, excerptsHead) {
		t.Error("the excerpts come before the material on screen")
	}
	// Page 1 of week 5 has one word of the question only.
	for _, other := range []string{"밥의 비밀", "경제학 비밀", "점추정과 구간추정"} {
		if strings.Contains(system, other) {
			t.Errorf("the instructions have %q", other)
		}
	}
	want := chatRefView{MaterialID: week5, Name: "5주차 추정.pdf", Page: 2, Source: "material"}
	if !slices.Equal(got.answer.RefCites, []chatRefView{want}) || !slices.Equal(got.answer.Refs, []chatRefView{want}) || !slices.Equal(got.answer.Cites, []int{2}) {
		t.Errorf("refs %+v, cited %+v, cited pages %v", got.answer.Refs, got.answer.RefCites, got.answer.Cites)
	}
	if saved := alice.chat(s.ID).Messages[1]; !slices.Equal(saved.RefCites, []chatRefView{want}) {
		t.Errorf("saved refs %+v", saved.RefCites)
	}

	// Turned off, only the material on screen goes.
	got = readStream(t, alice.ask(s.ID, map[string]any{"text": "신뢰구간은 어떻게 구해?", "page": 2, "course": false}))
	if strings.Contains(model.last().System, excerptsHead) || len(got.answer.Refs) != 0 || len(got.answer.RefCites) != 0 {
		t.Errorf("course off: refs %+v, instructions:\n%s", got.answer.Refs, model.last().System)
	}

	// Bob asks the same in another course of his: nothing of Alice's, nor of his own statistics course.
	bob.key("anthropic", testKey("bob"))
	bobOther := bob.pdf(bob.course("빈 과목"), "빈.pdf", pdftest.Text("이 과목에는 다른 자료가 없다. 빈 과목의 첫 자료이다."))
	bs := expect[chatSessionView](t, bob.do(http.MethodPost, fmt.Sprintf("/api/materials/%d/chats", bobOther), map[string]int{"page": 1}), http.StatusCreated)
	readStream(t, bob.ask(bs.ID, map[string]any{"text": "신뢰구간은 어떻게 구해?", "page": 1}))
	if strings.Contains(model.last().System, excerptsHead) {
		t.Errorf("bob got excerpts of another course:\n%s", model.last().System)
	}
}

// "과목 전체 참고" finds the course's past exam questions too: a question on
// a lecture brings the past questions that have its words, cited as [#Q…]
// and named by their exam and number for their chip; a past exam question
// quoted in its tab brings the course's materials and the other questions
// like it, not itself. Never another user's.
func TestChatFindsTheCoursePastExamQuestions(t *testing.T) {
	model := &chatModel{}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	stats := alice.course("통계학")
	week6 := alice.pdf(stats, "6주차 표본분포.pdf", pdftest.Text("표본평균의 분포", "표준오차는 표준편차를 루트 n으로 나눈 값이다."))
	week5 := alice.pdf(stats, "5주차 추정.pdf", pdftest.Text("점추정과 구간추정", "신뢰구간은 표본평균에 표준오차의 1.96배를 더하고 뺀다."))
	alice.key("anthropic", testKey("alice"))
	exam := alice.pastPaste(stats, map[string]any{"year": 2024, "term": "2", "kind": "final", "text": "3. 신뢰구간 식을 쓰시오.\n4. 신뢰구간의 폭을 설명하시오.\n5. 분산의 정의를 쓰시오.\n"})
	question := func(c *client, examID int64, number, body string) pastQuestionView {
		t.Helper()
		return expect[pastQuestionView](t, c.do(http.MethodPost, fmt.Sprintf("/api/past-exams/%d/questions", examID),
			map[string]any{"number": number, "kind": "essay", "body": body}), http.StatusCreated)
	}
	interval := question(alice, exam.ID, "3", "표본평균과 표준오차로 95% 신뢰구간을 구하는 식을 쓰시오.")
	width := question(alice, exam.ID, "4", "표본 크기가 커지면 신뢰구간의 폭은 어떻게 되는가? 표준오차로 설명하시오.")
	question(alice, exam.ID, "5", "분산의 정의를 쓰시오.")
	bobExam := bob.pastPaste(bob.course("통계학"), map[string]any{"year": 2023, "kind": "midterm", "text": "1. 밥의 문제를 직접 정리했다. 신뢰구간과 표준오차.\n"})
	question(bob, bobExam.ID, "1", "밥의 비밀 신뢰구간 표준오차 문제")

	// On a lecture: the past questions with the words.
	c := &chatEnv{env: e, alice: alice, model: model, material: week6}
	s := c.session(alice, 2)
	model.answers = []string{fmt.Sprintf("기출에도 나왔습니다 [#Q%d].", interval.ID)}
	got := readStream(t, alice.ask(s.ID, map[string]any{"text": "신뢰구간은 표준오차로 어떻게 구해?", "page": 2}))
	system := model.last().System
	if !strings.Contains(system, fmt.Sprintf("=== excerpt [#Q%d]: past exam question \"2024 2학기 기말 3번\" (essay) ===\n표본평균과 표준오차로", interval.ID)) ||
		!strings.Contains(system, fmt.Sprintf("[#Q%d]", width.ID)) {
		t.Fatalf("no past questions in the instructions:\n%s", system)
	}
	if strings.Contains(system, "분산의 정의") || strings.Contains(system, "밥의 비밀") {
		t.Errorf("a past question without the words, or Bob's:\n%s", system)
	}
	want := chatRefView{Name: "2024 2학기 기말 3번", Source: "exam", ExamID: exam.ID, QuestionID: interval.ID}
	if !slices.Equal(got.answer.RefCites, []chatRefView{want}) || !slices.Contains(got.answer.Refs, want) {
		t.Errorf("refs %+v, cited %+v", got.answer.Refs, got.answer.RefCites)
	}

	// In the past exam's tab: the question quoted is not given again, the
	// other one like it and the course's materials are.
	model.answers = []string{"네."}
	readStream(t, alice.ask(s.ID, map[string]any{"text": "이 문제 풀이 방향 알려 줘", "page": 2, "attachments": []map[string]any{
		{"kind": "text", "source": "exam", "page": 0, "text": "[기출 2024 2학기 기말 3번]\n표본평균과 표준오차로 95% 신뢰구간을 구하는 식을 쓰시오."}}}))
	system = model.last().System
	if strings.Contains(system, fmt.Sprintf("[#Q%d]", interval.ID)) || !strings.Contains(system, fmt.Sprintf("[#Q%d]", width.ID)) ||
		!strings.Contains(system, fmt.Sprintf("=== excerpt [#%d p.2]", week5)) {
		t.Errorf("a quoted past question's excerpts:\n%s", system)
	}
}
