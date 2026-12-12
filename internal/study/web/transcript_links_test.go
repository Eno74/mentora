package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/agent"
	"harness/internal/extract/pdftest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/study"
)

// stackNotes is a lecture note of 자료구조 handed out in week 3 and taught in
// weeks 3 and 4: stacks, then queues.
func stackNotes() []byte {
	return pdftest.Text(
		"스택\n스택은 나중에 넣은 것을 먼저 꺼내는 후입선출 구조 push pop",
		"스택 응용\n괄호 짝 맞추기와 후위 표기식 계산에 스택을 쓴다",
		"큐\n큐는 먼저 넣은 것을 먼저 꺼내는 선입선출 구조 enqueue dequeue",
		"원형 큐\n배열로 만든 원형 큐는 front rear 인덱스를 나머지 연산으로 돌린다",
	)
}

// treeNotes is the next note, handed out in week 4.
func treeNotes() []byte {
	return pdftest.Text(
		"트리\n트리는 루트에서 시작하는 계층 구조 부모 자식 노드",
		"이진 탐색 트리\n왼쪽은 작고 오른쪽은 큰 키 찾기와 넣기",
	)
}

// classOf is a plain-text transcript of a class that said these lines.
func classOf(lines ...string) []byte {
	return []byte(strings.Join(lines, "\n\n") + "\n")
}

// uploadAuto uploads a transcript as the upload form does with the PDFs its
// week guess chose: the words may choose other notes.
func (c *client) uploadAuto(materials []int64, week int, name string, data []byte) transcriptView {
	c.e.t.Helper()
	fields := [][2]string{{"auto", "1"}, {"week", fmt.Sprint(week)}}
	for _, id := range materials[1:] {
		fields = append(fields, [2]string{"material", fmt.Sprint(id)})
	}
	return expect[transcriptView](c.e.t, c.form(fmt.Sprintf("/api/materials/%d/transcripts", materials[0]), fields, name, data), http.StatusCreated)
}

func linkOf(links study.TranscriptLinks, id int64) study.TranscriptLink {
	for _, t := range links.Transcripts {
		if t.ID == id {
			return t
		}
	}
	return study.TranscriptLink{}
}

func noteIDs(t study.TranscriptLink) []int64 {
	out := make([]int64, len(t.Notes))
	for i, n := range t.Notes {
		out[i] = n.ID
	}
	return out
}

