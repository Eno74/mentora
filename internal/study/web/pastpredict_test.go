package web

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

type predictedQuestion struct {
	Kind        string   `json:"kind"`
	Topic       string   `json:"topic"`
	Points      float64  `json:"points"`
	Body        string   `json:"body"`
	Choices     []string `json:"choices"`
	Answer      string   `json:"answer"`
	Explanation string   `json:"explanation"`
	Refs        []string `json:"refs"`
	Similar     []string `json:"similar"`
}

var (
	askedCount = regexp.MustCompile(`Write exactly (\d+) questions:([^\n]*)`)
	askedGroup = regexp.MustCompile(`(\d+) (choice|ox|short|essay|code_output)`)
	givenMark  = regexp.MustCompile(`=== excerpt (\[#\d+ p\.\d+\]):`)
	pastMark   = regexp.MustCompile(`\[(P\d+)\]`)
)

// writeAsAsked plays a model that writes what a run asks for: each question
// cites the first excerpt and the first past question it was given, and one
// cites a page it was not given.
func writeAsAsked(t *testing.T) func(string) any {
	return func(task string) any {
		ask := askedCount.FindStringSubmatch(task)
		if ask == nil {
			t.Errorf("a run without its plan:\n%s", task)
			return map[string]any{"questions": []any{}}
		}
		ref := ""
		if m := givenMark.FindStringSubmatch(task); m != nil {
			ref = m[1]
		}
		similar := []string{}
		if m := pastMark.FindStringSubmatch(task); m != nil {
			similar = append(similar, m[1], "P999999")
		}
		var out []predictedQuestion
		for _, g := range askedGroup.FindAllStringSubmatch(ask[2], -1) {
			var n int
			fmt.Sscan(g[1], &n)
			for range n {
				q := predictedQuestion{Kind: g[2], Topic: "Processes", Points: 2, Body: fmt.Sprintf("%s question %d about processes.", g[2], len(out)+1),
					Choices: []string{}, Explanation: "Because the material says so " + ref + " and [#999999 p.1].", Refs: []string{ref, "[#999999 p.1]"}, Similar: similar}
				switch g[2] {
				case "choice":
					q.Choices, q.Answer = []string{"a program in execution", "a file", "a printer"}, "1"
				case "ox":
					q.Answer = "O"
				case "short":
					q.Answer = "fork | vfork"
				default:
					q.Answer = "A process is a program in execution with its own state."
				}
				out = append(out, q)
			}
		}
		return map[string]any{"questions": out}
	}
}

