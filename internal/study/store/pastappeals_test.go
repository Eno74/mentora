package store

import (
	"context"
	"errors"
	"os"
	"testing"
)

// An appeal is kept with the marking before and after it; accepted, it
// marks the answer again and corrects a model answer a model wrote. Another
// user reaches neither the answer nor its appeals. The rollback of 034 takes
// the appeals away and leaves the answers as they were marked last; applying
// 034 again starts with none.
func TestPastAppealsAndTheirRollback(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	c, _ := alice.CreateCourse(ctx, "OS")
	exam := pastExamOf(t, alice, c.ID, "exam")
	if err := alice.ReplacePastQuestions(ctx, exam.ID, []PastQuestion{
		{Number: "1", Kind: "essay", Body: "one", Choices: []string{}},
		{Number: "2", Kind: "essay", Body: "two", Answer: "the exam's", Choices: []string{}},
	}, sameNumber); err != nil {
		t.Fatal(err)
	}
	questions, err := alice.PastQuestions(ctx, exam.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.SetPastEstimate(ctx, questions[0].ID, "old"); err != nil {
		t.Fatal(err)
	}
	run, err := alice.CreatePastRun(ctx, c.ID, PastRun{Mode: "set", ExamID: exam.ID, Title: "t", Questions: []int64{questions[0].ID, questions[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	estimated, err := alice.AddPastAttempt(ctx, PastAttempt{RunID: run.ID, QuestionID: questions[0].ID, Answer: "x", Result: "wrong", GradedBy: "model", Estimated: true,
		ModelAnswer: "old", Provider: "deepseek", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	own, err := alice.AddPastAttempt(ctx, PastAttempt{RunID: run.ID, QuestionID: questions[1].ID, Answer: "y", Result: "partial", Score: 40, GradedBy: "exact"})
	if err != nil {
		t.Fatal(err)
	}

	a, p, err := alice.AppealPastAttempt(ctx, PastAppeal{AttemptID: estimated.ID, Reason: "r", Outcome: "accepted", BeforeResult: "wrong", Reply: "ok",
		AnswerBefore: "old", AnswerAfter: "new", Refs: []ChatRef{}}, PastAttempt{Result: "correct", Score: 100, Feedback: "f", Provider: "deepseek", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Result != "correct" || a.Score != 100 || a.Feedback != "f" || a.GradedBy != "model" || a.ModelAnswer != "new" ||
		p.AfterResult != "correct" || p.AfterScore != 100 || p.BeforeResult != "wrong" || p.Outcome != "accepted" {
		t.Errorf("accepted: %+v %+v", a, p)
	}
	if q, _, _ := alice.PastQuestion(ctx, questions[0].ID); q.EstAnswer != "new" || q.Answer != "" || q.Edited {
		t.Errorf("the estimate: %+v", q)
	}
	// The exam's own answer as such is the service's to keep: an upheld
	// appeal changes nothing of the answer.
	a, p, err = alice.AppealPastAttempt(ctx, PastAppeal{AttemptID: own.ID, Outcome: "upheld", BeforeResult: "partial", BeforeScore: 40, Reply: "no"},
		PastAttempt{Result: "correct", Score: 100})
	if err != nil || a.Result != "partial" || a.Score != 40 || a.GradedBy != "exact" || p.AfterResult != "partial" || p.AfterScore != 40 {
		t.Errorf("upheld: %+v %+v %v", a, p, err)
	}
	if q, _, _ := alice.PastQuestion(ctx, questions[1].ID); q.Answer != "the exam's" {
		t.Errorf("the exam's answer: %+v", q)
	}
	appeals, err := alice.PastAppeals(ctx, []int64{estimated.ID, own.ID})
	if err != nil || len(appeals[estimated.ID]) != 1 || len(appeals[own.ID]) != 1 {
		t.Errorf("alice's appeals: %+v %v", appeals, err)
	}
	if list, err := alice.MemoryAppeals(ctx, appeals[estimated.ID][0].ID, 10); err != nil || len(list) != 1 || list[0].Outcome != "upheld" {
		t.Errorf("appeals after the first: %+v %v", list, err)
	}

	// Bob.
	if _, err := bob.PastAttempt(ctx, estimated.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob reads alice's answer: %v", err)
	}
	if _, _, err := bob.AppealPastAttempt(ctx, PastAppeal{AttemptID: estimated.ID, Outcome: "accepted", BeforeResult: "correct", BeforeScore: 100, AnswerAfter: "bob's"},
		PastAttempt{Result: "wrong"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob appeals alice's answer: %v", err)
	}
	if got, err := bob.PastAppeals(ctx, []int64{estimated.ID, own.ID}); err != nil || len(got) != 0 {
		t.Errorf("bob reads alice's appeals: %+v %v", got, err)
	}
	if list, err := bob.MemoryAppeals(ctx, 0, 10); err != nil || len(list) != 0 {
		t.Errorf("bob's memory reads alice's appeals: %+v %v", list, err)
	}
	if a, _ := alice.PastAttempt(ctx, estimated.ID); a.Result != "correct" {
		t.Errorf("alice's answer after bob: %+v", a)
	}
	if q, _, _ := alice.PastQuestion(ctx, questions[0].ID); q.EstAnswer != "new" {
		t.Errorf("alice's estimate after bob: %+v", q)
	}
	if err := alice.MemoryRead(ctx, 0, 0, appeals[own.ID][0].ID); err != nil {
		t.Fatal(err)
	}
	if st, err := alice.MemoryState(ctx); err != nil || st.AppealSeen != appeals[own.ID][0].ID {
		t.Errorf("alice's memory state: %+v %v", st, err)
	}

	rollback, err := os.ReadFile("rollback/034_past_appeals.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(string(rollback)); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	var tables, columns, applied int
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM sqlite_master WHERE name LIKE 'past_appeals%'),
		(SELECT count(*) FROM pragma_table_info('memory_state') WHERE name = 'appeal_seen'),
		(SELECT count(*) FROM schema_migrations WHERE name = '034_past_appeals.sql')`).Scan(&tables, &columns, &applied); err != nil ||
		tables != 0 || columns != 0 || applied != 0 {
		t.Fatalf("after the rollback: %d tables and indexes, %d columns, applied %d (%v)", tables, columns, applied, err)
	}
	var result string
	if err := s.db.QueryRow(`SELECT result FROM past_attempts WHERE id = ?`, estimated.ID).Scan(&result); err != nil || result != "correct" {
		t.Errorf("the answer after the rollback: %q %v", result, err)
	}
	if err := migrate(s.db); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	if got, err := alice.PastAppeals(ctx, []int64{estimated.ID}); err != nil || len(got) != 0 {
		t.Errorf("appeals after applying 034 again: %+v %v", got, err)
	}
}
