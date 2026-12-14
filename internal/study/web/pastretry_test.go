package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type pastWrongBody struct {
	Items   []pastWrongItem `json:"items"`
	Retried []pastWrongItem `json:"retried"`
}

type pastWrongItem struct {
	Question pastSolveQuestion `json:"question"`
	Attempt  pastAttemptView   `json:"attempt"`
}

// A right answer says how it was got: at the first try, on a later try after
// wrong ones (counted over every sitting), or by an appeal. Those right only
// on a later try are listed apart beside the wrong ones, and the AI keeping
// the memory is told so.
func TestPastExamRetriesAreToldApart(t *testing.T) {
	p := newPastEnv(t)
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{
			{Number: "1", Kind: "ox", Topic: "Processes", Body: "A process is a program in execution.", Answer: "O", FromLine: 2, ToLine: 2},
			{Number: "2", Kind: "short", Body: "The call that makes a process.", Answer: "fork", FromLine: 3, ToLine: 3},
			{Number: "3", Kind: "essay", Body: "Explain a context switch.", Answer: "Saving and loading state.", FromLine: 4, ToLine: 4},
		}}
	}
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2023", "kind": "midterm"}, "os.pdf", examPDF()), http.StatusCreated)
	questions := p.alice.pastRead(exam.ID, "deepseek").Questions
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	answer := func(runID int64, q int, given string) pastAttemptView {
		t.Helper()
		return expect[pastAnswerBody](t, p.alice.pastAnswer(questions[q].ID, map[string]any{"run_id": runID, "answer": given, "provider": "deepseek"}), http.StatusCreated).Attempt
	}
	if a := answer(run.ID, 0, "X"); a.Solved != "" || a.Tries != 1 {
		t.Errorf("wrong: %+v", a)
	}
	if a := answer(run.ID, 0, "O"); a.Solved != "retry" || a.Tries != 2 {
		t.Errorf("right on the second try: %+v", a)
	}
	if a := answer(run.ID, 1, "fork"); a.Solved != "first" || a.Tries != 1 {
		t.Errorf("right at once: %+v", a)
	}
	p.model.grade = func(string) any { return graded{"partial", 50, "Half.", ""} }
	essay := answer(run.ID, 2, "It saves state.")
	p.model.appeal = func(string) any { return appealed{"revise", "correct", 100, "맞습니다.", "다 썼습니다.", ""} }
	if a := expect[pastAnswerBody](t, p.alice.pastAppeal(essay.ID, map[string]any{"reason": "both"}), http.StatusCreated).Attempt; a.Solved != "appeal" {
		t.Errorf("made right by an appeal: %+v", a)
	}

	// The sitting reads the same.
	sitting := expect[pastRunBody](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-runs/%d", run.ID), nil), http.StatusOK)
	var got []string
	for _, a := range sitting.Attempts {
		got = append(got, fmt.Sprintf("%s/%d", a.Solved, a.Tries))
	}
	if want := "[/1 retry/2 first/1 appeal/1]"; fmt.Sprint(got) != want {
		t.Errorf("the sitting: %v, want %s", got, want)
	}

	// Another sitting counts the tries before it.
	again := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	answer(again.ID, 1, "exec")
	fixed := answer(again.ID, 1, "fork")
	if fixed.Solved != "retry" || fixed.Tries != 3 {
		t.Errorf("right after a miss in another sitting: %+v", fixed)
	}
	wrongOnes := expect[pastWrongBody](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/past-wrong", p.course), nil), http.StatusOK)
	if len(wrongOnes.Items) != 0 || len(wrongOnes.Retried) != 2 || wrongOnes.Retried[0].Question.Number != "1" || wrongOnes.Retried[0].Attempt.Tries != 2 ||
		wrongOnes.Retried[1].Question.Number != "2" {
		t.Errorf("the wrong ones and the retried: %+v", wrongOnes)
	}
	refused(t, "no wrong one to sit again", p.alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-runs", p.course), map[string]any{"mode": "wrong"}),
		http.StatusUnprocessableEntity, "no_questions")

	// The AI keeping the memory hears that it took tries.
	var task string
	p.model.memory = func(given string) []map[string]any {
		task += given
		return []map[string]any{}
	}
	p.review()
	if !strings.Contains(task, "marked by comparing with the exam's answer: correct, 100/100\nright only on try 2, after answers to this question that were wrong or partly right") {
		t.Errorf("the review is not told of the tries:\n%s", task)
	}
	// Question 1's second answer and question 2's last; not question 2's
	// first, right at once then.
	if n := strings.Count(task, "right only on try"); n != 2 || !strings.Contains(task, "right only on try 3") {
		t.Errorf("tries told %d times, want 2:\n%s", n, task)
	}
}
