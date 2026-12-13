package web

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"regexp"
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

// noteModel plays a model writing a lecture note the way the instructions say:
// a story of three beats with a last page, then every page of the run
// explained by the page's text as it is. It also does what a careless model
// does: it bolds a word the original does not.
type noteModel struct {
	mu    sync.Mutex
	tasks []string // first message of every run
	// failOn makes the run that covers this page fail with a provider error.
	failOn int
	// skipFirst makes the first answer of each run leave out its last page.
	skipFirst bool
	rejected  []string
}

var pageText = regexp.MustCompile(`(?s)=== page (\d+) ===\n(.*?)\n(?:\[.*?\]\n)*=== end of page \d+ ===`)

func (m *noteModel) runs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.tasks...)
}

func (m *noteModel) provider(string, string) (llm.Provider, error) {
	return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
		task := req.Messages[0].Text
		pages := pageText.FindAllStringSubmatch(task, -1)
		if strings.HasPrefix(req.System, storySystem) {
			return fake.Reply("", fake.Call("s", agent.SubmitTool, story(len(pages)))), nil
		}
		m.mu.Lock()
		if len(req.Messages) == 1 {
			m.tasks = append(m.tasks, task)
		} else {
			m.rejected = append(m.rejected, req.Messages[len(req.Messages)-1].ToolResults[0].Content)
		}
		m.mu.Unlock()
		for _, p := range pages {
			if p[1] == strconv.Itoa(m.failOn) {
				return nil, &llm.Error{Provider: "anthropic", Kind: llm.KindUnavailable, Status: 529}
			}
		}
		if m.skipFirst && len(req.Messages) == 1 {
			pages = pages[:len(pages)-1]
		}
		var explained []map[string]any
		for _, p := range pages {
			n, _ := strconv.Atoi(p[1])
			explained = append(explained, explainedPage(n, strings.Replace(p[2], "Threads", "**Threads**", 1)))
		}
		return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{"title": "Processes", "pages": explained})), nil
	}), nil
}

// storySystem starts the instructions of the run that writes a note's story.
const storySystem = "You write the opening and the closing part of the study note"

// story is a story of a handout of n pages: three beats, the last of them
// to its last page, and a last block.
func story(n int) map[string]any {
	beats := []any{}
	for i, from := 0, 1; i < 3; i++ {
		to := from + (n-from+1)/(3-i) - 1
		beats = append(beats, map[string]any{"from": from, "to": to, "title": fmt.Sprintf("Beat %d", i+1), "problem": "P", "answer": "A", "tradeoff": "", "bridge": ""})
		from = to + 1
	}
	return map[string]any{"title": "Processes", "question": "Q", "story": beats, "closing": "Remember [p.1]", "memory": ""}
}

// explainedPage is page n explained by explain, as a core page.
func explainedPage(n int, explain string) map[string]any {
	return map[string]any{"page": n, "tag": "core", "title": "Page", "explain": explain, "remarks": []string{}, "untaught": false, "extra": ""}
}

func (c *client) pdf(courseID int64, name string, data []byte) int64 {
	c.e.t.Helper()
	return expect[materialView](c.e.t, c.upload(courseID, name, data), http.StatusCreated).ID
}

func (c *client) startNote(materialID int64, provider string) noteView {
	c.e.t.Helper()
	return expect[noteView](c.e.t, c.do(http.MethodPost, fmt.Sprintf("/api/materials/%d/notes", materialID), map[string]string{"provider": provider}), http.StatusCreated)
}

