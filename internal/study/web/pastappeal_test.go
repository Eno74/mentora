package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type appealed struct {
	Decision    string `json:"decision"`
	Result      string `json:"result"`
	Score       int    `json:"score"`
	Reply       string `json:"reply"`
	Feedback    string `json:"feedback"`
	ModelAnswer string `json:"model_answer"`
}

func (c *client) pastAppeal(attemptID int64, body map[string]any) *httptest.ResponseRecorder {
	return c.do(http.MethodPost, fmt.Sprintf("/api/past-attempts/%d/appeals", attemptID), body)
}

// An appeal: the model that marked the answer looks again at the question,
// the exam's answer, the student's answer, the marking, the appeal and the
// pages of the course a search finds, and changes the marking or keeps it
// and says why. The answer is marked as it says from then on, in the
// sitting, the record and the wrong ones; each appeal keeps the marking
// before it. An answer can be appealed again; an appeal never lowers the
// score.
func TestPastExamAppeal(t *testing.T) {
	p := newPastEnv(t)
	material := p.alice.material(p.course, "week3.txt", "Week three: processes.\nA context switch saves the state of one process and loads the state of another.\n"+
		"A process is a program in execution.\n")
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{
			{Number: "1", Kind: "essay", Topic: "Processes", Body: "Explain a context switch.", Answer: "Saving one process's state and loading another's.", FromLine: 2, ToLine: 3},
			{Number: "2", Kind: "ox", Body: "A process is a program in execution.", Answer: "O", FromLine: 4, ToLine: 4},
			{Number: "3", Kind: "essay", Body: "What does a context switch save?", FromLine: 4, ToLine: 4},
		}}
	}
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2023", "kind": "midterm"}, "os.pdf", examPDF()), http.StatusCreated)
	questions := p.alice.pastRead(exam.ID, "deepseek").Questions
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	p.model.grade = func(string) any { return graded{"partial", 50, "It does not say what is loaded.", ""} }
	essay := expect[pastAnswerBody](t, p.alice.pastAnswer(questions[0].ID, map[string]any{"run_id": run.ID, "answer": "It saves the registers and loads the next ones.", "provider": "deepseek"}),
		http.StatusCreated).Attempt
	if essay.Result != "partial" || essay.Provider != "deepseek" || essay.Model == "" || len(essay.Appeals) != 0 {
		t.Fatalf("marked: %+v", essay)
	}

	// Accepted: the marking changes, citing the page it rests on.
	var task string
	p.model.appeal = func(given string) any {
		task = given
		return appealed{"revise", "correct", 100, fmt.Sprintf("다음 문맥(context)도 불러온다고 썼으므로 맞습니다 [#%d].", material),
			fmt.Sprintf("상태를 저장하고 다음 것을 불러온다는 두 부분이 다 있습니다 [#%d].", material), ""}
	}
	before := len(p.model.calls())
	out := expect[pastAnswerBody](t, p.alice.pastAppeal(essay.ID, map[string]any{"reason": "I wrote that the next ones are loaded."}), http.StatusCreated)
	for _, want := range []string{
		"=== question ===\nExplain a context switch.", "=== the exam's own answer ===\nSaving one process's state",
		"=== student's answer ===\nIt saves the registers and loads the next ones.",
		"=== the marking, by a model: partial, 50/100 ===\nIt does not say what is loaded.",
		fmt.Sprintf("=== excerpt [#%d]:", material), "loads the state of another",
		"=== the student's appeal ===\nI wrote that the next ones are loaded.",
	} {
		if !strings.Contains(task, want) {
			t.Errorf("the appeal's task lacks %q:\n%s", want, task)
		}
	}
	calls := p.model.calls()
	if len(calls) != before+1 || calls[len(calls)-1].Model != essay.Model {
		t.Errorf("the appeal was not looked at by the model that marked it: %d calls, model %q, marked by %q", len(calls)-before, calls[len(calls)-1].Model, essay.Model)
	}
	got := out.Attempt
	if got.ID != essay.ID || got.Result != "correct" || got.Score != 100 || got.GradedBy != "model" || !strings.Contains(got.Feedback, "(week3.txt)") ||
		got.InputTokens != essay.InputTokens || len(got.Appeals) != 1 {
		t.Fatalf("after the appeal: %+v", got)
	}
	first := got.Appeals[0]
	if first.Outcome != "accepted" || first.BeforeResult != "partial" || first.BeforeScore != 50 || first.AfterResult != "correct" || first.AfterScore != 100 ||
		first.Reason != "I wrote that the next ones are loaded." || first.Reply != "다음 문맥(context)도 불러온다고 썼으므로 맞습니다 (week3.txt)." ||
		len(first.Refs) != 1 || first.Refs[0].MaterialID != material || first.Model != essay.Model || first.InputTokens == 0 || first.AnswerAfter != "" {
		t.Errorf("the appeal: %+v", first)
	}
	if out.Question.Answer != "Saving one process's state and loading another's." {
		t.Errorf("the exam's own answer changed: %+v", out.Question)
	}
	// The sitting, the record and the wrong ones follow the new marking.
	sitting := expect[pastRunBody](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-runs/%d", run.ID), nil), http.StatusOK)
	if len(sitting.Attempts) != 1 || sitting.Attempts[0].Result != "correct" || len(sitting.Attempts[0].Appeals) != 1 || sitting.Attempts[0].Appeals[0].BeforeScore != 50 {
		t.Errorf("the sitting: %+v", sitting.Attempts)
	}
	if o := p.alice.pastOverview(p.course); o.Correct != 1 || o.Wrong != 0 || o.Runs[0].Correct != 1 {
		t.Errorf("the record after the appeal: %+v", o)
	}

	// Kept: the marking stays and the reply says why. Appealed again, the
	// model is given the appeal before.
	ox := expect[pastAnswerBody](t, p.alice.pastAnswer(questions[1].ID, map[string]any{"run_id": run.ID, "answer": "X"}), http.StatusCreated).Attempt
	refused(t, "an answer marked by comparing, without a model", p.alice.pastAppeal(ox.ID, map[string]any{}), http.StatusConflict, "grader_needed")
	p.model.appeal = func(given string) any {
		task = given
		return appealed{"keep", "correct", 100, fmt.Sprintf("자료가 프로세스를 실행 중인 프로그램이라고 정의하므로 O가 맞습니다 [#%d].", material), "", ""}
	}
	kept := expect[pastAnswerBody](t, p.alice.pastAppeal(ox.ID, map[string]any{"provider": "deepseek"}), http.StatusCreated).Attempt
	if !strings.Contains(task, "=== the marking, by comparing with the exam's answer: wrong, 0/100 ===") || !strings.Contains(task, "=== the student's appeal ===\n(nothing written)") {
		t.Errorf("the task of an appeal without a reason:\n%s", task)
	}
	if kept.Result != "wrong" || kept.Score != 0 || kept.GradedBy != "exact" || len(kept.Appeals) != 1 || kept.Appeals[0].Outcome != "upheld" ||
		kept.Appeals[0].AfterResult != "wrong" || kept.Appeals[0].Reason != "" || !strings.Contains(kept.Appeals[0].Reply, "(week3.txt)") {
		t.Errorf("kept: %+v", kept)
	}
	expect[pastAnswerBody](t, p.alice.pastAppeal(ox.ID, map[string]any{"reason": "그래도 X", "provider": "deepseek"}), http.StatusCreated)
	if !strings.Contains(task, "=== earlier appeal 1: upheld, the marking went from wrong 0/100 to wrong 0/100 ===\nthe student: (nothing written)") {
		t.Errorf("the second appeal is not given the first:\n%s", task)
	}
	wrongOnes := expect[struct {
		Items []struct {
			Attempt pastAttemptView `json:"attempt"`
		} `json:"items"`
	}](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/past-wrong", p.course), nil), http.StatusOK)
	if len(wrongOnes.Items) != 1 || wrongOnes.Items[0].Attempt.ID != ox.ID || len(wrongOnes.Items[0].Attempt.Appeals) != 2 {
		t.Errorf("the wrong ones: %+v", wrongOnes.Items)
	}

	// An appeal never lowers the score: such an answer is refused and nothing changes.
	p.model.appeal = func(string) any { return appealed{"revise", "wrong", 0, "틀렸습니다.", "틀렸습니다.", ""} }
	if rec := p.alice.pastAppeal(essay.ID, map[string]any{"reason": "again"}); rec.Code != http.StatusBadGateway {
		t.Errorf("a lowering revision: %d %s", rec.Code, rec.Body.String())
	}
	sitting = expect[pastRunBody](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-runs/%d", run.ID), nil), http.StatusOK)
	for _, a := range sitting.Attempts {
		if a.ID == essay.ID && (a.Result != "correct" || len(a.Appeals) != 1) {
			t.Errorf("a refused appeal changed the answer: %+v", a)
		}
	}

	// Where the exam gives no answer, a wrong model answer is corrected.
	p.model.grade = func(string) any { return graded{"wrong", 0, "Nothing is saved.", "Nothing."} }
	estimated := expect[pastAnswerBody](t, p.alice.pastAnswer(questions[2].ID, map[string]any{"run_id": run.ID, "answer": "The registers.", "provider": "deepseek"}),
		http.StatusCreated)
	if estimated.Question.EstAnswer != "Nothing." {
		t.Fatalf("estimated: %+v", estimated.Question)
	}
	p.model.appeal = func(given string) any {
		task = given
		return appealed{"revise", "partial", 60, "모범 답안이 틀렸습니다.", "레지스터는 맞고 프로그램 카운터(program counter)가 빠졌습니다.", "레지스터와 프로그램 카운터(program counter)"}
	}
	fixed := expect[pastAnswerBody](t, p.alice.pastAppeal(estimated.Attempt.ID, map[string]any{"reason": "The answer key is wrong."}), http.StatusCreated)
	if !strings.Contains(task, "=== a model answer written earlier by a model, not by the exam ===\nNothing.") {
		t.Errorf("the task of an estimated answer:\n%s", task)
	}
	if fixed.Question.EstAnswer != "레지스터와 프로그램 카운터(program counter)" || fixed.Attempt.ModelAnswer != fixed.Question.EstAnswer ||
		fixed.Attempt.Appeals[0].AnswerBefore != "Nothing." || fixed.Attempt.Appeals[0].AnswerAfter != fixed.Question.EstAnswer || fixed.Attempt.Score != 60 {
		t.Errorf("corrected: %+v\n%+v", fixed.Attempt, fixed.Question)
	}

	// What cannot be appealed.
	refused(t, "a reason that is too long", p.alice.pastAppeal(essay.ID, map[string]any{"reason": strings.Repeat("a", 2_001)}), http.StatusBadRequest, "appeal_too_long")
	self := expect[pastAttemptView](t, p.alice.do(http.MethodPatch, fmt.Sprintf("/api/past-attempts/%d", ox.ID), map[string]string{"result": "correct"}), http.StatusOK)
	if len(self.Appeals) != 2 {
		t.Errorf("marking it oneself drops the appeals from the answer: %+v", self)
	}
	refused(t, "an answer the student marked", p.alice.pastAppeal(ox.ID, map[string]any{"provider": "deepseek"}), http.StatusConflict, "appeal_self_marked")
	empty := expect[pastAnswerBody](t, p.alice.pastAnswer(questions[1].ID, map[string]any{"run_id": run.ID, "answer": ""}), http.StatusCreated).Attempt
	refused(t, "an empty answer", p.alice.pastAppeal(empty.ID, map[string]any{"provider": "deepseek"}), http.StatusConflict, "appeal_empty_answer")
	refused(t, "no such answer", p.alice.pastAppeal(999_999, map[string]any{}), http.StatusNotFound, "not_found")
	// Without the key of the model that marked it, nothing is called.
	if rec := p.alice.do(http.MethodDelete, "/api/keys/deepseek", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete key: %d", rec.Code)
	}
	before = len(p.model.calls())
	refused(t, "an appeal without the key", p.alice.pastAppeal(essay.ID, map[string]any{"provider": "anthropic"}), http.StatusConflict, "key_missing")
	if len(p.model.calls()) != before {
		t.Errorf("a model was called without the key")
	}
}

// One answer is appealed once at a time: a second appeal while the model
// looks at the first is refused; once it is answered, it can be appealed
// again.
func TestPastExamAppealOneAtATime(t *testing.T) {
	p := newPastEnv(t)
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{{Number: "1", Kind: "essay", Body: "Explain a context switch.", Answer: "Saving and loading state.", FromLine: 2, ToLine: 3}}}
	}
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2023"}, "os.pdf", examPDF()), http.StatusCreated)
	q := p.alice.pastRead(exam.ID, "deepseek").Questions[0]
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	answer := expect[pastAnswerBody](t, p.alice.pastAnswer(q.ID, map[string]any{"run_id": run.ID, "answer": "It saves state.", "provider": "deepseek"}),
		http.StatusCreated).Attempt
	looking, done := make(chan struct{}), make(chan struct{})
	p.model.appeal = func(string) any {
		close(looking)
		<-done
		return appealed{"keep", "partial", 50, "유지합니다.", "", ""}
	}
	first := make(chan *httptest.ResponseRecorder)
	go func() { first <- p.alice.pastAppeal(answer.ID, map[string]any{"reason": "one"}) }()
	<-looking
	refused(t, "a second appeal at once", p.alice.pastAppeal(answer.ID, map[string]any{"reason": "two"}), http.StatusConflict, "appeal_running")
	close(done)
	if got := expect[pastAnswerBody](t, <-first, http.StatusCreated).Attempt; len(got.Appeals) != 1 || got.Appeals[0].Reason != "one" {
		t.Fatalf("the first appeal: %+v", got)
	}
	p.model.appeal = func(string) any { return appealed{"keep", "partial", 50, "유지합니다.", "", ""} }
	if got := expect[pastAnswerBody](t, p.alice.pastAppeal(answer.ID, map[string]any{"reason": "three"}), http.StatusCreated).Attempt; len(got.Appeals) != 2 {
		t.Errorf("appealed again: %+v", got)
	}
}

