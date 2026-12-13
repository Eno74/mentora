package web

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// The fixtures are made-up transcripts of one class (see
// internal/study/transcript/testdata); the roll call at their start names five
// invented students.
var fakeStudents = []string{"김철수", "이영희", "박민수", "최지우", "정하나"}

func transcriptFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "transcript", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// osSlides is the lecture PDF the fixture class was about.
func osSlides() []byte {
	return pdftest.Text(
		"Operating Systems\n1주차: 프로세스와 스레드",
		"Process\n프로세스는 실행 중인 프로그램이다\nPCB (process control block): 레지스터, 프로그램 카운터",
		"Thread\n스레드는 프로세스 안의 실행 흐름\n코드, 데이터, 힙을 공유하고 스택은 따로 가진다",
		"Context switch\n문맥 교환: 레지스터를 PCB에 저장하고 다음 프로세스를 불러온다",
	)
}

// uploadTo sends a file the way the page's upload forms do.
func (c *client) uploadTo(path, filename string, data []byte) *httptest.ResponseRecorder {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		c.e.t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = form.Close()
	return c.send(http.MethodPost, path, form.FormDataContentType(), &body)
}

func (c *client) uploadTranscript(materialID int64, filename string, data []byte) transcriptView {
	c.e.t.Helper()
	return expect[transcriptView](c.e.t, c.uploadTo(fmt.Sprintf("/api/materials/%d/transcripts", materialID), filename, data), http.StatusCreated)
}

// placer plays a model placing paragraphs: every paragraph on the last page
// it may go to, as said outside the material. It can fail a run first, and
// answer with a page out of range once.
type placer struct {
	mu       sync.Mutex
	tasks    []string
	rejected []string
	fail     bool
	wrong    bool
	memory   string // what the model proposes to remember
}

var paragraphHead = regexp.MustCompile(`--- paragraph (\d+)[^\n]*?(?:, page (\d+)|, one of pages (\d+) to (\d+)) ---`)

func (m *placer) provider(string, string) (llm.Provider, error) {
	return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		task := req.Messages[0].Text
		if len(req.Messages) == 1 {
			m.tasks = append(m.tasks, task)
			if m.fail {
				m.fail = false
				return nil, &llm.Error{Provider: "anthropic", Kind: llm.KindUnavailable, Status: 529}
			}
		} else {
			m.rejected = append(m.rejected, req.Messages[len(req.Messages)-1].ToolResults[0].Content)
		}
		var placed []map[string]any
		for _, h := range paragraphHead.FindAllStringSubmatch(task, -1) {
			seq, _ := strconv.Atoi(h[1])
			page, _ := strconv.Atoi(h[2] + h[4])
			if m.wrong {
				page += 10
			}
			placed = append(placed, map[string]any{"paragraph": seq, "page": page, "kind": "extra"})
		}
		m.wrong = false
		return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{"placed": placed, "memory": m.memory})), nil
	}), nil
}