// awaitNote polls a note as the lecture screen does until its job settles.
func (c *client) awaitNote(id int64) noteView {
	c.e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		n := expect[noteView](c.e.t, c.do(http.MethodGet, fmt.Sprintf("/api/notes/%d", id), nil), http.StatusOK)
		if n.Status == "done" || n.Status == "failed" {
			return n
		}
		if time.Now().After(deadline) {
			c.e.t.Fatalf("note %d still %s", id, n.Status)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// handout is a fill-in-the-blank lecture PDF: page 1 has bold, page 2 an
// answer under white ink, page 3 an answer under a white box.
func handout() []byte {
	return pdftest.Pages(
		pdftest.Page{Content: "BT /F1 12 Tf 72 700 Td (A process is ) Tj /F3 12 Tf (a program in execution) Tj /F1 12 Tf (. Threads share its memory.) Tj ET"},
		pdftest.Page{
			Content: "BT /F1 12 Tf 1 0 0 1 72 700 Tm (The scheduler picks the next ) Tj 1 0 0 1 250 700 Tm (process) Tj 1 0 0 1 310 700 Tm ( to run on the CPU.) Tj ET",
			Annots:  []string{"<< /Type /Annot /Subtype /Ink /Rect [245 695 305 715] /C [1 1 1] >>"},
		},
		pdftest.Page{Content: "BT /F1 12 Tf 1 0 0 1 72 700 Tm (A context switch saves the ) Tj 1 0 0 1 240 700 Tm (registers) Tj ET 1 1 1 rg 235 695 60 20 re f"},
	)
}

func TestLectureNoteFromPDFToPageMappedBlocks(t *testing.T) {
	model := &noteModel{}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	alice.remember(course, "note_rule", "Use 반말.")
	alice.remember(0, "other", "Answer briefly.")
	off := alice.remember(course, "note_rule", "Never mind this one.")
	expect[memoryView](t, alice.do(http.MethodPut, fmt.Sprintf("/api/memories/%d", off.ID), map[string]any{"course_id": course, "kind": "note_rule", "text": off.Text, "enabled": false}), http.StatusOK)
	material := alice.pdf(course, "week1.pdf", handout())
	alice.key("anthropic", testKey("alice"))

	first := alice.startNote(material, "anthropic")
	if first.Version != 1 || first.Pages != 3 || first.Status == "done" {
		t.Fatalf("started note: %+v", first)
	}
	note := alice.awaitNote(first.ID)
	if note.Status != "done" || note.PagesDone != 3 || note.Title != "Processes" || note.Model != "claude-sonnet-5-5" || note.Format != 3 || len(note.Blocks) != 5 {
		t.Fatalf("finished note: %+v", note)
	}
	// The story is the first block, at page 1, with a chip to each beat's
	// pages, and the last page the last block, at the last page; the pages
	// are in between, one block each.
	if o, c := note.Blocks[0], note.Blocks[4]; o.From != 1 || o.Tag != "story" || !strings.HasPrefix(o.Markdown, "### 이 강의의 흐름\n\n이 강의가 답하는 질문: Q\n\n#### ① Beat 1 [p.1]\n\n- 문제: P\n- 해결: A") ||
		c.From != 3 || c.Tag != "closing" || c.Markdown != "### 시험 직전 한 장\n\nRemember [p.1]" {
		t.Fatalf("story %+v, last page %+v", o, c)
	}
	sections := note.Blocks[1:4]
	for i, b := range sections {
		if b.From != i+1 || b.To != i+1 || b.Tag != "core" {
			t.Errorf("block %d has pages %d to %d, tag %q", i, b.From, b.To, b.Tag)
		}
	}
	// The bold the model added ("**Threads**") is gone; the original's stays.
	if want := "### Page\n\nA process is **a program in execution**. Threads share its memory."; sections[0].Markdown != want {
		t.Fatalf("block 1: %q, want %q", sections[0].Markdown, want)
	}
	// The covered answers are restored as plain text, with no marks left.
	if !strings.Contains(sections[1].Markdown, "next process to run") || !strings.Contains(sections[2].Markdown, "saves the registers") ||
		strings.Contains(sections[1].Markdown+sections[2].Markdown, "[[") {
		t.Fatalf("restored answers: %q %q", sections[1].Markdown, sections[2].Markdown)
	}
	// The model was told what was covered and what the course asks for.
	task := model.runs()[0]
	for _, want := range []string{"[[covered: process]]", "[[covered: registers]]", "**a program in execution**", "pages 1 to 3 of 3",
		"=== memory ===\nThis course:\n- [note rule] Use 반말.\nEvery course:\n- [preference] Answer briefly.\n=== end of memory ==="} {
		if !strings.Contains(task, want) {
			t.Errorf("the model was not given %q:\n%s", want, task)
		}
	}

	// Another generation is a new version; the first is kept as it was.
	second := alice.awaitNote(alice.startNote(material, "anthropic").ID)
	type materialBody struct {
		Notes []noteView `json:"notes"`
	}
	listed := expect[materialBody](t, alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d", material), nil), http.StatusOK).Notes
	if second.Version != 2 || len(listed) != 2 || listed[0].ID != second.ID || listed[1].ID != first.ID {
		t.Fatalf("versions: %+v", listed)
	}
	if again := alice.awaitNote(first.ID); fmt.Sprint(again.Blocks) != fmt.Sprint(note.Blocks) {
		t.Fatalf("version 1 changed: %+v", again.Blocks)
	}

	// The original is there for the page's PDF viewer, as an attachment.
	rec := alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d/file", material), nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), handout()) || rec.Header().Get("Content-Disposition") != "attachment" ||
		rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("file: %d %v", rec.Code, rec.Header())
	}
}

// Bold the original does not have is taken out of the note, whatever the
// model wrote; bold the original has stays.
func TestLectureNoteKeepsOnlyTheOriginalsBold(t *testing.T) {
	e := newEnv(t, func(o *options) {
		o.provider = func(string, string) (llm.Provider, error) {
			return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
				if strings.HasPrefix(req.System, storySystem) {
					return fake.Reply("", fake.Call("s", agent.SubmitTool, story(3))), nil
				}
				md := "A process is **a program in execution**. **Threads** share its **memory**."
				return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{"title": "T", "pages": []any{explainedPage(1, md), explainedPage(2, "b"), explainedPage(3, "c")}})), nil
			}), nil
		}
	})
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	material := alice.pdf(course, "week1.pdf", handout())
	alice.key("anthropic", testKey("alice"))
	note := alice.awaitNote(alice.startNote(material, "anthropic").ID)
	if len(note.Blocks) != 5 || note.Blocks[1].Markdown != "### Page\n\nA process is **a program in execution**. Threads share its memory." {
		t.Fatalf("blocks: %+v", note.Blocks)
	}
}