// A practice question's model answer is corrected by an accepted appeal;
// the exam's own answer never is.
func TestPastExamAppealCorrectsAPracticeAnswer(t *testing.T) {
	p := newPastEnv(t)
	p.model.predict = writeAsAsked(t)
	material := p.alice.material(p.course, "week3.txt", "--- page 1 ---\nProcesses.\n--- page 2 ---\nA process is a program in execution. The PCB keeps its state.\n")
	started := expect[pastExamView](t, p.alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-predict", p.course),
		map[string]any{"provider": "deepseek", "material_ids": []int64{material}, "count": 5, "mix": map[string]int{"essay": 1}}), http.StatusAccepted)
	if job := p.alice.await(started.Job.ID); job.Status != "done" {
		t.Fatalf("writing the set: %+v", job)
	}
	q := p.alice.pastExam(started.ID).Questions[0]
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": started.ID})
	p.model.grade = func(string) any { return graded{"wrong", 0, "Not it.", ""} }
	answer := expect[pastAnswerBody](t, p.alice.pastAnswer(q.ID, map[string]any{"run_id": run.ID, "answer": "A process is a running program.", "provider": "deepseek"}),
		http.StatusCreated).Attempt
	var task string
	p.model.appeal = func(given string) any {
		task = given
		return appealed{"revise", "correct", 100, "모범 답안이 너무 좁았습니다 [#999 p.1].", "실행 중인 프로그램이라는 정의가 맞습니다.", "실행 중인 프로그램(program in execution)"}
	}
	out := expect[pastAnswerBody](t, p.alice.pastAppeal(answer.ID, map[string]any{"reason": "자료 2쪽 정의와 같습니다."}), http.StatusCreated)
	if !strings.Contains(task, "=== the model answer written with the question, by a model (check it) ===\n"+q.Answer) {
		t.Errorf("the task of a practice question:\n%s", task)
	}
	if out.Question.Answer != "실행 중인 프로그램(program in execution)" || out.Attempt.Appeals[0].AnswerBefore != q.Answer || out.Attempt.Result != "correct" {
		t.Errorf("corrected: %+v\n%+v", out.Attempt, out.Question)
	}
	// A page it was not given is no citation.
	if reply := out.Attempt.Appeals[0].Reply; reply != "모범 답안이 너무 좁았습니다 ." || len(out.Attempt.Appeals[0].Refs) != 0 {
		t.Errorf("reply: %q %+v", reply, out.Attempt.Appeals[0].Refs)
	}
	if kept := p.alice.pastExam(started.ID).Questions[0]; kept.Answer != out.Question.Answer || kept.Edited {
		t.Errorf("the set keeps %+v", kept)
	}
}

