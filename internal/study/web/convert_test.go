package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/extract/pdftest"
	"harness/internal/study"
	"harness/internal/study/store"
)

// fakeConverter stands in for cmd/study-convert on a Unix socket: it answers
// a PDF of pages pages, without text, as rhwp draws one, and for an HWP
// document the Markdown of each page.
type fakeConverter struct {
	socket string
	mu     sync.Mutex
	pages  int    // of the PDF it makes
	fail   string // the error it answers instead, when not ""
	seen   []string
	srv    *http.Server
}

func newFakeConverter(t *testing.T, pages int) *fakeConverter {
	t.Helper()
	c := &fakeConverter{socket: filepath.Join(t.TempDir(), "convert.sock"), pages: pages}
	c.start(t)
	return c
}

func (c *fakeConverter) start(t *testing.T) {
	t.Helper()
	l, err := net.Listen("unix", c.socket)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /convert", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		format, pages, fail := r.URL.Query().Get("format"), c.pages, c.fail
		c.seen = append(c.seen, fmt.Sprintf("%s %d", format, len(data)))
		c.mu.Unlock()
		if fail != "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": fail})
			return
		}
		out := map[string]any{"pdf": pdftest.Scanned(pages)}
		if format == "hwp" {
			var md []string
			for i := range pages {
				md = append(md, fmt.Sprintf("운영체제 강의 자료\n%d쪽: 스케줄러는 준비 큐에서 다음 프로세스를 고른다.\n\n| 알고리즘 | 선점 |\n| --- | --- |\n| RR | 예 |\n", i+1))
			}
			out["pages"] = md
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	c.srv = &http.Server{Handler: mux}
	go func() { _ = c.srv.Serve(l) }()
	t.Cleanup(func() { _ = c.srv.Close() })
}

func (c *fakeConverter) set(pages int, fail string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pages, c.fail = pages, fail
}

func (c *fakeConverter) requests() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.seen)
}

type pdfMaterial struct {
	materialView
	PageTexts []string `json:"page_texts"`
}

func (c *client) pdfMaterial(id int64) pdfMaterial {
	c.e.t.Helper()
	return expect[pdfMaterial](c.e.t, c.do(http.MethodGet, fmt.Sprintf("/api/materials/%d", id), nil), http.StatusOK)
}

// awaitPDF waits for RunConversions to settle a material.
func (c *client) awaitPDF(id int64) pdfMaterial {
	c.e.t.Helper()
	for range 200 {
		m := c.pdfMaterial(id)
		if m.PDFState != store.PDFPending {
			return m
		}
		time.Sleep(25 * time.Millisecond)
	}
	c.e.t.Fatalf("material %d still waits for its PDF", id)
	return pdfMaterial{}
}

func (c *client) materialText(id int64) string {
	c.e.t.Helper()
	var text string
	if err := c.e.db.QueryRow(`SELECT text FROM materials WHERE id = ?`, id).Scan(&text); err != nil {
		c.e.t.Fatal(err)
	}
	return text
}

