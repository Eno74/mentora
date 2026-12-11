package web

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"harness/internal/extract/pdftest"
	"harness/internal/study"
	"harness/internal/study/store"
)

func storedFiles(t *testing.T, e *env) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.dataDir, "materials"))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

func TestUploadedPDFIsStoredUnderARandomNameAndReadAsText(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	pdf := pdftest.Text("Operating Systems\nWeek 1: processes and threads", "운영체제 1주차\n프로세스와 스레드의 차이")
	m := expect[materialView](t, alice.upload(course, "week 1 (final).pdf", pdf), http.StatusCreated)
	if m.Kind != "pdf" || m.Name != "week 1 (final).pdf" || m.Pages != 2 || m.TextPages != 2 || m.Size != int64(len(pdf)) || m.Chars < 60 {
		t.Fatalf("material: %+v", m)
	}
	files := storedFiles(t, e)
	if len(files) != 1 || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(files[0]) {
		t.Fatalf("stored files: %v", files)
	}
	if stored, err := os.ReadFile(filepath.Join(e.dataDir, "materials", files[0])); err != nil || !bytes.Equal(stored, pdf) {
		t.Fatalf("the stored file is not the upload: %v", err)
	}
	// The upload directory is not the web root, and no URL reaches a stored file by its stored name. The owner gets
	// the original back only from its material's file address, as an attachment (TestLectureNoteFromPDFToPageMappedBlocks).
	if strings.HasPrefix(filepath.Join(e.dataDir, "materials"), e.webDir) {
		t.Fatal("uploads are stored under the web root")
	}
	for _, path := range []string{"/" + files[0], "/materials/" + files[0], "/data/materials/" + files[0], "/api/materials/" + files[0]} {
		if rec := alice.do(http.MethodGet, path, nil); rec.Code == http.StatusOK || bytes.Contains(rec.Body.Bytes(), []byte("%PDF")) {
			t.Errorf("GET %s serves an uploaded file (%d)", path, rec.Code)
		}
	}
	if rec := alice.do(http.MethodGet, fmt.Sprintf("/api/materials/%d", m.ID), nil); bytes.Contains(rec.Body.Bytes(), []byte("%PDF")) {
		t.Errorf("the material's description carries the file")
	}
	// The text reached the job through the tool.
	model := &reader{}
	e.svc.NewProvider = model.provider
	alice.key("deepseek", testKey("alice"))
	if job := alice.await(alice.job(course, "deepseek", m.ID)); job.Status != "done" {
		t.Fatalf("job: %+v", job)
	}
	read := strings.Join(model.texts(), "")
	for _, want := range []string{"--- page 1 ---\nOperating Systems\nWeek 1: processes and threads", "--- page 2 ---\n운영체제 1주차\n프로세스와 스레드의 차이"} {
		if !strings.Contains(read, want) {
			t.Errorf("the model did not read %q; it read:\n%s", want, read)
		}
	}

	expect[struct{}](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/materials/%d", m.ID), nil), http.StatusNoContent)
	if left := storedFiles(t, e); len(left) != 0 {
		t.Errorf("deleting the material left its file: %v", left)
	}
}

func TestUploadTypeIsDecidedByContent(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	// The names lie; the bytes do not.
	if m := expect[materialView](t, alice.upload(course, "notes.pdf", []byte(lecture)), http.StatusCreated); m.Kind != "text" || m.Pages != 0 {
		t.Errorf("text named .pdf: %+v", m)
	}
	if m := expect[materialView](t, alice.upload(course, "handout.txt", pdftest.Text("A page of the lecture handout, long enough to count.")), http.StatusCreated); m.Kind != "pdf" || m.Pages != 1 {
		t.Errorf("PDF named .txt: %+v", m)
	}
	if m := expect[materialView](t, alice.upload(course, `..\..\..\etc/passwd`, []byte(lecture)), http.StatusCreated); m.Name != "passwd" {
		t.Errorf("path in the file name: %+v", m)
	}
	if m := expect[materialView](t, alice.upload(course, "../../", []byte(lecture)), http.StatusCreated); m.Name != "untitled" {
		t.Errorf("file name without a name: %+v", m)
	}
	for _, name := range storedFiles(t, e) {
		if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(name) {
			t.Errorf("stored under %q", name)
		}
	}
}

func TestUploadRefusals(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	manyPages := make([]string, study.MaxPDFPages+1)
	for i := range manyPages {
		manyPages[i] = "A page of the lecture handout."
	}
	cases := []struct {
		name   string
		file   string
		data   []byte
		status int
		code   string
	}{
		{"scanned PDF", "scan.pdf", pdftest.Scanned(4), http.StatusUnprocessableEntity, "no_text"},
		{"damaged PDF", "broken.pdf", pdftest.Text("A page of the lecture handout.")[:200], http.StatusUnprocessableEntity, "unreadable"},
		{"PDF with too many pages", "book.pdf", pdftest.Text(manyPages...), http.StatusUnprocessableEntity, "too_many_pages"},
		{"image", "slide.png", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00"), http.StatusUnsupportedMediaType, "unsupported_type"},
		{"word document", "notes.docx", []byte("PK\x03\x04\x14\x00\x06\x00\x08\x00\x00\x00!\x00"), http.StatusUnsupportedMediaType, "unsupported_type"},
		{"text in another encoding", "notes.txt", append([]byte(strings.Repeat("plain ascii line\n", 100)), []byte("caf\xe9 d\xe9j\xe0 vu")...), http.StatusUnprocessableEntity, "not_utf8"},
		{"empty file", "empty.txt", nil, http.StatusUnsupportedMediaType, "unsupported_type"},
		{"text file with nothing in it", "blank.txt", []byte("\n\n   \n"), http.StatusUnprocessableEntity, "no_text"},
		{"file over the size limit", "huge.pdf", append([]byte("%PDF-1.7\n"), make([]byte, study.MaxUploadBytes)...), http.StatusRequestEntityTooLarge, "too_large"},
		{"text file over its limit", "huge.txt", bytes.Repeat([]byte("lecture notes "), study.MaxTextBytes/14+1), http.StatusRequestEntityTooLarge, "too_large"},
	}
	for _, c := range cases {
		refused(t, c.name, alice.upload(course, c.file, c.data), c.status, c.code)
	}
	// A refused upload leaves nothing behind: no row, no file, no temporary file.
	if files := storedFiles(t, e); len(files) != 0 {
		t.Errorf("refused uploads left files: %v", files)
	}
	type courseBody struct {
		MaterialList []materialView `json:"material_list"`
	}
	if c := expect[courseBody](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", course), nil), http.StatusOK); len(c.MaterialList) != 0 {
		t.Errorf("refused uploads left materials: %+v", c.MaterialList)
	}

	notMultipart := alice.send(http.MethodPost, fmt.Sprintf("/api/courses/%d/materials", course), "text/plain", strings.NewReader(lecture))
	refused(t, "body that is not a form", notMultipart, http.StatusBadRequest, "invalid_request")
}

func TestUploadsPerCourseAreCapped(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	// Fill the course directly; the upload rate limit is a separate matter.
	us := e.svc.Store.ForUser(alice.userID)
	for i := range 50 {
		if _, err := us.AddMaterial(t.Context(), course, newMaterial(i)); err != nil {
			t.Fatal(err)
		}
	}
	refused(t, "51st material", alice.upload(course, "one-more.txt", []byte(lecture)), http.StatusConflict, "limit_reached")
	if files := storedFiles(t, e); len(files) != 0 {
		t.Errorf("the refused upload left a file: %v", files)
	}
}

func TestUploadsPerAccountAreCappedBySize(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	course := alice.course("OS")
	// An account that already holds almost its whole allowance, spread over two courses.
	us := e.svc.Store.ForUser(alice.userID)
	almost := newMaterial(1)
	almost.Size = store.MaxAccountBytes - 50
	if _, err := us.AddMaterial(t.Context(), alice.course("DB"), almost); err != nil {
		t.Fatal(err)
	}
	refused(t, "upload past the account's allowance", alice.upload(course, "w1.txt", []byte(lecture)), http.StatusConflict, "storage_full")
	if files := storedFiles(t, e); len(files) != 0 {
		t.Errorf("the refused upload left a file: %v", files)
	}
	// The allowance is per account.
	expect[materialView](t, bob.upload(bob.course("DB"), "w1.txt", []byte(lecture)), http.StatusCreated)
}

func TestUploadRateIsLimitedPerAccount(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	course := alice.course("OS")
	var last *httptest.ResponseRecorder
	for range 31 {
		last = alice.upload(course, "slide.png", []byte("\x89PNG\r\n\x1a\n\x00\x00"))
	}
	refused(t, "31st upload in the window", last, http.StatusTooManyRequests, "rate_limited")
	if last.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	// Another account is not affected.
	expect[materialView](t, bob.upload(bob.course("DB"), "w1.txt", []byte(lecture)), http.StatusCreated)
}
