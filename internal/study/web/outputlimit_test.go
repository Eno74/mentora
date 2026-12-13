package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/agent"
	"harness/internal/extract/pdftest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
)

// cutModel plays a model whose answer is cut at its output limit when it is
// asked for too much at once: more than pages pages, more than one line of
// page long, or anything of page never, and the story of the whole handout
// always. Otherwise it explains every page of the run by its text as it is.
type cutModel struct {
	mu    sync.Mutex
	pages int
	long  int
	never int
	runs  []cutRun
}

// cutRun is one model call: the lines of the pages it was given, and whether
// it was answered or cut.
type cutRun struct {
	lines    []string
	answered bool
}

func (m *cutModel) provider(string, string) (llm.Provider, error) {
	return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		pages := pageText.FindAllStringSubmatch(req.Messages[0].Text, -1)
		run := cutRun{answered: len(pages) <= m.pages && !strings.HasPrefix(req.System, storySystem)}
		var explained []map[string]any
		for _, p := range pages {
			n, _ := strconv.Atoi(p[1])
			lines := strings.Split(strings.TrimSpace(p[2]), "\n")
			run.lines = append(run.lines, lines...)
			if n == m.never || (n == m.long && len(lines) > 1) {
				run.answered = false
			}
			explained = append(explained, explainedPage(n, p[2]))
		}
		m.runs = append(m.runs, run)
		if !run.answered {
			return &llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Text: "The note of"}, Stop: llm.StopMaxTokens,
				Usage: llm.Usage{InputTokens: 100, OutputTokens: 20}}, nil
		}
		return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{"title": "Scheduling", "pages": explained})), nil
	}), nil
}

func (m *cutModel) calls() []cutRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.runs)
}

// slides are pages of one line each, but for those given more lines.
func slides(n int, more map[int][]string) []string {
	pages := make([]string, n)
	for i := range pages {
		pages[i] = strings.Join(append([]string{fmt.Sprintf("Slide %d: the scheduler and its queues", i+1)}, more[i+1]...), "\n")
	}
	return pages
}

// A part whose note is cut is written again as halves, a page as its lines;
// every line ends up in the note, written by exactly one answer, and the cut
// runs count in the note's tokens.
func TestLectureNoteSplitsWhatDoesNotFitOneAnswer(t *testing.T) {
	model := &cutModel{pages: 3, long: 5}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	pages := slides(12, map[int][]string{5: {"Round robin gives every process a time slice.", "Shortest job first needs the burst times."}})
	material := alice.pdf(course, "long.pdf", pdftest.Text(pages...))
	alice.key("anthropic", testKey("alice"))

	note := alice.awaitNote(alice.startNote(material, "anthropic").ID)
	if note.Status != "done" || note.PagesDone != 12 || len(note.Blocks) != 12 {
		t.Fatalf("note: %+v", note)
	}
	for i, b := range note.Blocks {
		if b.From != i+1 || b.To != i+1 || b.Failed || b.Markdown == "" {
			t.Errorf("block %d: %+v", i, b)
		}
	}
	for _, line := range strings.Split(pages[4], "\n") {
		if !strings.Contains(note.Blocks[4].Markdown, line) {
			t.Errorf("page 5 lacks %q: %q", line, note.Blocks[4].Markdown)
		}
	}
	runs := model.calls()
	written := map[string]int{}
	cut := 0
	for _, r := range runs {
		if !r.answered {
			cut++
			continue
		}
		for _, line := range r.lines {
			written[line]++
		}
	}
	for _, page := range pages {
		for _, line := range strings.Split(page, "\n") {
			if written[line] != 1 {
				t.Errorf("%q written by %d answers", line, written[line])
			}
		}
	}
	if cut == 0 || note.InputTokens != 100*len(runs) || note.OutputTokens != 20*len(runs) {
		t.Fatalf("%d runs, %d cut; the note counts %d input and %d output tokens", len(runs), cut, note.InputTokens, note.OutputTokens)
	}
}

// A page that does not fit one answer even line by line is kept as failed,
// and the rest of the note is written. Trying the page again writes that page
// alone, in its place.
func TestLectureNoteKeepsAPageThatNeverFitsAndGoesOn(t *testing.T) {
	model := &cutModel{pages: 10, never: 2}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	pages := slides(4, map[int][]string{2: {"A context switch saves the registers."}})
	material := alice.pdf(course, "week1.pdf", pdftest.Text(pages...))
	alice.key("anthropic", testKey("alice"))

	note := alice.awaitNote(alice.startNote(material, "anthropic").ID)
	if note.Status != "done" || note.PagesDone != 4 || note.Error != nil || len(note.Blocks) != 4 {
		t.Fatalf("note: %+v", note)
	}
	for i, b := range note.Blocks {
		if b.From != i+1 || b.Failed != (i == 1) || (b.Markdown == "") != (i == 1) {
			t.Errorf("block %d: %+v", i, b)
		}
	}
	retry := func(page int) *httptest.ResponseRecorder {
		return alice.do(http.MethodPost, fmt.Sprintf("/api/notes/%d/retry", note.ID), map[string]any{"provider": "anthropic", "page": page})
	}
	refused(t, "retry a written page", retry(1), http.StatusConflict, "note_busy")

	model.mu.Lock()
	model.never = 0
	before := len(model.runs)
	model.mu.Unlock()
	expect[noteView](t, retry(2), http.StatusOK)
	again := alice.awaitNote(note.ID)
	if again.Status != "done" || len(again.Blocks) != 4 || again.Blocks[1].Failed || !strings.Contains(again.Blocks[1].Markdown, "saves the registers") {
		t.Fatalf("after the retry: %+v", again)
	}
	for i := range 4 {
		if i != 1 && again.Blocks[i] != note.Blocks[i] {
			t.Errorf("block %d changed: %+v", i, again.Blocks[i])
		}
	}
	for _, r := range model.calls()[before:] {
		for _, line := range r.lines {
			if !strings.Contains(pages[1], line) {
				t.Errorf("the retry asked for %q", line)
			}
		}
	}
	refused(t, "retry it twice", retry(2), http.StatusConflict, "note_busy")
}