// A note handed out in week 3 and taught in weeks 3 and 4 gets both weeks'
// transcripts, whatever PDF the week of each lists; a class that ends one
// note and starts the next covers both. A link the student sets is theirs,
// and linking again leaves it alone.
func TestTranscriptsGoWithTheNotesTheyCover(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	stacks := alice.pdf(ds, "강의노트 3장.pdf", stackNotes())
	lab := alice.pdf(ds, "4주차 실습 안내.pdf", pdftest.Text("실습 안내\n제출은 금요일까지 이메일로 보낸다 늦으면 감점"))
	trees := alice.pdf(ds, "강의노트 4장.pdf", treeNotes())
	for _, x := range []struct {
		id   int64
		week int
	}{{stacks, 3}, {lab, 4}, {trees, 4}} {
		expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", x.id), study.MaterialEdit{Week: &x.week}), http.StatusOK)
	}

	week3 := alice.uploadAuto([]int64{stacks}, 3, "자료구조_0317.txt", classOf(
		"스택은 나중에 넣은 것을 먼저 꺼내는 후입선출 구조예요 push pop 두 연산",
		"스택 응용으로 괄호 짝 맞추기와 후위 표기식 계산을 봅니다",
	))
	// Week 4's row lists the lab sheet and the tree note; the class finished
	// the queues of the week 3 note, then started trees.
	week4 := alice.uploadAuto([]int64{lab, trees}, 4, "자료구조_0324.txt", classOf(
		"큐는 먼저 넣은 것을 먼저 꺼내는 선입선출 구조 enqueue dequeue",
		"원형 큐는 배열로 만들고 front rear 인덱스를 나머지 연산으로 돌립니다",
		"트리는 루트에서 시작하는 계층 구조고 부모 자식 노드가 있어요",
		"이진 탐색 트리는 왼쪽은 작고 오른쪽은 큰 키로 찾기와 넣기를 합니다",
	))
	if got := materialIDs(week3); !slices.Equal(got, []int64{stacks}) || week3.Week != 3 {
		t.Errorf("week 3 covers %v, week %d", got, week3.Week)
	}
	if got := materialIDs(week4); !slices.Equal(got, []int64{stacks, trees}) || week4.Week != 4 {
		t.Fatalf("week 4 covers %v, want the end of the week 3 note and the tree note", got)
	}

	// The note of week 3 shows both weeks' classes, each with its week.
	note := expect[struct {
		Transcripts []transcriptView `json:"transcripts"`
	}](t, alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d", stacks), nil), http.StatusOK)
	weeks := []int{}
	for _, tr := range note.Transcripts {
		weeks = append(weeks, tr.Week)
	}
	if !slices.Equal(weeks, []int{3, 4}) {
		t.Errorf("the week 3 note has the classes of weeks %v", weeks)
	}

	links := expect[study.TranscriptLinks](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/transcript-links", ds), nil), http.StatusOK)
	l := linkOf(links, week4.ID)
	if len(l.Notes) != 2 || l.Notes[0].From != 3 || l.Notes[0].To != 4 || l.Notes[1].From != 1 || l.Notes[1].To != 2 || l.Proposal != nil {
		t.Errorf("week 4 link: %+v", l)
	}

	// The student says week 4 was only the tree note: theirs, kept by a relink.
	links = expect[study.TranscriptLinks](t, alice.do(http.MethodPut, fmt.Sprintf("/api/transcripts/%d/notes", week4.ID), map[string]any{"material_ids": []int64{trees}}), http.StatusOK)
	if l := linkOf(links, week4.ID); !slices.Equal(noteIDs(l), []int64{trees}) || l.By != "user" || l.Proposal == nil {
		t.Fatalf("set by hand: %+v", l)
	}
	links = expect[study.TranscriptLinks](t, alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/transcript-links/relink", ds), nil), http.StatusOK)
	if l := linkOf(links, week4.ID); !slices.Equal(noteIDs(l), []int64{trees}) {
		t.Errorf("a relink moved a hand-set link: %+v", l)
	}
	// Handed back: the words choose again.
	links = expect[study.TranscriptLinks](t, alice.do(http.MethodPut, fmt.Sprintf("/api/transcripts/%d/notes", week4.ID), map[string]any{"auto": true}), http.StatusOK)
	if l := linkOf(links, week4.ID); !slices.Equal(noteIDs(l), []int64{stacks, trees}) || l.By != "" {
		t.Errorf("handed back: %+v", l)
	}

	bob := e.signIn("bob@example.com")
	refused(t, "bob reads", bob.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/transcript-links", ds), nil), http.StatusNotFound, "not_found")
	refused(t, "bob links", bob.do(http.MethodPut, fmt.Sprintf("/api/transcripts/%d/notes", week4.ID), map[string]any{"material_ids": []int64{trees}}), http.StatusNotFound, "not_found")
}

// A transcript linked before its note came in is linked to that note by
// linking again; one the student linked by hand stays.
func TestRelinkMovesTranscriptsToTheirNotes(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	lab := alice.pdf(ds, "실습 안내.pdf", pdftest.Text("실습 안내\n제출은 금요일까지 이메일로 보낸다 늦으면 감점"))
	three := 3
	expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", lab), study.MaterialEdit{Week: &three}), http.StatusOK)
	class := classOf(
		"스택은 나중에 넣은 것을 먼저 꺼내는 후입선출 구조예요 push pop 두 연산",
		"큐는 먼저 넣은 것을 먼저 꺼내는 선입선출 구조 enqueue dequeue",
		"원형 큐는 배열로 만들고 front rear 인덱스를 나머지 연산으로 돌립니다",
	)
	auto := alice.uploadAuto([]int64{lab}, 3, "자료구조_0317.txt", class)
	byHand := alice.uploadTranscript(lab, "자료구조_0319.txt", class)
	if !slices.Equal(materialIDs(auto), []int64{lab}) {
		t.Fatalf("before the note: %v", materialIDs(auto))
	}
	stacks := alice.pdf(ds, "강의노트 3장.pdf", stackNotes())
	expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", stacks), study.MaterialEdit{Week: &three}), http.StatusOK)

	links := expect[study.TranscriptLinks](t, alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/transcript-links/relink", ds), nil), http.StatusOK)
	if l := linkOf(links, auto.ID); !slices.Equal(noteIDs(l), []int64{stacks}) || l.Notes[0].From != 1 || l.Notes[0].To != 4 {
		t.Errorf("relinked: %+v", l)
	}
	if l := linkOf(links, byHand.ID); !slices.Equal(noteIDs(l), []int64{lab}) || l.Proposal == nil || !slices.Equal(l.Proposal.MaterialIDs, []int64{stacks}) {
		t.Errorf("by hand: %+v", l)
	}
}

// The upload form's guess chooses the notes the start of the transcript
// covers, from its week and the weeks before.
func TestGuessChoosesTheNotesTheWordsCover(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	stacks := alice.pdf(ds, "강의노트 3장.pdf", stackNotes())
	three := 3
	expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", stacks), study.MaterialEdit{Week: &three}), http.StatusOK)
	g := expect[study.TranscriptGuess](t, alice.form(fmt.Sprintf("/api/courses/%d/transcripts/guess", ds), nil, "자료구조_0324.txt", classOf(
		"큐는 먼저 넣은 것을 먼저 꺼내는 선입선출 구조 enqueue dequeue",
		"원형 큐는 배열로 만들고 front rear 인덱스를 나머지 연산으로 돌립니다",
	)), http.StatusOK)
	if g.Week != 4 || !slices.Equal(g.MaterialIDs, []int64{stacks}) || !strings.Contains(g.Reason, "강의노트 3장.pdf") {
		t.Errorf("guess: %+v", g)
	}
}

// noteAsker plays the model asked which notes a class went through: it
// answers ids and keeps the tasks it was given.
type noteAsker struct {
	mu    sync.Mutex
	ids   []int64
	tasks []string
}

func (m *noteAsker) provider(string, string) (llm.Provider, error) {
	return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.tasks = append(m.tasks, req.Messages[0].Text)
		return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{"material_ids": m.ids, "reason": "앞부분이 큐 이야기"})), nil
	}), nil
}

func (m *noteAsker) answer(ids ...int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ids, m.tasks = append([]int64{}, ids...), nil
}

func (m *noteAsker) asked() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.tasks)
}