// Expected questions: the student asks for a set of a scope, a number of
// questions, a mix and a difficulty; it waits in the line, is written from
// the past exams and the scope's pages with the student's key, and each
// question names the pages and the past questions it stands on (only those
// the model was given). The set is solved and marked like a past exam.
func TestPastExamExpectedQuestions(t *testing.T) {
	p := newPastEnv(t)
	p.model.predict = writeAsAsked(t)
	inScope := p.alice.material(p.course, "week3.txt", "--- page 1 ---\nProcesses.\n--- page 2 ---\nA process is a program in execution. The PCB keeps its state.\n")
	outOfScope := p.alice.material(p.course, "week9.txt", "--- page 1 ---\nFile systems and processes of the disk.\n")
	// A past exam whose questions show how the professor asks.
	p.model.read = func(string) any {
		return found{Questions: []foundQuestion{
			{Number: "1", Kind: "choice", Topic: "Processes", Points: 4, Body: "Which one is a process?", Choices: []string{"a program in execution", "a file"}, Answer: "1", FromLine: 1, ToLine: 1},
			{Number: "2", Kind: "essay", Topic: "Processes", Points: 10, Body: "Explain the PCB.", FromLine: 1, ToLine: 1},
		}}
	}
	past := p.alice.pastPaste(p.course, map[string]any{"year": 2024, "kind": "final", "text": "1. Which one is a process?\n2. Explain the PCB."})
	pastQuestions := p.alice.pastRead(past.ID, "deepseek").Questions

	refusedPredict := func(what string, body map[string]any, status int, code string) {
		t.Helper()
		refused(t, what, p.alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-predict", p.course), body), status, code)
	}
	refusedPredict("no question", map[string]any{"provider": "deepseek", "material_ids": []int64{inScope}, "count": 0}, http.StatusBadRequest, "invalid_request")
	refusedPredict("too many questions", map[string]any{"provider": "deepseek", "material_ids": []int64{inScope}, "count": 41}, http.StatusBadRequest, "invalid_request")
	refusedPredict("no scope", map[string]any{"provider": "deepseek", "count": 5}, http.StatusUnprocessableEntity, "invalid_scope")
	refusedPredict("a week the course does not have", map[string]any{"provider": "deepseek", "weeks": []int{7}, "count": 5}, http.StatusUnprocessableEntity, "invalid_scope")
	refusedPredict("an unknown mix", map[string]any{"provider": "deepseek", "material_ids": []int64{inScope}, "count": 5, "mix": map[string]int{"poem": 1}},
		http.StatusBadRequest, "invalid_request")
	refusedPredict("no key", map[string]any{"provider": "openai", "material_ids": []int64{inScope}, "count": 5}, http.StatusConflict, "key_missing")

	// Following the past exams' mix: one choice, one essay of two.
	started := expect[pastExamView](t, p.alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-predict", p.course),
		map[string]any{"provider": "deepseek", "kind": "final", "material_ids": []int64{inScope}, "count": 4, "difficulty": "hard"}), http.StatusAccepted)
	if started.Origin != "generated" || started.Name != "기말 · 자료 1개" || started.Label != "예상 기말 · 자료 1개" || started.Job == nil || len(started.Files) != 0 {
		t.Fatalf("started: %+v", started)
	}
	if !strings.Contains(string(started.Plan), `"mix":{"choice":2,"essay":2}`) || !strings.Contains(string(started.Plan), `"follow_past":true`) ||
		!strings.Contains(string(started.Plan), `"difficulty":"hard"`) {
		t.Errorf("plan: %s", started.Plan)
	}
	if job := p.alice.await(started.Job.ID); job.Status != "done" {
		t.Fatalf("writing the set: %+v", job)
	}
	set := p.alice.pastExam(started.ID)
	if len(set.Questions) != 4 || set.Exam.Job == nil || set.Exam.Job.Questions != 4 || set.Exam.Job.InputTokens == 0 {
		t.Fatalf("written: %+v", set)
	}
	calls := p.model.calls()
	task := calls[len(calls)-1].Messages[0].Text
	for _, want := range []string{"1 past exams, 2 questions.", "[P", "Which one is a process?", "PCB keeps its state", `"difficulty":"hard"`,
		"Write exactly 4 questions: 2 choice; 2 essay;"} {
		if !strings.Contains(task, want) {
			t.Errorf("the task lacks %q:\n%s", want, task)
		}
	}
	if strings.Contains(task, "File systems") {
		t.Errorf("the task has a material outside the scope:\n%s", task)
	}
	first := set.Questions[0]
	if first.Number != "1" || first.Kind != "choice" || first.Answer != "1" || len(first.Choices) != 3 {
		t.Errorf("first: %+v", first)
	}
	// Only what the model was given counts: the page of the scope, the past
	// question of the course.
	if len(first.Refs) != 1 || first.Refs[0].MaterialID != inScope || first.Refs[0].Page < 1 || first.Refs[0].Name != "week3.txt" {
		t.Errorf("refs: %+v", first.Refs)
	}
	if len(first.Similar) != 1 || first.Similar[0].QuestionID != pastQuestions[0].ID || first.Similar[0].ExamID != past.ID ||
		first.Similar[0].Label != "2024 기말" || first.Similar[0].Number != "1" {
		t.Errorf("similar: %+v", first.Similar)
	}
	if len(first.Refs) == 1 && first.Explanation != fmt.Sprintf("Because the material says so (week3.txt p.%d) and .", first.Refs[0].Page) {
		t.Errorf("explanation: %q", first.Explanation)
	}

	// The set is solved like any other: a choice at once, an essay by a
	// model against the answer written with it.
	run := p.alice.pastRun(p.course, map[string]any{"mode": "set", "exam_id": started.ID})
	sitting := expect[pastRunBody](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/past-runs/%d", run.ID), nil), http.StatusOK)
	if run.Title != "예상 기말 · 자료 1개" || sitting.Questions[0].ExamOrigin != "generated" || sitting.Questions[0].Revealed || len(sitting.Questions[0].Refs) != 1 {
		t.Errorf("sitting: %+v %+v", run, sitting.Questions[0])
	}
	choice := expect[pastAnswerBody](t, p.alice.pastAnswer(set.Questions[0].ID, map[string]any{"run_id": run.ID, "answer": "2"}), http.StatusCreated)
	if choice.Attempt.Result != "wrong" || choice.Attempt.GradedBy != "exact" {
		t.Errorf("choice: %+v", choice.Attempt)
	}
	p.model.grade = func(task string) any {
		if !strings.Contains(task, "=== the model answer written with the question, by a model (check it) ===\nA process is a program") || strings.Contains(task, "the exam's own answer") {
			t.Errorf("marking a written question:\n%s", task)
		}
		return graded{"correct", 100, "맞습니다.", ""}
	}
	essay := expect[pastAnswerBody](t, p.alice.pastAnswer(set.Questions[2].ID, map[string]any{"run_id": run.ID, "answer": "A running program.", "provider": "deepseek"}), http.StatusCreated)
	if essay.Attempt.Result != "correct" || essay.Attempt.Estimated {
		t.Errorf("essay: %+v", essay.Attempt)
	}
	// Its wrong ones are among the course's wrong ones.
	wrong := expect[struct {
		Items []struct {
			Question pastSolveQuestion `json:"question"`
		} `json:"items"`
	}](t, p.alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/past-wrong", p.course), nil), http.StatusOK)
	if len(wrong.Items) != 1 || wrong.Items[0].Question.ExamOrigin != "generated" {
		t.Errorf("wrong: %+v", wrong.Items)
	}

	// The student's memory of the course: how well they know a concept goes
	// only with "약한 개념 비중 올리기".
	expect[map[string]any](t, p.alice.do(http.MethodPost, "/api/memories", map[string]any{"course_id": p.course, "kind": "concept",
		"concept": "PCB", "level": "unknown", "text": "PCB에 무엇이 들어가는지 모름", "enabled": true}), http.StatusCreated)

	// A given mix, weak concepts first, and the next set's past questions leave out the written ones.
	mixed := expect[pastExamView](t, p.alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-predict", p.course),
		map[string]any{"provider": "deepseek", "material_ids": []int64{inScope}, "count": 5, "mix": map[string]int{"ox": 1, "short": 1, "code": 0, "choice": 2},
			"weak": true}), http.StatusAccepted)
	if job := p.alice.await(mixed.Job.ID); job.Status != "done" {
		t.Fatalf("the mixed set: %+v", job)
	}
	calls = p.model.calls()
	task = calls[len(calls)-1].Messages[0].Text
	if !strings.Contains(task, "Write exactly 5 questions: 3 choice; 1 ox (true or false); 1 short or blank;") || !strings.Contains(task, "1 past exams, 2 questions.") ||
		!strings.Contains(task, "PCB에 무엇이 들어가는지 모름") || !strings.Contains(task, `"weak_concepts_first":true`) {
		t.Errorf("the mixed set's task:\n%s", task)
	}
	overview := p.alice.pastOverview(p.course)
	if len(overview.Exams) != 3 || overview.Exams[0].ID != past.ID || overview.Exams[1].ID != mixed.ID || overview.Exams[2].ID != started.ID {
		t.Errorf("the list: past exams first, then the written sets, newest first: %+v", overview.Exams)
	}

	// Written again, as a whole: a question alone is not.
	refused(t, "one written question again", p.alice.do(http.MethodPost, fmt.Sprintf("/api/past-exams/%d/extract", started.ID),
		map[string]any{"provider": "deepseek", "question_id": set.Questions[0].ID}), http.StatusBadRequest, "invalid_request")
	again := p.alice.pastRead(started.ID, "deepseek")
	if len(again.Questions) != 4 || again.Questions[0].ID == set.Questions[0].ID {
		t.Errorf("written again: %+v", again.Questions)
	}
	calls = p.model.calls()
	if task = calls[len(calls)-1].Messages[0].Text; strings.Contains(task, "PCB에 무엇이 들어가는지") {
		t.Errorf("a concept's memory went without the option:\n%s", task)
	}

	// Someone else's course or material is not found.
	bob := p.signIn("bob@example.com")
	bob.key("deepseek", testKey("bob"))
	bobCourse := bob.course("Bob's")
	refused(t, "another's course", bob.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-predict", p.course),
		map[string]any{"provider": "deepseek", "material_ids": []int64{inScope}, "count": 3}), http.StatusNotFound, "not_found")
	refused(t, "another's material", bob.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-predict", bobCourse),
		map[string]any{"provider": "deepseek", "material_ids": []int64{inScope}, "count": 3}), http.StatusNotFound, "not_found")
	refused(t, "a material of another course", p.alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/past-predict", p.alice.course("Other")),
		map[string]any{"provider": "deepseek", "material_ids": []int64{outOfScope}, "count": 3}), http.StatusNotFound, "not_found")
}