// An HWP document becomes the PDF the converter drew, read in the PDF's
// pages with the converter's text of each; the original is kept apart and
// deleted with it.
func TestHWPIsKeptAsItsPDF(t *testing.T) {
	model := &noteModel{}
	e := newEnv(t, func(o *options) { o.provider = model.provider })
	conv := newFakeConverter(t, 3)
	e.svc.Converter = study.NewConverter(conv.socket)
	alice := e.signIn("alice@example.com")
	course := alice.course("운영체제")
	hwp := hwpFile(t, "lecture.hwp")
	m := expect[materialView](t, alice.upload(course, "3주차 스케줄링.hwp", hwp), http.StatusCreated)
	if m.Kind != "pdf" || m.Pages != 3 || m.PDFState != store.PDFDone || m.TextPages != 3 {
		t.Fatalf("material: %+v", m)
	}
	if got := conv.requests(); !slices.Equal(got, []string{fmt.Sprintf("hwp %d", len(hwp))}) {
		t.Errorf("converter got %q", got)
	}
	rec := alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d/file", m.ID), nil)
	pdf := pdftest.Scanned(3)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pdf) || rec.Header().Get("Content-Length") != fmt.Sprint(len(pdf)) || m.Size != int64(len(pdf)) {
		t.Fatalf("file: %d, %d bytes, Content-Length %s, size %d", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"), m.Size)
	}
	if text := alice.materialText(m.ID); !strings.HasPrefix(text, "--- page 1 ---\n운영체제 강의 자료\n1쪽:") ||
		!strings.Contains(text, "\n\n--- page 3 ---\n운영체제 강의 자료\n3쪽:") || !strings.Contains(text, "| RR | 예 |") {
		t.Errorf("text:\n%s", text)
	}
	if files := storedFiles(t, e); len(files) != 2 {
		t.Fatalf("stored: %v, want the original and the PDF", files)
	}
	// A lecture note reads the converter's text of the PDF's pages, which
	// draws its letters as shapes.
	alice.key("anthropic", testKey("alice"))
	if note := alice.awaitNote(alice.startNote(m.ID, "anthropic").ID); note.Status != "done" || note.Pages != 3 {
		t.Fatalf("note: %+v", note)
	}
	if task := model.runs()[0]; !strings.Contains(task, "pages 1 to 3 of 3") || !strings.Contains(task, "3쪽: 스케줄러는 준비 큐에서") || !strings.Contains(task, "| RR | 예 |") {
		t.Errorf("the model was given:\n%s", task)
	}
	expect[any](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/materials/%d", m.ID), nil), http.StatusNoContent)
	if files := storedFiles(t, e); len(files) != 0 {
		t.Errorf("deleting left %v", files)
	}
}

// A presentation becomes its PDF, with the slides' own text: a slide is a
// page of both. A PDF whose pages are not the slides is not taken.
func TestPPTXIsKeptAsItsPDF(t *testing.T) {
	e := newEnv(t)
	conv := newFakeConverter(t, 3)
	e.svc.Converter = study.NewConverter(conv.socket)
	alice := e.signIn("alice@example.com")
	course := alice.course("운영체제")
	pptx := hwpFile(t, "lecture.pptx")
	up := expect[study.InboxUpload](t, alice.drop("4주차 메모리.pptx", pptx, course, ""), http.StatusCreated)
	if up.Format != "pptx" {
		t.Fatalf("upload: %+v", up)
	}
	res := expect[struct {
		Results []study.InboxResult `json:"results"`
	}](t, alice.do(http.MethodPost, "/api/inbox/apply", map[string]any{"ids": []int64{up.ID}, "provider": "", "today": "2026-03-20"}), http.StatusOK).Results
	if len(res) != 1 || !res[0].OK {
		t.Fatalf("apply: %+v", res)
	}
	m := alice.pdfMaterial(res[0].MaterialID)
	if m.Kind != "pdf" || m.Pages != 3 || m.PDFState != store.PDFDone || len(m.PageTexts) != 0 {
		t.Fatalf("material: %+v", m)
	}
	if text := alice.materialText(m.ID); !strings.Contains(text, "--- page 3 ---\n페이지 교체\nFIFO\nLRU\n[발표자 노트]") {
		t.Errorf("text:\n%s", text)
	}

	// Two pages for three slides.
	conv.set(2, "")
	m2 := expect[materialView](t, alice.upload(course, "4주차 (사본).pptx", pptx), http.StatusCreated)
	if m2.Kind != "text" || m2.Pages != 3 || m2.PDFState != store.PDFFailed || m2.PDFReason != "pages" {
		t.Fatalf("material of a PDF of other pages: %+v", m2)
	}
}

// A document the converter cannot draw stays text with pages and says why;
// the student can have it converted again, and one the converter did not
// answer for is converted when it does.
func TestUnconvertedDocumentsStayTextAndAreConvertedLater(t *testing.T) {
	e := newEnv(t)
	conv := newFakeConverter(t, 3)
	conv.set(3, "failed")
	e.svc.Converter = study.NewConverter(conv.socket)
	go e.svc.RunConversions(t.Context())
	alice := e.signIn("alice@example.com")
	course := alice.course("운영체제")
	m := expect[materialView](t, alice.upload(course, "3주차.hwp", hwpFile(t, "lecture.hwp")), http.StatusCreated)
	if m.Kind != "text" || m.Pages != 4 || m.PDFState != store.PDFFailed || m.PDFReason != "failed" {
		t.Fatalf("material: %+v", m)
	}
	if got := alice.pdfMaterial(m.ID).PageTexts; len(got) != 4 {
		t.Fatalf("page texts: %q", got)
	}
	conv.set(3, "")
	again := expect[materialView](t, alice.do(http.MethodPost, fmt.Sprintf("/api/materials/%d/convert", m.ID), nil), http.StatusOK)
	if again.PDFState != store.PDFPending {
		t.Fatalf("converting again: %+v", again)
	}
	if done := alice.awaitPDF(m.ID); done.Kind != "pdf" || done.Pages != 3 || done.PDFState != store.PDFDone {
		t.Fatalf("converted again: %+v", done)
	}
	refused(t, "a PDF already", alice.do(http.MethodPost, fmt.Sprintf("/api/materials/%d/convert", m.ID), nil), http.StatusBadRequest, "not_convertible")

	// The converter is down: the upload is taken as text and waits.
	_ = conv.srv.Close()
	m3 := expect[materialView](t, alice.upload(course, "3주차 (사본).hwpx", hwpFile(t, "lecture.hwpx")), http.StatusCreated)
	if m3.Kind != "text" || m3.PDFState != store.PDFPending {
		t.Fatalf("material while the converter is down: %+v", m3)
	}
	conv.start(t)
	if done := alice.awaitPDF(m3.ID); done.Kind != "pdf" || done.PDFState != store.PDFDone {
		t.Fatalf("converted when the converter came back: %+v", done)
	}
}

// The materials there were before (020_pptx and older: text with pages) are
// converted after the server starts, unless something goes by their pages
// and the PDF's are others.
func TestEarlierMaterialsAreConverted(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("운영체제")
	// Taken without a converter, as before.
	plain := expect[materialView](t, alice.upload(course, "3주차.hwp", hwpFile(t, "lecture.hwp")), http.StatusCreated)
	paired := expect[materialView](t, alice.upload(course, "3주차 (사본).hwpx", hwpFile(t, "lecture.hwpx")), http.StatusCreated)
	if plain.Kind != "text" || plain.PDFState != "" {
		t.Fatalf("without a converter: %+v", plain)
	}
	alice.uploadTranscript(paired.ID, "class.srt", transcriptFile(t, "class.srt"))
	// What 024_office_pdf marks.
	if _, err := e.db.Exec(`UPDATE materials SET pdf_state = 'pending' WHERE kind = 'text' AND pages > 0`); err != nil {
		t.Fatal(err)
	}
	conv := newFakeConverter(t, 3)
	e.svc.Converter = study.NewConverter(conv.socket)
	go e.svc.RunConversions(t.Context())
	if done := alice.awaitPDF(plain.ID); done.Kind != "pdf" || done.Pages != 3 {
		t.Errorf("converted: %+v", done)
	}
	if kept := alice.awaitPDF(paired.ID); kept.Kind != "text" || kept.Pages != 4 || kept.PDFState != store.PDFFailed || kept.PDFReason != "pages_used" {
		t.Errorf("with a transcript on its pages: %+v", kept)
	}
}

// A dropped HWP waits as its PDF; discarding it removes both files.
func TestDroppedHWPWaitsAsItsPDF(t *testing.T) {
	e := newEnv(t)
	conv := newFakeConverter(t, 3)
	e.svc.Converter = study.NewConverter(conv.socket)
	alice := e.signIn("alice@example.com")
	up := expect[study.InboxUpload](t, alice.drop("3주차.hwp", hwpFile(t, "lecture.hwp"), 0, ""), http.StatusCreated)
	if v := item(t, alice.inbox(), up.ID); v.Pages != 3 {
		t.Fatalf("waiting: %+v", v)
	}
	if files := storedFiles(t, e); len(files) != 2 {
		t.Fatalf("stored: %v", files)
	}
	expect[any](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/inbox/%d", up.ID), nil), http.StatusNoContent)
	if files := storedFiles(t, e); len(files) != 0 {
		t.Errorf("discarding left %v", files)
	}
}