// When a class's words do not tell which notes it went through, a model can
// be asked with the student's key: it is shown the candidate notes' names
// and starts and the start and end of the class, not the rest, and what it
// chooses is a proposal marked as the AI's. Notes not among the candidates
// are dropped; no notes is no answer.
func TestAskingTheModelWhichNotesAClassCovered(t *testing.T) {
	model := &noteAsker{}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	ds, _ := twoCourses(t, alice)
	stacks := alice.pdf(ds, "강의노트 3장.pdf", stackNotes())
	trees := alice.pdf(ds, "강의노트 4장.pdf", treeNotes())
	for _, x := range []struct {
		id   int64
		week int
	}{{stacks, 3}, {trees, 4}} {
		expect[materialView](t, alice.do(http.MethodPatch, fmt.Sprintf("/api/materials/%d", x.id), study.MaterialEdit{Week: &x.week}), http.StatusOK)
	}
	// A class whose words match no page: chatter, marked at its start,
	// middle and end.
	lines := []string{"처음표시 오늘은 지난 시간에 이어서 합니다"}
	for i := range 100 {
		if i == 50 {
			lines = append(lines, "가운데표시 여기는 보내지 않아요")
		}
		lines = append(lines, fmt.Sprintf("잠깐 %d 여러분 질문 있으면 손 드세요 조금 쉬었다 할게요", i))
	}
	lines = append(lines, "끝표시 다음 시간에 봅시다")
	class := classOf(lines...)
	tr := alice.uploadAuto([]int64{trees}, 4, "자료구조_0324.txt", class)
	links := expect[study.TranscriptLinks](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/transcript-links", ds), nil), http.StatusOK)
	if l := linkOf(links, tr.ID); !l.Unsure || !slices.Equal(noteIDs(l), []int64{trees}) {
		t.Fatalf("before asking: %+v", l)
	}
	ask := fmt.Sprintf("/api/transcripts/%d/notes/ask", tr.ID)
	refused(t, "asking without a key", alice.do(http.MethodPost, ask, map[string]string{"provider": "anthropic"}), http.StatusConflict, "key_missing")
	if len(model.asked()) != 0 {
		t.Fatal("the model was asked without a key")
	}

	alice.key("anthropic", testKey("alice"))
	model.answer(stacks, 999999)
	p := expect[study.LinkProposal](t, alice.do(http.MethodPost, ask, map[string]string{"provider": "anthropic"}), http.StatusOK)
	if p.By != "model" || !slices.Equal(p.MaterialIDs, []int64{stacks}) || p.Reason != "AI: 앞부분이 큐 이야기" {
		t.Errorf("proposal: %+v", p)
	}
	tasks := model.asked()
	if len(tasks) != 1 {
		t.Fatalf("asked %d times", len(tasks))
	}
	for _, want := range []string{"강의노트 3장.pdf", "강의노트 4장.pdf", "후입선출", "처음표시", "끝표시"} {
		if !strings.Contains(tasks[0], want) {
			t.Errorf("the task lacks %q: %s", want, tasks[0])
		}
	}
	if strings.Contains(tasks[0], "가운데표시") {
		t.Error("the task has the middle of the class")
	}
	// Asking links nothing: the student takes the proposal or not.
	links = expect[study.TranscriptLinks](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/transcript-links", ds), nil), http.StatusOK)
	if l := linkOf(links, tr.ID); !slices.Equal(noteIDs(l), []int64{trees}) {
		t.Errorf("asking linked it: %+v", l)
	}

	// The upload form asks too, for a class whose week is clear.
	model.answer(stacks)
	g := expect[study.TranscriptGuess](t, alice.form(fmt.Sprintf("/api/courses/%d/transcripts/guess", ds), [][2]string{{"provider", "anthropic"}}, "자료구조 4주차.txt", class), http.StatusOK)
	if g.Week != 4 || g.Estimated || g.NotesBy != "model" || !slices.Equal(g.MaterialIDs, []int64{stacks}) || !strings.Contains(g.Reason, "AI: 앞부분이 큐 이야기") {
		t.Errorf("guess: %+v", g)
	}
	// Without a provider the form does not ask: the notes of the week.
	g = expect[study.TranscriptGuess](t, alice.form(fmt.Sprintf("/api/courses/%d/transcripts/guess", ds), nil, "자료구조 4주차.txt", class), http.StatusOK)
	if g.NotesBy != "" || !slices.Equal(g.MaterialIDs, []int64{trees}) || len(model.asked()) != 1 {
		t.Errorf("guess without asking: %+v", g)
	}

	// No notes from the model: no proposal of its own, and its reason.
	model.answer()
	p = expect[study.LinkProposal](t, alice.do(http.MethodPost, ask, map[string]string{"provider": "anthropic"}), http.StatusOK)
	if p.By != "words" || p.Sure || !strings.Contains(p.Reason, "AI: 앞부분이 큐 이야기") {
		t.Errorf("no answer: %+v", p)
	}

	bob := e.signIn("bob@example.com")
	bob.key("anthropic", testKey("bob"))
	refused(t, "bob asks about alice's class", bob.do(http.MethodPost, ask, map[string]string{"provider": "anthropic"}), http.StatusNotFound, "not_found")
}

// Transcripts uploaded together are placed by the model one after another:
// at most one is being placed at a time, the others wait their turn, and all
// end placed.
func TestTranscriptsArePlacedOneAfterAnother(t *testing.T) {
	model := &placer{}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	material := alice.pdf(course, "week1.pdf", osSlides())
	for _, name := range []string{"class.srt", "class.vtt", "class.txt"} {
		alice.uploadTranscript(material, name, transcriptFile(t, name))
	}
	refused(t, "no key", alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/transcripts/place", course), map[string]string{"provider": "anthropic"}), http.StatusConflict, "key_missing")
	alice.key("anthropic", testKey("alice"))
	got := expect[map[string]int](t, alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/transcripts/place", course), map[string]string{"provider": "anthropic"}), http.StatusOK)
	if got["waiting"] != 3 {
		t.Fatalf("waiting: %v", got)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		busy, done := 0, 0
		for _, v := range alice.contents(course).Transcripts {
			switch v.Status {
			case "queued", "running":
				busy++
			case "done":
				done++
			case "waiting":
			default:
				t.Fatalf("transcript %s: %s", v.Name, v.Status)
			}
		}
		if busy > 1 {
			t.Fatalf("%d transcripts placed at once", busy)
		}
		if done == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d placed", done)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