// An accepted appeal changes an answer the AI keeping the memory may have
// read already: it reads it again, as it is marked now, with the appeal. An
// upheld one is not read.
func TestPastExamAppealReachesTheMemory(t *testing.T) {
	p := newPastEnv(t)
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{{Number: "1", Kind: "essay", Topic: "Processes", Body: "Explain a context switch.", Answer: "Saving and loading state.", FromLine: 2, ToLine: 3}}}
	}
	exam := expect[pastExamView](t, p.alice.pastUpload(p.course, map[string]string{"year": "2023", "kind": "midterm"}, "os.pdf", examPDF()), http.StatusCreated)
	q := p.alice.pastRead(exam.ID, "deepseek").Questions[0]
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": exam.ID})
	answer := expect[pastAnswerBody](t, p.alice.pastAnswer(q.ID, map[string]any{"run_id": run.ID, "answer": "It saves state and loads another.", "provider": "deepseek"}),
		http.StatusCreated).Attempt
	var tasks []string
	p.model.memory = func(given string) []map[string]any {
		tasks = append(tasks, given)
		return []map[string]any{}
	}
	p.review()
	if len(tasks) != 1 || !strings.Contains(tasks[0], "marked by a model: partial, 50/100") {
		t.Fatalf("the first review: %q", tasks)
	}
	// Upheld: nothing new to read.
	p.model.appeal = func(string) any { return appealed{"keep", "partial", 50, "유지합니다.", "", ""} }
	expect[pastAnswerBody](t, p.alice.pastAppeal(answer.ID, map[string]any{}), http.StatusCreated)
	p.review()
	if len(tasks) != 1 {
		t.Fatalf("an upheld appeal was read: %q", tasks[1:])
	}
	p.model.appeal = func(string) any {
		return appealed{"revise", "correct", 100, "맞습니다.", "둘 다 썼습니다.", ""}
	}
	expect[pastAnswerBody](t, p.alice.pastAppeal(answer.ID, map[string]any{"reason": "I wrote both."}), http.StatusCreated)
	p.review()
	if len(tasks) != 2 {
		t.Fatalf("the accepted appeal was not read: %d reviews", len(tasks))
	}
	for _, want := range []string{
		fmt.Sprintf("=== past exam answer exam:%d:", answer.ID),
		"first marked partial, 50/100; the student appealed the marking (I wrote both.) and a model marked it again:\nmarked by a model: correct, 100/100",
	} {
		if !strings.Contains(tasks[1], want) {
			t.Errorf("the review lacks %q:\n%s", want, tasks[1])
		}
	}
	p.review()
	if len(tasks) != 2 {
		t.Errorf("the appeal was read twice")
	}
}
