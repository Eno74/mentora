package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"harness/internal/tenant"
)

func pastExamOf(t *testing.T, u *UserStore, courseID int64, name string) PastExam {
	t.Helper()
	e, err := u.CreatePastExam(context.Background(), courseID, PastExam{Name: name, Year: 2023, Term: "2", Kind: "midterm", Origin: PastUpload},
		[]PastExamFile{{Name: name + ".pdf", Kind: "pdf", File: "file-of-" + name, Size: 1000, Pages: 2, Text: "--- page 1 ---\n1. one"}})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// Past exams, their questions, sittings and answers belong to one user: to
// another they do not exist, whichever way they are named.
func TestPastExamsBelongToTheirUser(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	ac, _ := alice.CreateCourse(ctx, "OS")
	bc, _ := bob.CreateCourse(ctx, "DB")
	exam := pastExamOf(t, alice, ac.ID, "alice")
	if len(exam.Files) != 1 || !exam.Files[0].HasText || exam.Files[0].Text != "" {
		t.Fatalf("created: %+v", exam)
	}
	if err := alice.ReplacePastQuestions(ctx, exam.ID, []PastQuestion{
		{Number: "1", Kind: "short", Body: "one", Answer: "1", Choices: []string{}, Regions: []PastRegion{{Page: 1, X: 0.1, Y: 0.1, W: 0.5, H: 0.2}}},
		{Number: "2", Kind: "choice", Body: "two", Choices: []string{"a", "b"}},
	}, sameNumber); err != nil {
		t.Fatal(err)
	}
	questions, err := alice.PastQuestions(ctx, exam.ID)
	if err != nil || len(questions) != 2 || questions[0].Position != 1 || len(questions[0].Regions) != 1 || len(questions[1].Choices) != 2 {
		t.Fatalf("questions: %+v, %v", questions, err)
	}
	run, err := alice.CreatePastRun(ctx, ac.ID, PastRun{Mode: "set", ExamID: exam.ID, Title: "t", Questions: []int64{questions[0].ID, questions[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := alice.AddPastAttempt(ctx, PastAttempt{RunID: run.ID, QuestionID: questions[0].ID, Answer: "2", Result: "wrong", GradedBy: "exact"})
	if err != nil {
		t.Fatal(err)
	}
	bobRun, err := bob.CreatePastRun(ctx, bc.ID, PastRun{Mode: "mix", Title: "t"})
	if err != nil {
		t.Fatal(err)
	}

	notFound := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", what, err)
		}
	}
	_, err = bob.PastExam(ctx, exam.ID)
	notFound("read the exam", err)
	_, err = bob.PastExamSources(ctx, exam.ID)
	notFound("read its sources", err)
	_, err = bob.PastExamFile(ctx, exam.ID, exam.Files[0].ID)
	notFound("read its file", err)
	notFound("change it", bob.UpdatePastExam(ctx, PastExam{ID: exam.ID, Name: "bob's", Kind: "other"}))
	_, err = bob.DeletePastExam(ctx, exam.ID)
	notFound("delete it", err)
	notFound("replace its questions", bob.ReplacePastQuestions(ctx, exam.ID, nil, sameNumber))
	_, err = bob.AddPastQuestion(ctx, exam.ID, PastQuestion{Kind: "short", Body: "planted"})
	notFound("add a question", err)
	_, err = bob.AddPastExamPictures(ctx, exam.ID, []PastExamFile{{Name: "p", Kind: "image", File: "bobs-picture", Size: 1, Pages: 1}})
	notFound("add a picture", err)
	_, err = bob.StartPastExamJob(ctx, exam.ID, func(tenant.DB, int64) (bool, error) { return false, nil }, func(tenant.DB) (int64, error) { return 7, nil })
	notFound("start its job", err)
	_, _, err = bob.PastQuestion(ctx, questions[0].ID)
	notFound("read a question", err)
	_, err = bob.UpdatePastQuestion(ctx, PastQuestion{ID: questions[0].ID, Kind: "short", Body: "changed"})
	notFound("change a question", err)
	notFound("delete a question", bob.DeletePastQuestion(ctx, questions[0].ID))
	_, err = bob.PastRun(ctx, run.ID)
	notFound("read a sitting", err)
	_, err = bob.RemarkPastAttempt(ctx, attempt.ID, "correct", 100)
	notFound("mark an answer again", err)
	_, err = bob.CreatePastExam(ctx, ac.ID, PastExam{Name: "planted", Kind: "other", Origin: PastUpload}, nil)
	notFound("add an exam to the course", err)
	_, err = bob.CreatePastRun(ctx, ac.ID, PastRun{Mode: "mix", Title: "t"})
	notFound("start a sitting in the course", err)
	// The database itself refuses an answer that joins one user's sitting
	// with another's question.
	if _, err := bob.AddPastAttempt(ctx, PastAttempt{RunID: bobRun.ID, QuestionID: questions[0].ID, Answer: "x", Result: "correct", GradedBy: "self"}); err == nil {
		t.Errorf("bob answered alice's question in his sitting")
	}
	if _, err := bob.AddPastAttempt(ctx, PastAttempt{RunID: run.ID, QuestionID: questions[0].ID, Answer: "x", Result: "correct", GradedBy: "self"}); err == nil {
		t.Errorf("bob answered in alice's sitting")
	}
	if err := bob.SetPastEstimate(ctx, questions[1].ID, "bob's guess"); err != nil {
		t.Fatal(err)
	}
	for what, list := range map[string]func() (int, error){
		"exams":     func() (int, error) { l, err := bob.PastExams(ctx, ac.ID); return len(l), err },
		"standings": func() (int, error) { l, err := bob.PastStandings(ctx, ac.ID); return len(l), err },
		"sittings":  func() (int, error) { l, err := bob.PastRuns(ctx, ac.ID, 10); return len(l), err },
		"questions": func() (int, error) { l, err := bob.PastQuestions(ctx, exam.ID); return len(l), err },
		"answers":   func() (int, error) { l, err := bob.PastAttempts(ctx, run.ID); return len(l), err },
		"last":      func() (int, error) { l, err := bob.LastPastAttempts(ctx, ac.ID); return len(l), err },
	} {
		if n, err := list(); err != nil || n != 0 {
			t.Errorf("bob lists %d of alice's %s (%v)", n, what, err)
		}
	}

	// Alice's are as she left them.
	standings, err := alice.PastStandings(ctx, ac.ID)
	if err != nil || len(standings) != 2 || standings[0].Tries != 1 || standings[0].Last != "wrong" || standings[1].Tries != 0 || standings[1].EstAnswer != "" ||
		standings[0].Body != "one" || standings[0].Exam.Name != "alice" {
		t.Errorf("alice's standings: %+v, %v", standings, err)
	}
	if runs, err := alice.PastRuns(ctx, ac.ID, 10); err != nil || len(runs) != 1 || runs[0].Answered != 1 || runs[0].Correct != 0 {
		t.Errorf("alice's sittings: %+v, %v", runs, err)
	}
}

// The files of past exams count toward what one account may keep, and a
// deleted course gives them back to be removed.
func TestPastExamFilesCountAndAreGivenBack(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "OS")
	exam := pastExamOf(t, u, c.ID, "first")
	_, err := u.CreatePastExam(ctx, c.ID, PastExam{Name: "huge", Kind: "other", Origin: PastUpload},
		[]PastExamFile{{Name: "huge.pdf", Kind: "pdf", File: "huge", Size: MaxAccountBytes, Pages: 1}})
	if !errors.Is(err, ErrFull) {
		t.Errorf("an exam past the account's room: %v", err)
	}
	// The room past exams take counts against a material too.
	if _, err := u.AddMaterial(ctx, c.ID, NewMaterial{Name: "m", Kind: "text", File: "m", Size: MaxAccountBytes - 500, Text: "x"}); !errors.Is(err, ErrFull) {
		t.Errorf("a material beside past exams past the account's room: %v", err)
	}
	pictures, err := u.CreatePastExam(ctx, c.ID, PastExam{Name: "pictures", Kind: "quiz", Origin: PastUpload},
		[]PastExamFile{{Name: "1.png", Kind: "image", File: "pic-1", Size: 10, Pages: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.AddPastExamPictures(ctx, exam.ID, []PastExamFile{{Name: "2.png", Kind: "image", File: "pic-x", Size: 10, Pages: 1}}); !errors.Is(err, ErrConflict) {
		t.Errorf("a picture added to a document: %v", err)
	}
	more, err := u.AddPastExamPictures(ctx, pictures.ID, []PastExamFile{{Name: "2.png", Kind: "image", File: "pic-2", Size: 10, Pages: 1}})
	if err != nil || len(more.Files) != 2 || more.Files[1].Position != 2 {
		t.Fatalf("a second picture: %+v, %v", more, err)
	}
	// A converted document has two files: both go when its exam goes.
	converted, err := u.CreatePastExam(ctx, c.ID, PastExam{Name: "hwp", Kind: "final", Origin: PastUpload},
		[]PastExamFile{{Name: "exam.hwp", Kind: "pdf", File: "hwp-pdf", SourceFile: "hwp-original", Size: 10, SourceSize: 10, Pages: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if files, err := u.DeletePastExam(ctx, converted.ID); err != nil || len(files) != 2 {
		t.Errorf("files of a deleted exam: %v, %v", files, err)
	}
	files, err := u.DeleteCourse(ctx, c.ID)
	if err != nil || len(files) != 3 {
		t.Errorf("files of a deleted course: %v, %v", files, err)
	}
}

// The rollback of 027 leaves a database a build before it runs on: no past
// exam tables, and quotes of past exam questions as quotes of the
// conversation. Applying 027 again starts with empty tables.
func TestPastExamMigrationAndRollback(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "OS")
	pastExamOf(t, u, c.ID, "exam")
	m := add(t, u, c.ID, "lecture", "--- page 1 ---\nprocesses")
	session, err := u.CreateChatSession(ctx, m.ID, 1, "t")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.AddChatMessage(ctx, session.ID, ChatMessage{Role: "user", Text: "why?", Page: 1,
		Attachments: []ChatAttachment{{Kind: "text", Source: "exam", Text: "[2023 중간 1번] one"}}}, ""); err != nil {
		t.Fatalf("a quote of a past exam question: %v", err)
	}
	// Going back before 027 undoes the migrations after it first.
	for _, name := range []string{"034_past_appeals.sql", "033_past_predict.sql", "030_past_figures.sql", "029_past_extract_wait.sql", "027_past_exams.sql"} {
		rollback, err := os.ReadFile("rollback/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(string(rollback)); err != nil {
			t.Fatalf("rollback %s: %v", name, err)
		}
	}
	var tables, applied int
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM sqlite_master WHERE name LIKE 'past_%'), (SELECT count(*) FROM schema_migrations WHERE name = '027_past_exams.sql')`).
		Scan(&tables, &applied); err != nil || tables != 0 || applied != 0 {
		t.Errorf("after the rollback: %d past tables and indexes, applied %d (%v)", tables, applied, err)
	}
	var source string
	if err := s.db.QueryRow(`SELECT source FROM chat_attachments`).Scan(&source); err != nil || source != "chat" {
		t.Errorf("the quote after the rollback: %q (%v)", source, err)
	}
	if _, err := s.db.Exec(`INSERT INTO chat_attachments (user_id, message_id, kind, source) SELECT user_id, message_id, 'text', 'exam' FROM chat_attachments`); err == nil {
		t.Errorf("the table of a build before 027 took a quote of a past exam")
	}
	if err := migrate(s.db); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	if list, err := u.PastExams(ctx, c.ID); err != nil || len(list) != 0 {
		t.Errorf("past exams after applying 027 again: %+v, %v", list, err)
	}
	pastExamOf(t, u, c.ID, "again")
	if _, messages, _, err := u.ChatContext(ctx, session.ID, false); err != nil || len(messages)+0 > 1 {
		t.Errorf("the conversation after applying 027 again: %v", err)
	}
}

// Sets wait for their questions to be read in the order they were asked
// for, each once, in their owner's line only; starting the reading of one
// takes it out of the line.
func TestPastExamWaitLine(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	ac, _ := alice.CreateCourse(ctx, "OS")
	other, _ := alice.CreateCourse(ctx, "DB")
	bc, _ := bob.CreateCourse(ctx, "OS")
	idle := func(tenant.DB, int64) (bool, error) { return false, nil }
	busy := func(tenant.DB, int64) (bool, error) { return true, nil }
	first, second, third := pastExamOf(t, alice, ac.ID, "first"), pastExamOf(t, alice, other.ID, "second"), pastExamOf(t, alice, ac.ID, "third")
	bobs := pastExamOf(t, bob, bc.ID, "bob")

	if _, err := alice.NextPastWait(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("next of an empty line: %v", err)
	}
	for i, e := range []PastExam{first, second, third} {
		waiting, err := alice.WaitPastExam(ctx, e.ID, "deepseek", 0, idle)
		if err != nil || waiting.WaitAt == 0 || waiting.WaitProvider != "deepseek" || waiting.Waiting != i+1 {
			t.Fatalf("%s waits: %+v, %v", e.Name, waiting, err)
		}
	}
	if _, err := alice.WaitPastExam(ctx, second.ID, "deepseek", 0, idle); !errors.Is(err, ErrConflict) {
		t.Errorf("waiting twice: %v", err)
	}
	if _, err := bob.WaitPastExam(ctx, first.ID, "deepseek", 0, idle); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob puts alice's set in his line: %v", err)
	}
	if _, err := bob.StartPastExamJob(ctx, bobs.ID, idle, func(tenant.DB) (int64, error) { return 7, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.WaitPastExam(ctx, bobs.ID, "openai", 0, busy); !errors.Is(err, ErrConflict) {
		// Its last job has not ended: it is still being read.
		t.Errorf("waiting while read: %v", err)
	}
	if _, err := bob.NextPastWait(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob's line has alice's sets: %v", err)
	}
	if users, err := s.PastWaiters(ctx); err != nil || len(users) != 1 || users[0] != alice.UserID() {
		t.Errorf("users with a line: %v, %v", users, err)
	}

	// Its place counts the sets of every course of hers.
	list, err := alice.PastExams(ctx, ac.ID)
	if err != nil || len(list) != 2 || list[0].Waiting != 3 || list[1].Waiting != 1 {
		t.Fatalf("places in the line: %+v, %v", list, err)
	}
	stopped, err := alice.StopPastWait(ctx, second.ID)
	if err != nil || stopped.WaitAt == 0 {
		t.Fatalf("stopping a set that waits: %+v, %v", stopped, err)
	}
	if again, err := alice.StopPastWait(ctx, second.ID); err != nil || again.WaitAt != 0 {
		t.Errorf("stopping it again: %+v, %v", again, err)
	}
	next, err := alice.NextPastWait(ctx)
	if err != nil || next.ID != first.ID || next.WaitProvider != "deepseek" {
		t.Fatalf("next: %+v, %v", next, err)
	}
	started, err := alice.StartPastExamJob(ctx, first.ID, idle, func(tenant.DB) (int64, error) { return 41, nil })
	if err != nil || started.JobID != 41 || started.WaitAt != 0 {
		t.Fatalf("started: %+v, %v", started, err)
	}
	if e, err := alice.PastExam(ctx, third.ID); err != nil || e.Waiting != 1 {
		t.Errorf("the last one after the first started: %+v, %v", e, err)
	}
	if e, err := alice.PastExam(ctx, first.ID); err != nil || e.WaitAt != 0 || e.WaitProvider != "" || e.Waiting != 0 {
		t.Errorf("the started one: %+v, %v", e, err)
	}
}

// The rollback of 029 leaves the past exams as a build before it knows them,
// without the line; applying 029 again starts with nothing waiting.
func TestPastExtractWaitRollback(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "OS")
	e := pastExamOf(t, u, c.ID, "exam")
	if _, err := u.WaitPastExam(ctx, e.ID, "deepseek", 0, func(tenant.DB, int64) (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	// Rollbacks undo the migrations after it first.
	for _, name := range []string{"034_past_appeals.sql", "033_past_predict.sql", "030_past_figures.sql", "029_past_extract_wait.sql"} {
		rollback, err := os.ReadFile("rollback/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(string(rollback)); err != nil {
			t.Fatalf("rollback %s: %v", name, err)
		}
	}
	var columns, indexes, applied int
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM pragma_table_info('past_exams') WHERE name LIKE 'wait_%'),
		(SELECT count(*) FROM sqlite_master WHERE name = 'past_exams_waiting'),
		(SELECT count(*) FROM schema_migrations WHERE name = '029_past_extract_wait.sql')`).Scan(&columns, &indexes, &applied); err != nil ||
		columns != 0 || indexes != 0 || applied != 0 {
		t.Fatalf("after the rollback: %d columns, %d indexes, applied %d (%v)", columns, indexes, applied, err)
	}
	var name string
	if err := s.db.QueryRow(`SELECT name FROM past_exams WHERE id = ?`, e.ID).Scan(&name); err != nil || name != "exam" {
		t.Errorf("the set after the rollback: %q, %v", name, err)
	}
	if err := migrate(s.db); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	if got, err := u.PastExam(ctx, e.ID); err != nil || got.WaitAt != 0 || got.Waiting != 0 {
		t.Errorf("the set after applying 029 again: %+v, %v", got, err)
	}
	if _, err := u.NextPastWait(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("a line after applying 029 again: %v", err)
	}
}

// sameNumber tells numbers apart as they are written.
func sameNumber(a, b string) bool { return a != "" && a == b }

// Reading a set again keeps what the student changed or wrote, and the
// answers given to a question read again in its place; a question no longer
// read goes.
func TestReadingAgainKeepsWhatTheStudentChanged(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "OS")
	e := pastExamOf(t, u, c.ID, "exam")
	if err := u.ReplacePastQuestions(ctx, e.ID, []PastQuestion{
		{Number: "1", Kind: "short", Body: "one"},
		{Number: "2", Kind: "short", Body: "two"},
		{Number: "3", Kind: "short", Body: "three"},
		{Number: "4", Kind: "short", Body: "four"},
	}, sameNumber); err != nil {
		t.Fatal(err)
	}
	had, _ := u.PastQuestions(ctx, e.ID)
	changed, err := u.UpdatePastQuestion(ctx, PastQuestion{ID: had[1].ID, Number: "2", Kind: "short", Body: "two, as I fixed it"})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := u.AddPastQuestion(ctx, e.ID, PastQuestion{Number: "", Kind: "essay", Body: "my own"})
	if err != nil {
		t.Fatal(err)
	}
	run, _ := u.CreatePastRun(ctx, c.ID, PastRun{Mode: "set", ExamID: e.ID, Title: "t", Questions: []int64{had[0].ID}})
	if _, err := u.AddPastAttempt(ctx, PastAttempt{RunID: run.ID, QuestionID: had[0].ID, Answer: "x", Result: "wrong", GradedBy: "exact"}); err != nil {
		t.Fatal(err)
	}

	figure := []PastRegion{{Page: 2, X: 0.1, Y: 0.6, W: 0.2, H: 0.1}}
	if err := u.ReplacePastQuestions(ctx, e.ID, []PastQuestion{
		{Number: "1", Kind: "short", Body: "one ⟦그림 1⟧", Figures: figure},
		{Number: "2", Kind: "short", Body: "two, read again"},
		{Number: "2-1", Kind: "short", Body: "new"},
		{Number: "3", Kind: "short", Body: "three again"},
	}, sameNumber); err != nil {
		t.Fatal(err)
	}
	now, _ := u.PastQuestions(ctx, e.ID)
	var got []string
	for _, q := range now {
		got = append(got, q.Number+":"+q.Body)
	}
	want := []string{"1:one ⟦그림 1⟧", "2:two, as I fixed it", "2-1:new", "3:three again", ":my own"}
	if len(got) != len(want) {
		t.Fatalf("after reading again: %q", got)
	}
	for i := range want {
		if got[i] != want[i] || now[i].Position != i+1 {
			t.Errorf("question %d: %q at %d, want %q at %d", i, got[i], now[i].Position, want[i], i+1)
		}
	}
	if now[0].ID != had[0].ID || len(now[0].Figures) != 1 || now[0].Figures[0] != figure[0] || now[0].Edited {
		t.Errorf("question 1 read again: %+v", now[0])
	}
	if now[1].ID != changed.ID || !now[1].Edited || now[4].ID != mine.ID {
		t.Errorf("the student's questions: %+v, %+v", now[1], now[4])
	}
	if answers, err := u.PastAttempts(ctx, run.ID); err != nil || len(answers) != 1 {
		t.Errorf("the answer to question 1: %+v, %v", answers, err)
	}

	// One question alone, read again in its place.
	if err := u.RereadPastQuestion(ctx, changed.ID, PastQuestion{Number: "2", Kind: "blank", Body: "two ⟦(A)⟧", Choices: []string{}}); err != nil {
		t.Fatal(err)
	}
	q, _, err := u.PastQuestion(ctx, changed.ID)
	if err != nil || q.Body != "two ⟦(A)⟧" || q.Kind != "blank" || q.Edited || q.Position != 2 {
		t.Errorf("read again alone: %+v, %v", q, err)
	}
	bob := account(t, s, "bob@example.com")
	if err := bob.RereadPastQuestion(ctx, changed.ID, PastQuestion{Kind: "short", Body: "planted"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob reads alice's question again: %v", err)
	}
}

// A question waits to be read again alone with its set; starting the job
// forgets it.
func TestWaitingToReadOneQuestion(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "OS")
	e := pastExamOf(t, u, c.ID, "exam")
	idle := func(tenant.DB, int64) (bool, error) { return false, nil }
	if w, err := u.WaitPastExam(ctx, e.ID, "deepseek", 17, idle); err != nil || w.WaitQuestion != 17 {
		t.Fatalf("waiting: %+v, %v", w, err)
	}
	if next, err := u.NextPastWait(ctx); err != nil || next.WaitQuestion != 17 {
		t.Fatalf("next: %+v, %v", next, err)
	}
	if _, err := u.StartPastExamJob(ctx, e.ID, idle, func(tenant.DB) (int64, error) { return 5, nil }); err != nil {
		t.Fatal(err)
	}
	if got, err := u.PastExam(ctx, e.ID); err != nil || got.WaitQuestion != 0 {
		t.Errorf("after the start: %+v, %v", got, err)
	}
}

// The rollback of 030 leaves past questions as a build before it knows them.
func TestPastFiguresRollback(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u := account(t, s, "alice@example.com")
	c, _ := u.CreateCourse(ctx, "OS")
	e := pastExamOf(t, u, c.ID, "exam")
	if err := u.ReplacePastQuestions(ctx, e.ID, []PastQuestion{
		{Number: "1", Kind: "short", Body: "⟦그림 1⟧", Figures: []PastRegion{{Page: 1, X: 0, Y: 0, W: 0.5, H: 0.5}}},
	}, sameNumber); err != nil {
		t.Fatal(err)
	}
	rollback, err := os.ReadFile("rollback/030_past_figures.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(string(rollback)); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	var columns, applied int
	var body string
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM pragma_table_info('past_questions') WHERE name = 'figures')
			+ (SELECT count(*) FROM pragma_table_info('past_exams') WHERE name = 'wait_question'),
		(SELECT count(*) FROM schema_migrations WHERE name = '030_past_figures.sql'),
		(SELECT body FROM past_questions WHERE exam_id = ?)`, e.ID).Scan(&columns, &applied, &body); err != nil ||
		columns != 0 || applied != 0 || body != "⟦그림 1⟧" {
		t.Fatalf("after the rollback: %d columns, applied %d, body %q (%v)", columns, applied, body, err)
	}
	if err := migrate(s.db); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	if q, err := u.PastQuestions(ctx, e.ID); err != nil || len(q) != 1 || len(q[0].Figures) != 0 {
		t.Errorf("after applying 030 again: %+v, %v", q, err)
	}
}
