package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// script writes an executable shell script and returns its path.
func script(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// Stand-ins for rhwp and LibreOffice that write what the real ones would,
// telling in the PDF what they were given.
const (
	fakeRHWP = `case "$1" in
export-pdf) printf '%%PDF-1.7 %s offline=%s' "$(basename "$2")" "$RHWP_WEBFONT_OFFLINE" > "$4" ;;
export-markdown)
	printf '두 번째 쪽' > "$4/document_002.md"
	printf '| 가 | 나 |' > "$4/document_010.md"
	printf '첫 쪽' > "$4/document_001.md" ;;
esac
`
	fakeSoffice = `out= ; for a; do [ "$prev" = --outdir ] && out=$a; prev=$a; done
printf '%%PDF-1.7 %s' "$*" > "$out/document.pdf"
`
)

func newTestConverter(t *testing.T, rhwp, soffice string, timeout time.Duration) *converter {
	return &converter{rhwp: rhwp, soffice: soffice, tmp: t.TempDir(), timeout: timeout, one: make(chan struct{}, 1)}
}

func post(t *testing.T, c *converter, format string, body []byte) (*httptest.ResponseRecorder, result) {
	t.Helper()
	rec := httptest.NewRecorder()
	c.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/convert?format="+format, bytes.NewReader(body)))
	var res result
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
	}
	return rec, res
}

func TestHWPComesBackAsPDFAndTheTextOfItsPages(t *testing.T) {
	c := newTestConverter(t, script(t, "rhwp", fakeRHWP), script(t, "soffice", fakeSoffice), 10*time.Second)
	for name, input := range map[string][]byte{
		"document.hwp":  []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1 an OLE file"),
		"document.hwpx": []byte("PK\x03\x04 a zip"),
	} {
		rec, res := post(t, c, "hwp", input)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if want := "%PDF-1.7 " + name + " offline=1"; string(res.PDF) != want {
			t.Errorf("PDF %q, want %q", res.PDF, want)
		}
		if strings.Join(res.Pages, "/") != "첫 쪽/두 번째 쪽/| 가 | 나 |" {
			t.Errorf("pages %q", res.Pages)
		}
	}
	// Nothing of a conversion stays behind.
	if left, _ := os.ReadDir(c.tmp); len(left) != 0 {
		t.Errorf("left in the temporary directory: %v", left)
	}
}

func TestPresentationKeepsItsHiddenSlides(t *testing.T) {
	c := newTestConverter(t, script(t, "rhwp", fakeRHWP), script(t, "soffice", fakeSoffice), 10*time.Second)
	rec, res := post(t, c, "pptx", []byte("PK\x03\x04 a zip"))
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(string(res.PDF), `--convert-to pdf:impress_pdf_Export:{"ExportHiddenSlides":{"type":"boolean","value":"true"}}`) ||
		!strings.HasSuffix(string(res.PDF), "document.pptx") || res.Pages != nil {
		t.Errorf("answer %q, pages %q", res.PDF, res.Pages)
	}
}

func TestConversionFailures(t *testing.T) {
	slow := newTestConverter(t, script(t, "rhwp", "sleep 30\n"), script(t, "soffice", fakeSoffice), 300*time.Millisecond)
	if rec, _ := post(t, slow, "hwp", []byte("PK\x03\x04")); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"timeout"`) {
		t.Errorf("slow: %d %s", rec.Code, rec.Body)
	}
	nothing := newTestConverter(t, script(t, "rhwp", "exit 0\n"), script(t, "soffice", "echo cannot >&2; exit 1\n"), 10*time.Second)
	for _, format := range []string{"hwp", "pptx"} {
		if rec, _ := post(t, nothing, format, []byte("PK\x03\x04")); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"failed"`) {
			t.Errorf("%s without a PDF: %d %s", format, rec.Code, rec.Body)
		}
	}
	if rec, _ := post(t, nothing, "docx", []byte("PK\x03\x04")); rec.Code != http.StatusBadRequest {
		t.Errorf("docx: %d", rec.Code)
	}
}

func TestServesOnItsSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "convert.sock")
	c := newTestConverter(t, script(t, "rhwp", fakeRHWP), script(t, "soffice", fakeSoffice), 10*time.Second)
	go func() { _ = serve(socket, c) }()
	deadline := time.Now().Add(5 * time.Second)
	for checkHealth(socket) != nil {
		if time.Now().After(deadline) {
			t.Fatal("the service did not come up")
		}
		time.Sleep(20 * time.Millisecond)
	}
	info, err := os.Stat(socket)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("socket: %v, %v", info.Mode(), err)
	}
}
