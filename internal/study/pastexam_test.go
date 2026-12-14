package study

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/study/store"
)

// A right answer is right at the first try while no try before it was
// anything but right; else on the try that first got it right after the last
// try that was not; an appeal that made it right is apart from both. The
// same answer given again in a sitting (marked again) is the same try.
func TestPastSolved(t *testing.T) {
	// Each a different answer, in one sitting.
	tries := func(results ...string) []store.PastTry {
		out := make([]store.PastTry, len(results))
		for i, r := range results {
			out[i] = store.PastTry{ID: int64(i + 1), RunID: 1, Answer: fmt.Sprint("answer ", i), Result: r}
		}
		return out
	}
	// Answers given as "sitting/answer=result".
	given := func(answers ...string) []store.PastTry {
		out := make([]store.PastTry, len(answers))
		for i, s := range answers {
			run, rest, _ := strings.Cut(s, "/")
			answer, result, _ := strings.Cut(rest, "=")
			out[i] = store.PastTry{ID: int64(i + 1), RunID: int64(run[0] - '0'), Answer: answer, Result: result}
		}
		return out
	}
	accepted := []store.PastAppeal{{Outcome: "accepted", AfterResult: "correct"}}
	for _, c := range []struct {
		name    string
		answer  store.PastAttempt
		tries   []store.PastTry
		solved  string
		attempt int
	}{
		{"right at once", store.PastAttempt{ID: 1, Result: "correct"}, tries("correct"), "first", 1},
		{"right again", store.PastAttempt{ID: 2, Result: "correct"}, tries("correct", "correct"), "first", 1},
		{"right on the second try", store.PastAttempt{ID: 2, Result: "correct"}, tries("wrong", "correct"), "retry", 2},
		{"still the second try", store.PastAttempt{ID: 3, Result: "correct"}, tries("partial", "correct", "correct"), "retry", 2},
		{"wrong after right, then right", store.PastAttempt{ID: 3, Result: "correct"}, tries("correct", "wrong", "correct"), "retry", 3},
		{"an earlier answer, before the misses after it", store.PastAttempt{ID: 1, Result: "correct"}, tries("correct", "wrong"), "first", 1},
		{"not right", store.PastAttempt{ID: 2, Result: "partial"}, tries("wrong", "partial"), "", 2},
		{"made right by an appeal", store.PastAttempt{ID: 2, Result: "correct", GradedBy: "model", Appeals: accepted}, tries("wrong", "correct"), "appeal", 2},
		{"an appeal, then marked by the student", store.PastAttempt{ID: 1, Result: "correct", GradedBy: "self", Appeals: accepted}, tries("correct"), "first", 1},
		{"wrong by comparing, then right by a model: kept apart before", store.PastAttempt{ID: 2, Result: "correct", GradedBy: "model"},
			given("1/fork()=wrong", "1/fork()=correct"), "first", 1},
		{"that answer as kept, wrong", store.PastAttempt{ID: 1, Result: "wrong"}, given("1/fork()=wrong", "1/fork()=correct"), "", 1},
		{"a miss, then marked again and right", store.PastAttempt{ID: 3, Result: "correct", GradedBy: "model"},
			given("1/exec=wrong", "1/fork()=wrong", "1/fork()=correct"), "retry", 2},
		{"another answer after it was marked again", store.PastAttempt{ID: 4, Result: "correct"},
			given("1/exec=wrong", "1/exec=wrong", "1/vfork=wrong", "1/fork=correct"), "retry", 3},
		{"the same answer in another sitting", store.PastAttempt{ID: 2, Result: "correct", GradedBy: "model"},
			given("1/fork()=wrong", "2/fork()=correct"), "retry", 2},
		{"not right, marked again", store.PastAttempt{ID: 3, Result: "wrong"}, given("1/exec=wrong", "1/fork()=wrong", "1/fork()=wrong"), "", 2},
	} {
		if solved, n := pastSolved(c.answer, c.tries); solved != c.solved || n != c.attempt {
			t.Errorf("%s: %q on try %d, want %q on try %d", c.name, solved, n, c.solved, c.attempt)
		}
	}
}

