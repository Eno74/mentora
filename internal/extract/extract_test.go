package extract

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"harness/internal/extract/pdftest"
)

// The test binary doubles as the PDF worker, the way the server binary does.
func TestMain(m *testing.M) {
	RunWorkerIfRequested()
	os.Exit(m.Run())
}

var testLimits = Limits{MaxPages: 10, MaxChars: 5000, Timeout: 30 * time.Second}

func readPDF2(t *testing.T, data []byte, limits Limits) (Document, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upload")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return PDF(context.Background(), f, limits)
}

func TestSniffGoesByContent(t *testing.T) {
	korean := []byte("운영체제 1주차: 프로세스와 스레드")
	cases := []struct {
		name string
		head []byte
		want Kind
		ok   bool
	}{
		{"pdf", pdftest.Text("x")[:64], KindPDF, true},
		{"markdown", []byte("# Week 1\n\n- processes\n"), KindText, true},
		{"korean text", korean, KindText, true},
		{"sample cut inside a character", korean[:len(korean)-1], KindText, true},
		{"png", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), "", false},
		{"zip (docx, hwpx)", []byte("PK\x03\x04\x14\x00\x06\x00"), "", false},
		{"executable", []byte("\x7fELF\x02\x01\x01\x00"), "", false},
		{"latin-1 text", []byte("caf\xe9 au lait, d\xe9j\xe0 vu"), "", false},
		{"empty", nil, "", false},
	}
	for _, c := range cases {
		if got, ok := Sniff(c.head); got != c.want || ok != c.ok {
			t.Errorf("%s: got %q %v, want %q %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestTextFile(t *testing.T) {
	doc, err := Text([]byte("\xEF\xBB\xBF# Notes\r\nfirst line of the lecture\r\nsecond line\r\n"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Text != "# Notes\nfirst line of the lecture\nsecond line" || doc.Pages != 0 || doc.Chars != 45 {
		t.Fatalf("%+v", doc)
	}
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"latin-1":       {[]byte("caf\xe9 au lait is not valid UTF-8 text"), ErrNotUTF8},
		"binary":        {[]byte("looks like text until\x00\x01\x02 here it does not"), ErrUnreadable},
		"too long":      {[]byte(strings.Repeat("lecture ", 200)), ErrTooMuchText},
		"blank":         {[]byte(" \n\n\t\n"), ErrNoText},
		"only a number": {[]byte("42"), ErrNoText},
	} {
		if _, err := Text(c.data, 1000); !errors.Is(err, c.want) {
			t.Errorf("%s: err=%v, want %v", name, err, c.want)
		}
	}
}

func TestPDFTextComesOutInOrderWithPageMarkers(t *testing.T) {
	doc, err := readPDF2(t, pdftest.Text(
		"Operating Systems\nWeek 1: processes (and threads)",
		"운영체제 1주차\n프로세스와 스레드의 차이",
	), testLimits)
	if err != nil {
		t.Fatal(err)
	}
	want := "--- page 1 ---\nOperating Systems\nWeek 1: processes (and threads)\n\n--- page 2 ---\n운영체제 1주차\n프로세스와 스레드의 차이"
	if doc.Text != want {
		t.Fatalf("text:\n%q\nwant:\n%q", doc.Text, want)
	}
	if doc.Pages != 2 || doc.TextPages != 2 || doc.Chars != len([]rune(want)) {
		t.Fatalf("%+v", doc)
	}
}

// TeX writes no space characters: a word gap is a kerning number in a TJ
// array, and each new line is a Td move. Without both rules the words of a
// LaTeX handout run together.
func TestPDFWordGapsAndLineMovesBecomeSpacesAndNewlines(t *testing.T) {
	content := "BT /F1 10 Tf 72 700 Td [(Mutual)-333(exclusion)-333(with)-27(out)] TJ 0 -12 Td [(busy)-333(w)20(aiting)] TJ ET " +
		"BT /F1 10 Tf 1 0 0 1 72 650 Tm (same ) Tj 1 0 0 1 110 650 Tm (line) Tj 1 0 0 1 72 630 Tm (next line) Tj ET"
	doc, err := readPDF2(t, pdftest.Raw(content), testLimits)
	if err != nil {
		t.Fatal(err)
	}
	want := "--- page 1 ---\nMutual exclusion without\nbusy waiting\nsame line\nnext line"
	if doc.Text != want {
		t.Fatalf("text:\n%q\nwant:\n%q", doc.Text, want)
	}
}

func TestPDFWithoutTextSaysSo(t *testing.T) {
	// Many pages, so the page markers alone add up to many words.
	limits := testLimits
	limits.MaxPages = 50
	if _, err := readPDF2(t, pdftest.Scanned(40), limits); !errors.Is(err, ErrNoText) {
		t.Fatalf("scanned pages: err=%v, want ErrNoText", err)
	}
	// Page numbers alone are not content.
	if _, err := readPDF2(t, pdftest.Text("1", "2", "3"), testLimits); !errors.Is(err, ErrNoText) {
		t.Fatalf("page numbers only: err=%v, want ErrNoText", err)
	}
	// Two-byte codes shown with a font that has no character map decode to noise.
	noise := "BT /F9 12 Tf 72 700 Td <0001000200030004000500060007000800090010001100120013001400150016001700180019> Tj ET"
	if _, err := readPDF2(t, pdftest.Raw(noise), testLimits); !errors.Is(err, ErrNoText) {
		t.Fatalf("undecodable font: err=%v, want ErrNoText", err)
	}
}

func TestPDFCountsPagesThatHaveText(t *testing.T) {
	doc, err := readPDF2(t, pdftest.Raw(
		"0.9 g 72 72 468 648 re f",
		"BT 72 720 Td "+pdftest.Show("Only this page of the handout has real text.")+" ET",
		"0.9 g 72 72 468 648 re f",
	), testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Pages != 3 || doc.TextPages != 1 {
		t.Fatalf("pages=%d with text=%d", doc.Pages, doc.TextPages)
	}
}

func TestPDFLimits(t *testing.T) {
	pages := make([]string, 11)
	for i := range pages {
		pages[i] = "A page of the lecture handout."
	}
	if _, err := readPDF2(t, pdftest.Text(pages...), testLimits); !errors.Is(err, ErrTooManyPages) {
		t.Errorf("11 pages with a limit of 10: err=%v", err)
	}
	if _, err := readPDF2(t, pdftest.Text(strings.Repeat("lecture ", 1000)), testLimits); !errors.Is(err, ErrTooMuchText) {
		t.Errorf("8000 characters with a limit of 5000: err=%v", err)
	}
}

func TestPDFThatIsNotOneIsUnreadable(t *testing.T) {
	for name, data := range map[string][]byte{
		"header only":    []byte("%PDF-1.7\nthis is a text file with a PDF header\n"),
		"truncated file": pdftest.Text("A page of the lecture handout.")[:300],
	} {
		if _, err := readPDF2(t, data, testLimits); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: err=%v, want ErrUnreadable", name, err)
		}
	}
}

// Files built to hang or exhaust the parser. Each must come back as an error
// in bounded time; none may take the calling process with it.
func TestHostilePDFIsContained(t *testing.T) {
	page := "<< /Type /Page /Parent 2 0 R >>"
	hostile := map[string][]byte{
		// The page tree is its own child: endless descent.
		"cyclic page tree": pdftest.Assemble([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [2 0 R 2 0 R] /Count 2 >>",
		}, ""),
		// Each node has many children that are the root again.
		"page tree that fans out": pdftest.Assemble([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 3 0 R 3 0 R 3 0 R] /Count 4 >>",
			"<< /Type /Pages /Kids [2 0 R 2 0 R 2 0 R 2 0 R] /Count 4 >>",
		}, ""),
		// The cross-reference table names itself as its predecessor: the parser
		// reads it forever. Only killing the worker ends this one.
		"cross-reference table that is its own predecessor": pdftest.Assemble([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			page,
		}, "/Prev %d"),
		// A cross-reference stream that claims four billion objects: a table of
		// that size is over a hundred gigabytes.
		"object count of four billion": []byte("%PDF-1.7\n1 0 obj\n<< /Type /XRef /Size 4294967296 /W [1 2 1] /Root 2 0 R /Length 0 >>\nstream\n\nendstream\nendobj\nstartxref\n9\n%%EOF\n"),
	}
	limits := testLimits
	limits.Timeout = 3 * time.Second
	for name, data := range hostile {
		start := time.Now()
		_, err := readPDF2(t, data, limits)
		if !errors.Is(err, ErrUnreadable) && !errors.Is(err, ErrTooManyPages) {
			t.Errorf("%s: err=%v, want a refusal", name, err)
		}
		if elapsed := time.Since(start); elapsed > 15*time.Second {
			t.Errorf("%s: took %v", name, elapsed)
		}
	}
}
