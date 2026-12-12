package extract

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Hangul word processor files: HWP 5 (.hwp, an OLE compound file of
// compressed record streams) and HWPX (.hwpx, a zip of XML). Both are read
// here, in Go, from the published formats; nothing of Hancom's or of another
// HWP program runs. HWP 5 is read following "한글 문서 파일 형식 5.0"
// (Hancom, revision 1.3): 본 제품은 한글과컴퓨터의 한/글 문서 파일(.hwp)
// 공개 문서를 참고하여 개발하였습니다. HWPX is OWPML (KS X 6101).
//
// What comes out is text like a PDF's: "--- page N ---" before each page, a
// line per paragraph, a line per table row with its cells between " | ".
// A document carries no pages of its own, only the layout the word
// processor saved last (each line's place, and whether it starts a page).
// A page here starts where that layout starts one, at a page or section
// break, and, when a document has no saved layout or very long pages, after
// about pageChars characters, at a paragraph or a table row. Page headers
// and footers are left out. An equation reads as its script ("{1} over
// {2}"). Pictures are not read: a document of pictures has no text.

// pageChars is how much text a page holds before the next paragraph starts
// another one.
const pageChars = 3000

// hwpDoc writes the text of a document in pages, paragraph by paragraph.
type hwpDoc struct {
	text      *textWriter
	maxPages  int
	pages     int
	textPages int
	// pageText and pageLetters are what the current page holds.
	pageText, pageLetters int
	// breakNext: the next paragraph with text starts a page.
	breakNext bool
	// lastVert is where the previous paragraph's last line sat on its page,
	// when the saved layout said.
	lastVert int32
	haveVert bool
}

// hwpPara is a paragraph of the body text, read whole before it is written:
// its saved layout comes after its text, and the tables and boxes it holds
// after that.
type hwpPara struct {
	text strings.Builder
	// lines are the rows of its tables and the text of its boxes and notes.
	lines     []string
	pageBreak bool
	// The saved layout: where its first and last lines sit on their pages,
	// and the first line's flags.
	layout              bool
	firstVert, lastVert int32
	flags               uint32
}

// Line segment flags of the saved layout.
const (
	firstOfPage   = 1 << 0
	firstOfColumn = 1 << 1
)

// section starts a section: it begins a page, and its layout is its own.
func (d *hwpDoc) section() {
	d.breakNext = true
	d.haveVert = false
}

// paragraph writes a paragraph of the body text.
func (d *hwpDoc) paragraph(p *hwpPara) {
	if p.pageBreak || d.pageText >= pageChars {
		d.breakNext = true
	}
	// The saved layout: the paragraph's first line is the first of a page,
	// or sits higher than the line before it outside a new column.
	if p.layout && (p.flags&firstOfPage != 0 || (d.haveVert && p.firstVert < d.lastVert && p.flags&firstOfColumn == 0)) {
		d.breakNext = true
	}
	if p.layout {
		d.lastVert, d.haveVert = p.lastVert, true
	}
	lines := append([]string{p.text.String()}, p.lines...)
	if !hasText(lines) {
		return
	}
	if d.pages == 0 || d.breakNext {
		d.startPage()
	}
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		// A long table goes on over pages, between its rows.
		if i > 0 && d.pageText >= pageChars {
			d.startPage()
		}
		d.text.show(line)
		d.text.newline()
		d.pageText += utf8.RuneCountInString(line)
	}
}

func hasText(lines []string) bool {
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			return true
		}
	}
	return false
}

func (d *hwpDoc) startPage() {
	d.endPage()
	if d.pages == d.maxPages {
		panic(errTooManyPages)
	}
	if d.pages > 0 {
		d.text.newline()
		d.text.raw("\n")
	}
	d.pages++
	d.text.raw(fmt.Sprintf("--- page %d ---\n", d.pages))
	d.breakNext, d.pageText, d.pageLetters = false, 0, d.text.letters
}

// endPage counts the current page if it had letters.
func (d *hwpDoc) endPage() {
	if d.pages > 0 && d.text.letters > d.pageLetters {
		d.textPages++
		d.pageLetters = d.text.letters
	}
}

// hwpFrame is a control or element a paragraph holds whose own paragraphs
// do not go into the body text as they are: a table, whose cells become
// rows, or a page header or footer, which is left out.
type hwpFrame struct {
	level int // HWP 5: the record level of the control
	skip  bool
	table bool
	// cells: HWP 5, the table's own record came, so the lists that follow
	// are cells (before it, a list is the caption).
	cells bool
	// object: HWP 5, the control has a place in its paragraph's text (a
	// table, a picture, an equation); script is what it reads as there.
	object bool
	script string
	rows   [][]string
	row    int
	inCell bool
	cell   []string
}

// hwpFrames are the frames open inside the paragraph para.
type hwpFrames struct {
	stack []*hwpFrame
	para  *hwpPara
}

func (s *hwpFrames) push(f *hwpFrame) { s.stack = append(s.stack, f) }

func (s *hwpFrames) top() *hwpFrame {
	if s == nil || len(s.stack) == 0 {
		return nil
	}
	return s.stack[len(s.stack)-1]
}

// add takes the text of a paragraph inside the open frames to where it
// belongs: the open cell of the innermost table, nowhere inside a header or
// footer, else a line of the body paragraph.
func (s *hwpFrames) add(lines ...string) {
	for i := len(s.stack) - 1; i >= 0; i-- {
		f := s.stack[i]
		if f.skip {
			return
		}
		if f.table && f.inCell {
			f.cell = append(f.cell, strings.Join(lines, " / "))
			return
		}
	}
	s.para.lines = append(s.para.lines, lines...)
}

// pop closes the innermost frame; a table becomes its rows.
func (s *hwpFrames) pop() {
	f := s.stack[len(s.stack)-1]
	s.stack = s.stack[:len(s.stack)-1]
	if !f.table {
		return
	}
	f.endCell()
	var rows []string
	for _, cells := range f.rows {
		if hasText(cells) {
			rows = append(rows, strings.Join(cells, " | "))
		}
	}
	if len(rows) > 0 {
		s.add(rows...)
	}
}

// startCell opens a cell in the given row (0 first).
func (f *hwpFrame) startCell(row int) {
	f.endCell()
	// A damaged row number must not make room for millions of rows.
	if row < 0 || row > len(f.rows)+64 {
		row = len(f.rows)
	}
	for len(f.rows) <= row {
		f.rows = append(f.rows, nil)
	}
	f.row, f.inCell = row, true
}

func (f *hwpFrame) endCell() {
	if f.inCell {
		f.rows[f.row] = append(f.rows[f.row], strings.Join(f.cell, " "))
		f.cell, f.inCell = nil, false
	}
}

// isPrivateUse reports a character of the private use area: the word
// processor's own symbols, which mean nothing as text.
func isPrivateUse(r rune) bool { return r >= 0xE000 && r <= 0xF8FF }