// An answer is marked without a model only where it can be compared with the
// exam's own: a choice by its number however it is written, true or false in
// any of its spellings, a short answer without regard to case and spacing.
func TestMarkExact(t *testing.T) {
	choices := []string{"FIFO", "Round robin", "malloc", "printf"}
	for _, c := range []struct {
		kind, key, answer string
		right, comparable bool
	}{
		{"choice", "2", "2", true, true},
		{"choice", "②", "2", true, true},
		{"choice", "(2)", "b", true, true},
		{"choice", "2번", "②", true, true},
		{"choice", "Round robin", "2", true, true},
		{"choice", "2", "round robin", true, true},
		{"choice", "2", "3", false, true},
		{"choice", "2, 4", "4,2", true, true},
		{"choice", "2, 4", "2", false, true},
		{"choice", "1", "9", false, true},          // no such choice
		{"choice", "", "2", false, false},          // the exam gives no answer
		{"choice", "see above", "2", false, false}, // an answer that names no choice
		{"ox", "O", "o", true, true},
		{"ox", "참", "T", true, true},
		{"ox", "F (생성자는 오버로딩할 수 있다)", "거짓", true, true},
		{"ox", "X", "O", false, true},
		{"ox", "X", "maybe", false, true},
		{"ox", "", "O", false, false},
		{"short", "fork", " Fork. ", true, true},
		{"short", "a: 2\nb: 3", "a: 2   b: 3", true, true},
		{"short", "fork | vfork", "vfork", true, true},
		{"short", "스택 또는 stack", "Stack", true, true},
		{"short", "fork", "exec", false, true},
		{"short", "", "fork", false, false},
		{"code_output", "10 20", "10 20", true, true},
		{"blank", "static int cnt = 0;", "static int cnt=0;", false, true},
		{"essay", "Saving state.", "Saving state.", false, false},
		{"code", "int main(){}", "int main(){}", false, false},
	} {
		q := store.PastQuestion{Kind: c.kind, Answer: c.key}
		if c.kind == "choice" {
			q.Choices = choices
		}
		right, comparable := markExact(q, c.answer)
		if right != c.right || comparable != c.comparable {
			t.Errorf("%s with the answer %q, given %q: right %v, comparable %v", c.kind, c.key, c.answer, right, comparable)
		}
	}
	// Choices that stand in a figure are still named by number.
	if right, comparable := markExact(store.PastQuestion{Kind: "choice", Answer: "③"}, "3"); !right || !comparable {
		t.Errorf("a choice of a figure: right %v, comparable %v", right, comparable)
	}
}

func lines(texts ...string) *pastSource {
	src := &pastSource{text: true, figures: map[int][]extract.Box{}}
	for _, text := range texts {
		src.lines = append(src.lines, pastLine{text: text})
	}
	return src
}

// A source is cut into runs of a bounded size, where a question starts when
// one starts near the cut, and every run is followed by the lines after it
// as context.
func TestPastPartsCutAtQuestionsAndLookAhead(t *testing.T) {
	var texts []string
	for i := 1; i <= 30; i++ {
		texts = append(texts, fmt.Sprintf("%d. %s", i, strings.Repeat("word ", 20)), "    a line of the same question", "")
	}
	src := lines(texts...)
	parts := pastParts(src, 400, 80, 3)
	if len(parts) < 4 {
		t.Fatalf("%d parts", len(parts))
	}
	next := 1
	for i, p := range parts {
		if p.from != next || p.to < p.from {
			t.Fatalf("part %d covers %d to %d, the one before ended at %d", i, p.from, p.to, next-1)
		}
		next = p.to + 1
		// A part starts with the line a question starts on.
		if !questionStart.MatchString(src.lines[p.from-1].text) {
			t.Errorf("part %d starts at %q", i, src.lines[p.from-1].text)
		}
		if i < len(parts)-1 && p.ahead <= p.to {
			t.Errorf("part %d has no context after it", i)
		}
		task, _ := src.task("{}", p, false)
		if !strings.Contains(task, fmt.Sprintf("This run covers lines L%d to L%d of %d.", p.from, p.to, len(src.lines))) {
			t.Errorf("task of part %d:\n%s", i, task[:120])
		}
		if p.ahead > p.to && !strings.Contains(task, fmt.Sprintf("--- context only from here ---\nL%d: ", p.to+1)) {
			t.Errorf("the context of part %d is not marked", i)
		}
	}
	if next != len(src.lines)+1 {
		t.Errorf("the parts end at line %d of %d", next-1, len(src.lines))
	}
	// Picture pages go three to a run.
	pics := &pastSource{pictures: make([]pastPicture, 7)}
	if got := pastParts(pics, 400, 80, 3); len(got) != 3 || len(got[0].pictures) != 3 || len(got[2].pictures) != 1 {
		t.Errorf("picture parts: %+v", got)
	}
}

