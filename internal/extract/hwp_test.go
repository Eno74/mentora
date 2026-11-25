package extract

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"harness/internal/extract/hwptest"
	"harness/internal/extract/pdftest"
)

func readBytes(kind Kind, data []byte) (Document, error) {
	return Bytes(context.Background(), kind, data, Limits{MaxPages: 10, MaxChars: 20_000, Timeout: 20 * time.Second})
}

func TestHWPParagraphsComeOutAsLines(t *testing.T) {
	doc, err := readBytes(KindHWP, hwptest.HWP("2026 대학생 창업 아이디어 공모전", "접수 기간: 2026년 12월 1일까지", "Eligibility: undergraduate students"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "2026 대학생 창업 아이디어 공모전\n접수 기간: 2026년 12월 1일까지\nEligibility: undergraduate students"; doc.Text != want {
		t.Fatalf("text %q, want %q", doc.Text, want)
	}
}

// A document large enough that its body leaves the small-stream area and is
// read through the main allocation table.
func TestHWPLargeBodyIsReadThroughTheMainTable(t *testing.T) {
	var paragraphs []string
	for i := range 400 {
		paragraphs = append(paragraphs, fmt.Sprintf("문단 %d: 심사 기준 항목 %d번은 창의성 %d점입니다.", i, i*7919%1000, i*104729%100))
	}
	data := hwptest.HWP(paragraphs...)
	doc, err := readBytes(KindHWP, data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Text != strings.Join(paragraphs, "\n") {
		t.Fatalf("%d characters read, want %d", doc.Chars, len([]rune(strings.Join(paragraphs, "\n"))))
	}
}

// Control codes: a tab and a table anchor take eight units each; a line break
// and a non-breaking space take one.
func TestHWPControlCodesAreSkippedByTheirWidth(t *testing.T) {
	u := func(s string) []uint16 {
		var out []uint16
		for _, r := range s {
			out = append(out, uint16(r))
		}
		return out
	}
	eight := func(code uint16) []uint16 { return []uint16{code, 'X', 'X', 'X', 'X', 'X', 'X', code} }
	var para []uint16
	para = append(para, u("Prize")...)
	para = append(para, eight(9)...) // tab
	para = append(para, u("1,000,000 KRW")...)
	para = append(para, eight(11)...) // table or drawing object
	para = append(para, 10)           // line break
	para = append(para, u("second")...)
	para = append(para, 30) // non-breaking space
	para = append(para, u("line of the notice")...)
	doc, err := readBytes(KindHWP, hwptest.HWPRaw(hwptest.Compressed, para))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Prize 1,000,000 KRW\nsecond line of the notice"; doc.Text != want {
		t.Fatalf("text %q, want %q", doc.Text, want)
	}
}

func TestHWPXParagraphsComeOutAsLines(t *testing.T) {
	doc, err := readBytes(KindHWPX, hwptest.HWPX("제출 서류: 기획서 <10쪽 이내>", "심사 기준 & 배점: 창의성 40, 완성도 30"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "제출 서류: 기획서 <10쪽 이내>\n심사 기준 & 배점: 창의성 40, 완성도 30"; doc.Text != want {
		t.Fatalf("text %q, want %q", doc.Text, want)
	}
}

func TestHangulDocumentsThatCannotBeRead(t *testing.T) {
	good := hwptest.HWP("A notice long enough to count as text for the reader.")
	text := []uint16{'s', 'e', 'c', 'r', 'e', 't', ' ', 't', 'e', 'x', 't', ' ', 'o', 'f', ' ', 't', 'h', 'e', ' ', 'n', 'o', 't', 'i', 'c', 'e'}
	for name, c := range map[string]struct {
		kind Kind
		data []byte
		want error
	}{
		"password-protected":            {KindHWP, hwptest.HWPRaw(hwptest.Compressed|hwptest.Encrypted, text), ErrUnreadable},
		"distribution document":         {KindHWP, hwptest.HWPRaw(hwptest.Compressed|hwptest.Distributed, text), ErrUnreadable},
		"compound file that is not HWP": {KindHWP, hwptest.Compound(map[string][]byte{"BodyText/Section0": []byte("x")}), ErrUnreadable},
		"truncated":                     {KindHWP, good[:700], ErrUnreadable},
		"no text":                       {KindHWP, hwptest.HWP("", ""), ErrNoText},
		"zip that is not HWPX":          {KindHWPX, hwptest.Zip(map[string]string{"word/document.xml": "<w:document/>"}), ErrUnreadable},
		"not a zip":                     {KindHWPX, []byte("PK\x03\x04 nothing follows"), ErrUnreadable},
		"broken XML":                    {KindHWPX, hwptest.Zip(map[string]string{"Contents/section0.xml": "<sec><p><t>unclosed"}), ErrUnreadable},
		"more text than allowed":        {KindHWPX, hwptest.HWPX(strings.Repeat("공모전 ", 10_000)), ErrTooMuchText},
		// A few kilobytes that inflate to megabytes of text. (The test builds
		// the document in its own memory, so it is megabytes and not more.)
		"zip bomb":     {KindHWPX, hwptest.HWPX(strings.Repeat("A", 8<<20)), ErrTooMuchText},
		"unknown kind": {KindHTML, []byte("<html>"), ErrUnreadable},
	} {
		start := time.Now()
		if _, err := readBytes(c.kind, c.data); !errors.Is(err, c.want) {
			t.Errorf("%s: err=%v, want %v", name, err, c.want)
		}
		if elapsed := time.Since(start); elapsed > 15*time.Second {
			t.Errorf("%s: took %v", name, elapsed)
		}
	}
}

// A chain that points back at itself must end, whatever comes out: the reader
// stops at the size of the file.
func TestCompoundFileChainLoopEnds(t *testing.T) {
	looped := hwptest.HWP("A notice long enough to count as text for the reader.")
	fatAt := 512 * (1 + int(binary.LittleEndian.Uint32(looped[0x4C:])))
	binary.LittleEndian.PutUint32(looped[fatAt:], 0)
	start := time.Now()
	_, _ = readBytes(KindHWP, looped)
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("took %v", elapsed)
	}
}

func TestSniffWeb(t *testing.T) {
	for name, c := range map[string]struct {
		head  []byte
		kind  Kind
		media string
	}{
		"pdf":           {pdftest.Text("x"), KindPDF, ""},
		"hwp":           {hwptest.HWP("x"), KindHWP, ""},
		"hwpx":          {hwptest.HWPX("x"), KindHWPX, ""},
		"png":           {[]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), KindImage, "image/png"},
		"jpeg":          {[]byte("\xFF\xD8\xFF\xE0\x00\x10JFIF"), KindImage, "image/jpeg"},
		"gif":           {[]byte("GIF89a\x01\x00"), KindImage, "image/gif"},
		"webp":          {[]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), KindImage, "image/webp"},
		"html":          {[]byte("\n<!DOCTYPE html><html><body>공고</body></html>"), KindHTML, ""},
		"euc-kr html":   {[]byte("<html><head><meta charset=euc-kr><title>\xb0\xf8\xb0\xed</title>"), KindHTML, ""},
		"html fragment": {[]byte("<div class=notice>hello</div>"), KindHTML, ""},
		"plain text":    {[]byte("Deadline: 2026-12-01"), KindText, ""},
	} {
		kind, media, ok := SniffWeb(c.head[:min(len(c.head), 2048)])
		if !ok || kind != c.kind || media != c.media {
			t.Errorf("%s: %q %q %v", name, kind, media, ok)
		}
	}
	if _, _, ok := SniffWeb([]byte("\x7fELF\x02\x01\x01\x00\x00\x00")); ok {
		t.Error("an executable was given a kind")
	}
}

func TestHTMLGivesVisibleTextLinksAndImages(t *testing.T) {
	base, _ := url.Parse("https://contest.example/notice/view?id=7")
	page, err := HTML([]byte(`<!doctype html><html><head><title> 2026  AI
 공모전 </title><meta property="og:image" content="/img/poster.jpg">
<style>body{color:red}</style><script>var secret = "do not read";</script></head>
<body><nav><a href="/">Home</a></nav>
<h1>2026 AI 공모전</h1><p>접수 마감:&nbsp;<b>2026-12-01</b></p>
<table><tr><th>항목</th><th>배점</th></tr><tr><td>창의성</td><td>40</td></tr></table>
<img src="poster.png" alt="포스터"><img data-src="//cdn.example/lazy.webp" src="data:image/gif;base64,AAAA">
<a href="rules.pdf">공모 요강 <b>PDF</b></a> <a href="/notice/apply.hwp#top">신청서</a> <a href="rules.pdf">again</a>
<a href="javascript:alert(1)">js</a> <a href="mailto:a@b.c">mail</a> <a href="http://other.example/x">other</a>
<noscript>enable js</noscript><iframe src="x">inner</iframe></body></html>`), "text/html; charset=utf-8", base, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	if page.Title != "2026 AI 공모전" {
		t.Errorf("title %q", page.Title)
	}
	wantText := "Home\n2026 AI 공모전\n접수 마감: 2026-12-01\n| 항목 | 배점\n| 창의성 | 40\n[image: 포스터] 공모 요강 PDF 신청서 again js mail other"
	if page.Text != wantText {
		t.Errorf("text:\n%q\nwant:\n%q", page.Text, wantText)
	}
	wantLinks := "[{https://contest.example/ Home} {https://contest.example/notice/rules.pdf 공모 요강 PDF} {https://contest.example/notice/apply.hwp 신청서} {http://other.example/x other}]"
	if got := fmt.Sprint(page.Links); got != wantLinks {
		t.Errorf("links:\n%s\nwant:\n%s", got, wantLinks)
	}
	wantImages := "[https://contest.example/img/poster.jpg https://contest.example/notice/poster.png https://cdn.example/lazy.webp]"
	if got := fmt.Sprint(page.Images); got != wantImages {
		t.Errorf("images:\n%s\nwant:\n%s", got, wantImages)
	}
}

func TestHTMLDecodesEUCKRAndCutsLongText(t *testing.T) {
	base, _ := url.Parse("http://old.example/")
	// "공고" in EUC-KR, declared only in the page.
	page, err := HTML([]byte("<html><head><meta charset=\"euc-kr\"></head><body>\xb0\xf8\xb0\xed 1 2 3 4 5 6 7 8 9</body></html>"), "text/html", base, 6)
	if err != nil {
		t.Fatal(err)
	}
	if page.Text != "공고 1 2" || !page.Truncated {
		t.Fatalf("text %q truncated=%v", page.Text, page.Truncated)
	}
}