// A page left out is sent back to the model, which must put it in.
func TestLectureNoteRefusesAMissingPage(t *testing.T) {
	model := &noteModel{skipFirst: true}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	material := alice.pdf(course, "week1.pdf", handout())
	alice.key("anthropic", testKey("alice"))
	note := alice.awaitNote(alice.startNote(material, "anthropic").ID)
	if note.Status != "done" || len(note.Blocks) != 5 {
		t.Fatalf("note: %+v", note)
	}
	if len(model.rejected) != 1 || !strings.Contains(model.rejected[0], "pages has 2 entries; this run covers pages 1 to 3") {
		t.Fatalf("what the model was told: %q", model.rejected)
	}
}

// A long PDF is written in parts, each saved as it is done. After a failure
// the note is resumed from its first unwritten page, not started over.
func TestLectureNoteResumesAfterTheLastWrittenPart(t *testing.T) {
	model := &noteModel{failOn: 12}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	pages := make([]string, 12)
	for i := range pages {
		pages[i] = fmt.Sprintf("Slide %d: the scheduler and its queues", i+1)
	}
	material := alice.pdf(course, "long.pdf", pdftest.Text(pages...))
	alice.key("anthropic", testKey("alice"))

	note := alice.awaitNote(alice.startNote(material, "anthropic").ID)
	// The overview and the pages written before the failure are kept.
	if note.Status != "failed" || note.Error.Code != "provider_unavailable" || note.PagesDone != 10 || len(note.Blocks) != 11 {
		t.Fatalf("failed note: %+v", note)
	}
	model.mu.Lock()
	model.failOn = 0
	model.mu.Unlock()
	resumed := expect[noteView](t, alice.do(http.MethodPost, fmt.Sprintf("/api/notes/%d/resume", note.ID), map[string]string{"provider": "anthropic"}), http.StatusOK)
	note = alice.awaitNote(resumed.ID)
	if note.Status != "done" || note.PagesDone != 12 || len(note.Blocks) != 14 || note.Blocks[12].From != 12 || note.Blocks[13].Markdown != "### 시험 직전 한 장\n\nRemember [p.1]" {
		t.Fatalf("resumed note: %+v", note)
	}
	runs := model.runs()
	if last := runs[len(runs)-1]; !strings.Contains(last, "pages 11 to 12 of 12") || strings.Contains(last, "=== page 1 ===") {
		t.Fatalf("the resumed run read:\n%s", last)
	}
	// A finished note is not resumed.
	refused(t, "resume a finished note", alice.do(http.MethodPost, fmt.Sprintf("/api/notes/%d/resume", note.ID), map[string]string{"provider": "anthropic"}), http.StatusConflict, "note_busy")
}

func TestIsolationLectureNotes(t *testing.T) {
	e := newEnv(t, func(o *options) { o.provider = (&noteModel{}).provider })
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	course := alice.course("OS")
	material := alice.pdf(course, "week1.pdf", handout())
	alice.key("anthropic", testKey("alice"))
	bob.key("anthropic", testKey("bob"))
	note := alice.awaitNote(alice.startNote(material, "anthropic").ID)

	for _, r := range []struct{ method, path string }{
		{http.MethodGet, fmt.Sprintf("/api/materials/%d", material)},
		{http.MethodGet, fmt.Sprintf("/api/materials/%d/file", material)},
		{http.MethodPost, fmt.Sprintf("/api/materials/%d/notes", material)},
		{http.MethodGet, fmt.Sprintf("/api/notes/%d", note.ID)},
		{http.MethodPost, fmt.Sprintf("/api/notes/%d/resume", note.ID)},
	} {
		var body any
		switch {
		case r.method == http.MethodPost:
			body = map[string]string{"provider": "anthropic"}
		}
		refused(t, "bob: "+r.method+" "+r.path, bob.do(r.method, r.path, body), http.StatusNotFound, "not_found")
	}
}