// The area of a question is around its lines, in its own column: it takes in
// a figure under its last line, and neither the column beside it nor the
// question under it.
func TestPastRegionsStayInTheirColumn(t *testing.T) {
	line := func(page int, x, y, w float64) pastLine {
		return pastLine{page: page, text: "x", box: extract.Box{X: x, Y: y, W: w, H: 0.015}, placed: true}
	}
	src := &pastSource{figures: map[int][]extract.Box{1: {
		{X: 0.15, Y: 0.26, W: 0.2, H: 0.1}, // under question 1, left column
		{X: 0.6, Y: 0.3, W: 0.2, H: 0.1},   // in the right column
	}}}
	src.lines = []pastLine{
		line(1, 0.1, 0.2, 0.3), line(1, 0.1, 0.22, 0.25), // 1-2: question 1, left column
		line(1, 0.1, 0.5, 0.3),                            // 3: question 2, left column
		line(1, 0.55, 0.2, 0.3), line(1, 0.55, 0.22, 0.3), // 4-5: question 3, right column
		line(2, 0.1, 0.1, 0.3), // 6: question 3 goes on overleaf
	}
	got := src.regions(1, 2)
	if len(got) != 1 {
		t.Fatalf("regions: %+v", got)
	}
	r := got[0]
	if r.Page != 1 || r.X > 0.1 || r.X+r.W < 0.4 || r.X+r.W > 0.5 || r.Y > 0.2 || r.Y+r.H < 0.36 || r.Y+r.H > 0.4 {
		t.Errorf("question 1: %+v", r)
	}
	// A question that goes on overleaf has an area on each page.
	across := src.regions(4, 6)
	if len(across) != 2 || across[0].Page != 1 || across[1].Page != 2 || across[0].X < 0.5 || across[0].Y+across[0].H < 0.4 {
		t.Errorf("question 3: %+v", across)
	}
	// Lines whose place is not known give their page whole.
	src.lines = append(src.lines, pastLine{page: 3, text: "from the document's own text"})
	if whole := src.regions(7, 7); len(whole) != 1 || whole[0] != (store.PastRegion{Page: 3, X: 0, Y: 0, W: 1, H: 1}) {
		t.Errorf("a page without places: %+v", whole)
	}
}

// What a run found is kept only when it starts in the run's own lines, and an
// answer the exam lists apart goes to the one question with its number.
func TestPastQuestionsOfARunAndAnswersListedApart(t *testing.T) {
	src := lines("1. one", "2. two", "3. three", "Answers", "1) A  2) B")
	var found pastFound
	add := func(number string, from, to int, answer string) {
		found.Questions = append(found.Questions, pastFoundQuestion{Number: number, Kind: "short", Body: "question " + number, Answer: answer, FromLine: from, ToLine: to})
	}
	add("1", 1, 1, "")
	add("2", 2, 2, "own")
	add("3", 3, 3, "") // in the context of a run that covers lines 1 and 2
	add("", 0, 0, "")  // placed nowhere
	questions, _ := src.questions(pastPart{from: 1, to: 2, ahead: 4}, found)
	if len(questions) != 2 || questions[0].Number != "1" || questions[1].LineFrom != 2 {
		t.Fatalf("questions of the run: %+v", questions)
	}
	questions = withPastAnswers(questions, []pastAnswer{{pastNumber("1."), "A", "because"}, {pastNumber("2번"), "B", ""}, {"7", "C", ""}})
	if questions[0].Answer != "A" || questions[0].Explanation != "because" || questions[1].Answer != "own" {
		t.Errorf("answers listed apart: %+v", questions)
	}
	if got := []string{pastNumber(" 3. "), pastNumber("문제 4"), pastNumber("Q5"), pastNumber("4-(a)"), pastNumber("6번")}; !slices.Equal(got, []string{"3", "4", "5", "4-a", "6"}) {
		t.Errorf("numbers as compared: %q", got)
	}
}