// cutPlacer plays a model placing paragraphs whose answer is cut when it is
// asked for more than one paragraph at once, or for paragraph never.
type cutPlacer struct {
	mu    sync.Mutex
	never int
	runs  []cutRun // lines: the paragraphs (Seq) of the run
}

func (m *cutPlacer) provider(string, string) (llm.Provider, error) {
	return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		var run cutRun
		var placed []map[string]any
		for _, h := range paragraphHead.FindAllStringSubmatch(req.Messages[0].Text, -1) {
			seq, _ := strconv.Atoi(h[1])
			page, _ := strconv.Atoi(h[2] + h[4])
			run.lines = append(run.lines, h[1])
			placed = append(placed, map[string]any{"paragraph": seq, "page": page, "kind": "explain"})
		}
		run.answered = len(run.lines) == 1 && run.lines[0] != strconv.Itoa(m.never)
		m.runs = append(m.runs, run)
		if !run.answered {
			return &llm.Response{Message: llm.Message{Role: llm.RoleAssistant}, Stop: llm.StopMaxTokens, Usage: llm.Usage{InputTokens: 100, OutputTokens: 20}}, nil
		}
		return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{"placed": placed})), nil
	}), nil
}

// shortClass is a class over the pages of longSlides(0): on each page some
// talk with its words, then, after a pause, a story the slides do not have,
// which could be on that page or the next.
func shortClass() []longCueText {
	var out []longCueText
	at := time.Duration(0)
	for page := range longPages {
		words := pageWords(0, page)
		for n := range 30 {
			out = append(out, longCueText{at, fmt.Sprintf("%s %s %s", filler[n%len(filler)], words[n%len(words)], words[(n+3)%len(words)]), page})
			at += longCue
		}
		at += 5 * time.Second
		for n := range 12 {
			out = append(out, longCueText{at, stories[n%len(stories)], page})
			at += longCue
		}
		at += 5 * time.Second
	}
	return out
}

// A batch of paragraphs whose answer is cut is placed again in halves; a
// paragraph cut on its own is left open, marked, and the rest is placed. A
// new run places that paragraph alone.
func TestTranscriptPlacementSplitsWhatDoesNotFitOneAnswer(t *testing.T) {
	model := &cutPlacer{}
	e := newEnv(t, func(o *options) {
		o.provider = model.provider
		o.queue.JobTimeout = 10 * time.Minute // one job does it all
	})
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	material := alice.pdf(course, "week1.pdf", longSlides(0))
	v := alice.uploadTranscript(material, "class.srt", longSRT(shortClass()))
	alice.key("anthropic", testKey("alice"))
	items := expect[transcriptView](t, alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d", v.ID), nil), http.StatusOK).Items
	var open []string
	for _, p := range items {
		if p.Decided == "pending" {
			open = append(open, strconv.Itoa(p.Seq))
		}
	}
	if len(open) < 3 {
		t.Fatalf("pending paragraphs: %v", open)
	}
	model.never, _ = strconv.Atoi(open[1])

	expect[transcriptView](t, alice.do(http.MethodPost, fmt.Sprintf("/api/transcripts/%d/place", v.ID), map[string]string{"provider": "anthropic"}), http.StatusOK)
	done := alice.awaitTranscript(v.ID)
	if done.Status != "done" || done.Error != nil || done.Pending != 1 || done.Failed != 1 || done.FinishedAt != 0 {
		t.Fatalf("after the first job: %+v", done)
	}
	placed := map[string]int{}
	for _, r := range model.calls() {
		if r.answered {
			placed[r.lines[0]]++
		}
	}
	for _, seq := range open {
		want := 1
		if seq == strconv.Itoa(model.never) {
			want = 0
		}
		if placed[seq] != want {
			t.Errorf("paragraph %s placed by %d answers, want %d", seq, placed[seq], want)
		}
	}
	if done.InputTokens != 100*len(model.calls()) {
		t.Errorf("%d runs, %d input tokens counted", len(model.calls()), done.InputTokens)
	}

	before := len(model.calls())
	model.mu.Lock()
	never := model.never
	model.never = 0
	model.mu.Unlock()
	expect[transcriptView](t, alice.do(http.MethodPost, fmt.Sprintf("/api/transcripts/%d/place", v.ID), map[string]string{"provider": "anthropic"}), http.StatusOK)
	finished := alice.awaitTranscript(v.ID)
	if finished.Status != "done" || finished.Pending != 0 || finished.Failed != 0 || finished.FinishedAt == 0 {
		t.Fatalf("after the second job: %+v", finished)
	}
	if runs := model.calls()[before:]; len(runs) != 1 || !slices.Equal(runs[0].lines, []string{strconv.Itoa(never)}) {
		t.Fatalf("the second job asked for %+v", runs)
	}
}

func (m *cutPlacer) calls() []cutRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.runs)
}