// awaitTranscript polls a transcript as the lecture screen does until its job settles.
func (c *client) awaitTranscript(id int64) transcriptView {
	c.e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		v := expect[transcriptView](c.e.t, c.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d", id), nil), http.StatusOK)
		if v.Status == "done" || v.Status == "failed" {
			return v
		}
		if time.Now().After(deadline) {
			c.e.t.Fatalf("transcript %d still %s", id, v.Status)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The roll call never reaches the database, the file is not kept, and the
// paragraphs are placed on the pages of the lecture.
func TestTranscriptUploadHidesTheRollCallAndPlacesParagraphs(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	material := alice.pdf(course, "week1.pdf", osSlides())

	for _, file := range []string{"class.srt", "class.vtt", "class.txt"} {
		v := alice.uploadTranscript(material, file, transcriptFile(t, file))
		if v.Format != strings.TrimPrefix(filepath.Ext(file), ".") || v.RollCalls != 1 || v.Names != 5 || v.Masked != 1 || len(v.Materials) != 1 || v.Materials[0].ID != material {
			t.Fatalf("%s: %+v", file, v)
		}
		if v.Pending == 0 || v.Status != "ready" {
			t.Fatalf("%s: nothing left for a model: %+v", file, v)
		}
		got := expect[transcriptView](t, alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d", v.ID), nil), http.StatusOK)
		pages := map[string]int{}
		for _, p := range got.Items {
			for _, name := range fakeStudents {
				if strings.Contains(p.Text, name) {
					t.Fatalf("%s: %s kept in %q", file, name, p.Text)
				}
			}
			if (p.Start < 0) != (file == "class.txt") {
				t.Errorf("%s: paragraph %d at %d", file, p.Seq, p.Start)
			}
			switch {
			case strings.Contains(p.Text, "process control block"):
				pages["pcb"] = p.Page
			case strings.Contains(p.Text, "시험에 꼭 나옵니다"):
				pages["exam"] = p.Page
				if p.Kind != "explain" {
					t.Errorf("%s: talk about the exam on the page is %s", file, p.Kind)
				}
			case strings.Contains(p.Text, "context switch"):
				pages["switch"] = p.Page
			}
		}
		if pages["pcb"] != 2 || pages["exam"] != 2 || pages["switch"] != 4 {
			t.Errorf("%s: pages %v", file, pages)
		}
	}

	// The names are nowhere in the stored data, and the upload left no file.
	if _, err := e.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(filepath.Join(e.dataDir, "study.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range fakeStudents {
		if bytes.Contains(stored, []byte(name)) {
			t.Fatalf("%s is in the database file", name)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(e.dataDir, "materials")); len(entries) != 1 {
		t.Fatalf("stored files: %d, want only the PDF", len(entries))
	}

	type materialBody struct {
		Transcripts []transcriptView `json:"transcripts"`
	}
	if listed := expect[materialBody](t, alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d", material), nil), http.StatusOK).Transcripts; len(listed) != 3 {
		t.Fatalf("material lists %d transcripts", len(listed))
	}

	// Only a UTF-8 transcript, of a PDF material.
	text := alice.material(course, "notes.txt", lecture)
	refused(t, "a text material", alice.uploadTo(fmt.Sprintf("/api/materials/%d/transcripts", text), "class.srt", transcriptFile(t, "class.srt")), http.StatusBadRequest, "not_pdf")
	refused(t, "UTF-16", alice.uploadTo(fmt.Sprintf("/api/materials/%d/transcripts", material), "class.txt", []byte("\xff\xfe\x00a")), http.StatusUnprocessableEntity, "not_utf8")
	refused(t, "empty", alice.uploadTo(fmt.Sprintf("/api/materials/%d/transcripts", material), "class.srt", []byte("\n\n")), http.StatusUnprocessableEntity, "transcript_empty")
}

// The paragraphs left open are placed by a model in a job the student starts;
// what it decides is saved, a failed job is resumed with what is still open,
// and the course lists the off-material remarks.
func TestTranscriptPlacementJob(t *testing.T) {
	model := &placer{fail: true, wrong: true}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	material := alice.pdf(course, "week1.pdf", osSlides())
	v := alice.uploadTranscript(material, "class.srt", transcriptFile(t, "class.srt"))
	pending := v.Pending

	refused(t, "no key", alice.do(http.MethodPost, fmt.Sprintf("/api/transcripts/%d/place", v.ID), map[string]string{"provider": "anthropic"}), http.StatusConflict, "key_missing")
	alice.key("anthropic", testKey("alice"))
	alice.remember(course, "exam", "자료 밖 내용도 출제됨")
	alice.remember(course, "note_rule", "용어는 영어 병기")
	model.memory = "수업 중 설명도 시험에 나온다고 함"

	started := expect[transcriptView](t, alice.do(http.MethodPost, fmt.Sprintf("/api/transcripts/%d/place", v.ID), map[string]string{"provider": "anthropic"}), http.StatusOK)
	if started.Status != "queued" && started.Status != "running" {
		t.Fatalf("started: %+v", started)
	}
	failed := alice.awaitTranscript(v.ID)
	if failed.Status != "failed" || failed.Error == nil || failed.Error.Code != "provider_unavailable" || failed.Pending != pending {
		t.Fatalf("failed: %+v", failed)
	}

	expect[transcriptView](t, alice.do(http.MethodPost, fmt.Sprintf("/api/transcripts/%d/place", v.ID), map[string]string{"provider": "anthropic"}), http.StatusOK)
	done := alice.awaitTranscript(v.ID)
	if done.Status != "done" || done.Pending != 0 || done.FinishedAt == 0 || done.Model == "" {
		t.Fatalf("done: %+v", done)
	}
	byModel := 0
	for _, p := range done.Items {
		if p.Decided == "pending" {
			t.Errorf("paragraph %d still pending", p.Seq)
		}
		if p.Decided == "model" {
			byModel++
			if p.Kind != "extra" {
				t.Errorf("paragraph %d: %s", p.Seq, p.Kind)
			}
			if strings.Contains(p.Text, "리눅스") && p.Page != 3 {
				t.Errorf("the story went to page %d, want 3 (the last it may go to)", p.Page)
			}
		}
	}
	if byModel != pending {
		t.Errorf("%d placed by the model, want %d", byModel, pending)
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	// A page outside the paragraph's choices was sent back.
	if len(model.rejected) != 1 || !strings.Contains(model.rejected[0], "may go to pages") {
		t.Errorf("rejections: %q", model.rejected)
	}
	// The model saw the candidate pages and no student's name.
	last := model.tasks[len(model.tasks)-1]
	if !strings.Contains(last, "=== page 2 ===") || !strings.Contains(last, "리눅스") {
		t.Errorf("the model was given:\n%s", last)
	}
	// With the course's memory about the exam, and only that.
	if !strings.Contains(last, "=== memory ===\nThis course:\n- [exam] 자료 밖 내용도 출제됨\n=== end of memory ===") || strings.Contains(last, "영어 병기") {
		t.Errorf("the memory the model was given:\n%s", last)
	}
	// What the model noticed about the exam is kept, the AI's to change.
	list := alice.memories(course)
	if len(list.Memories) != 3 || list.Memories[2].Text != model.memory || list.Memories[2].Source != "transcript" || list.Memories[2].Kind != "exam" || list.Memories[2].Locked {
		t.Errorf("memories after the job: %+v", list)
	}
	for _, task := range model.tasks {
		for _, name := range fakeStudents {
			if strings.Contains(task, name) {
				t.Fatalf("%s was sent to the model", name)
			}
		}
	}
	refused(t, "place a finished transcript", alice.do(http.MethodPost, fmt.Sprintf("/api/transcripts/%d/place", v.ID), map[string]string{"provider": "anthropic"}), http.StatusConflict, "transcript_busy")

	// The course's collection: what is not in the material.
	type remark struct {
		MaterialID   int64  `json:"material_id"`
		MaterialName string `json:"material_name"`
		Page         int    `json:"page"`
		Kind         string `json:"kind"`
		Text         string `json:"text"`
		Start        int64  `json:"start"`
	}
	type remarks struct {
		Memories []memoryView `json:"memories"`
		Extra    []remark     `json:"extra"`
		Exam     []remark     `json:"exam"` // no longer sent
	}
	r := expect[remarks](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/remarks", course), nil), http.StatusOK)
	// With what the job noticed about the exam, now a memory too.
	if len(r.Memories) != 2 || r.Memories[0].Text != "자료 밖 내용도 출제됨" || r.Memories[1].Text != model.memory || r.Exam != nil || len(r.Extra) != pending {
		t.Fatalf("remarks: %+v", r)
	}
	for _, x := range r.Extra {
		if x.MaterialID != material || x.MaterialName != "week1.pdf" || x.Kind != "extra" || strings.Contains(x.Text, "시험에 꼭 나옵니다") {
			t.Fatalf("remark: %+v", x)
		}
	}

	// Paragraphs kept as 'exam' before that kind was removed stay in the
	// table and read as explain (placed by their text) or extra (otherwise).
	var examSeq, modelSeq int
	for _, p := range done.Items {
		switch {
		case strings.Contains(p.Text, "시험에 꼭 나옵니다"):
			examSeq = p.Seq
		case p.Decided == "model" && modelSeq == 0:
			modelSeq = p.Seq
		}
	}
	if _, err := e.db.Exec(`UPDATE transcript_paragraphs SET kind = 'exam' WHERE transcript_id = ? AND seq IN (?, ?)`, v.ID, examSeq, modelSeq); err != nil {
		t.Fatal(err)
	}
	legacy := expect[transcriptView](t, alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d", v.ID), nil), http.StatusOK)
	for _, p := range legacy.Items {
		if (p.Seq == examSeq && p.Kind != "explain") || (p.Seq == modelSeq && p.Kind != "extra") {
			t.Errorf("legacy exam paragraph %d (%s) reads as %s", p.Seq, p.Decided, p.Kind)
		}
	}
	if r := expect[remarks](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/remarks", course), nil), http.StatusOK); len(r.Extra) != pending {
		t.Fatalf("remarks with legacy rows: %d, want %d", len(r.Extra), pending)
	}
	type courseBody struct {
		Transcripts []transcriptView `json:"transcripts"`
	}
	if c := expect[courseBody](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", course), nil), http.StatusOK); len(c.Transcripts) != 1 || c.Transcripts[0].Status != "done" {
		t.Fatalf("course: %+v", c)
	}

	// Deleting the transcript takes its remarks with it.
	expect[struct{}](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/transcripts/%d", v.ID), nil), http.StatusNoContent)
	if r := expect[remarks](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d/remarks", course), nil), http.StatusOK); len(r.Extra) != 0 {
		t.Fatalf("remarks after delete: %+v", r)
	}
}

func TestIsolationTranscripts(t *testing.T) {
	e := newEnv(t, func(o *options) { o.provider = (&placer{}).provider })
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	course := alice.course("OS")
	material := alice.pdf(course, "week1.pdf", osSlides())
	v := alice.uploadTranscript(material, "class.srt", transcriptFile(t, "class.srt"))
	bob.key("anthropic", testKey("bob"))

	refused(t, "bob: upload to alice's material", bob.uploadTo(fmt.Sprintf("/api/materials/%d/transcripts", material), "class.srt", transcriptFile(t, "class.srt")), http.StatusNotFound, "not_found")
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, fmt.Sprintf("/api/transcripts/%d", v.ID), nil},
		{http.MethodPost, fmt.Sprintf("/api/transcripts/%d/place", v.ID), map[string]string{"provider": "anthropic"}},
		{http.MethodDelete, fmt.Sprintf("/api/transcripts/%d", v.ID), nil},
		{http.MethodGet, fmt.Sprintf("/api/courses/%d/remarks", course), nil},
	} {
		refused(t, "bob: "+r.method+" "+r.path, bob.do(r.method, r.path, r.body), http.StatusNotFound, "not_found")
	}
	// Still there for alice.
	expect[transcriptView](t, alice.do(http.MethodGet, fmt.Sprintf("/api/transcripts/%d", v.ID), nil), http.StatusOK)
}