// A document's figures and blank boxes reach the model as marks where they
// stand, with the pictures it can see; the figures a body names become the
// question's own, numbered from 1, and a mark of no figure goes.
func TestPastFiguresAndBlanks(t *testing.T) {
	at := func(y float64) extract.Box { return extract.Box{X: 0.12, Y: y, W: 0.5, H: 0.015} }
	picture := llm.Image{MediaType: "image/png", Data: []byte("png")}
	src := &pastSource{figures: map[int][]extract.Box{}, shown: []pastFigure{
		{page: 7, box: extract.Box{X: 0.12, Y: 0.76, W: 0.08, H: 0.06}, picture: true, image: &picture},
		{page: 7, box: extract.Box{X: 0.5, Y: 0.8, W: 0.3, H: 0.1}},
	}}
	src.lines = []pastLine{
		{page: 7, text: "10. Result 와 같은 결과가 나오도록 (A)에 알맞은 코드를 적으시오.", box: at(0.1), placed: true},
		{page: 7, text: "for (int i = 0; i < v.size(); i++) {", box: at(0.28), placed: true},
		{page: 7, text: "(A)", box: at(0.31), placed: true, blank: true},
		{page: 7, text: "}", box: at(0.36), placed: true},
		{page: 7, text: "Result", box: at(0.73), placed: true},
		{page: 7, box: at(0.76), placed: true, figure: 1},
		{page: 7, box: at(0.8), placed: true, figure: 2},
	}
	part := pastPart{from: 1, to: 7, ahead: 7}
	task, images := src.task("{}", part, true)
	for _, want := range []string{"L3: ⟦(A)⟧ (a box printed to fill in)\nL4: }", "L6: ⟦그림 1⟧ (a picture: the attached picture #1)", "L7: ⟦그림 2⟧ (a drawing)"} {
		if !strings.Contains(task, want) {
			t.Errorf("the task has no %q:\n%s", want, task)
		}
	}
	if len(images) != 1 || string(images[0].Data) != "png" {
		t.Errorf("pictures given: %d", len(images))
	}
	if blind, images := src.task("{}", part, false); !strings.Contains(blind, "L6: ⟦그림 1⟧ (a picture you cannot see)") || len(images) != 0 {
		t.Errorf("a model that reads no pictures:\n%s", blind)
	}

	found := pastFound{Questions: []pastFoundQuestion{{Number: "10", Kind: "code", FromLine: 1, ToLine: 7,
		Body: "Result 와 같은 결과가 나오도록 (A)에 알맞은 코드를 적으시오.\n\n```cpp\nfor (int i = 0; i < v.size(); i++) {\n    ⟦(A)⟧\n}\n```\n\nResult\n\n⟦그림 2⟧\n⟦그림 1⟧\n```\n10 : 2\n```\n⟦그림 9⟧ ⟦그림 2⟧"}}}
	questions, _ := src.questions(part, found)
	if len(questions) != 1 {
		t.Fatalf("questions: %+v", questions)
	}
	q := questions[0]
	if !strings.Contains(q.Body, "    ⟦(A)⟧\n}") || !strings.Contains(q.Body, "Result\n\n⟦그림 1⟧\n⟦그림 2⟧\n```") || !strings.HasSuffix(q.Body, "```\n ⟦그림 1⟧") {
		t.Errorf("body: %q", q.Body)
	}
	if len(q.Figures) != 2 || q.Figures[0].Page != 7 || q.Figures[0].X > 0.5 || q.Figures[0].X < 0.49 || q.Figures[1].X > 0.12 {
		t.Errorf("figures: %+v", q.Figures)
	}
}

// Reading one question again reads the lines in its area, or its picture.
func TestPastPartOfAQuestion(t *testing.T) {
	src := &pastSource{figures: map[int][]extract.Box{}}
	for i := range 12 {
		src.lines = append(src.lines, pastLine{page: 1 + i/6, text: fmt.Sprintf("line %d", i+1),
			box: extract.Box{X: 0.1, Y: 0.1 + float64(i%6)*0.1, W: 0.6, H: 0.02}, placed: true})
	}
	part, ok := src.partOf(store.PastQuestion{Regions: []store.PastRegion{{Page: 1, X: 0.05, Y: 0.28, W: 0.8, H: 0.25}}})
	if !ok || part.from != 3 || part.to != 5 || part.ahead <= part.to || len(part.pictures) != 0 {
		t.Errorf("part of a question of a document: %+v, %v", part, ok)
	}
	if _, ok := src.partOf(store.PastQuestion{Regions: []store.PastRegion{{Page: 3, X: 0, Y: 0, W: 1, H: 1}}}); ok {
		t.Errorf("a question where no line is")
	}
	text := lines("1. a", "b", "2. c")
	if part, ok := text.partOf(store.PastQuestion{LineFrom: 3, LineTo: 3}); !ok || part.from != 3 || part.to != 3 {
		t.Errorf("part of a question of a text: %+v, %v", part, ok)
	}
	pics := &pastSource{pictures: []pastPicture{{page: 1}, {page: 2}}}
	if part, ok := pics.partOf(store.PastQuestion{Regions: []store.PastRegion{{Page: 2, X: 0, Y: 0.5, W: 1, H: 0.5}}}); !ok || len(part.pictures) != 1 || part.pictures[0].page != 2 {
		t.Errorf("part of a question of a picture: %+v, %v", part, ok)
	}
}

func TestPastLabel(t *testing.T) {
	for _, c := range []struct {
		exam store.PastExam
		want string
	}{
		{store.PastExam{Name: "os.pdf", Year: 2023, Term: "2", Kind: "midterm"}, "2023 2학기 중간"},
		{store.PastExam{Name: "os.pdf", Year: 2024, Kind: "final"}, "2024 기말"},
		{store.PastExam{Name: "퀴즈 모음", Kind: "quiz"}, "퀴즈"},
		{store.PastExam{Name: "에타 기출", Kind: "other"}, "에타 기출"},
		{store.PastExam{Name: "정리", Year: 2022, Term: "summer", Kind: "other"}, "2022 여름학기"},
	} {
		if got := PastLabel(c.exam); got != c.want {
			t.Errorf("%+v: %q, want %q", c.exam, got, c.want)
		}
	}
}
