package extract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// A process whose environment carries workerEnv is a worker: it parses the one
// document on its standard input, prints the result and exits.
//
// That is decided here, while the package is initialized, so it holds for
// every executable that is able to start a worker (each of them links this
// package) and takes effect before the executable's own main function, flags
// or tests. No executable has to remember to opt in. One that had to, and did
// not, was a test binary: started as a worker it ran its tests instead, and
// every one of those tests started more workers.
func init() {
	if os.Getenv(workerEnv) == "" {
		return
	}
	os.Exit(workerMain(os.Args[1:]))
}

// maxWorkerInput is the most the worker reads from its input. Callers cap
// files far below this.
const maxWorkerInput = 64 << 20

func workerMain(args []string) int {
	limitResources()
	if len(args) > 0 && args[0] == lectureMode {
		return lectureMain(args[1:])
	}
	if len(args) > 0 && args[0] == examMode {
		return examMain(args[1:])
	}
	parse := readPDF
	switch {
	case len(args) > 0 && args[0] == officeMode:
		parse, args = readOffice, args[1:]
	case len(args) > 0 && args[0] == pagesMode:
		parse, args = readPDFPages, args[1:]
	}
	if len(args) != 2 {
		return 2
	}
	maxPages, err1 := strconv.Atoi(args[0])
	maxChars, err2 := strconv.Atoi(args[1])
	if err1 != nil || err2 != nil {
		return 2
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxWorkerInput+1))
	if err != nil || len(data) > maxWorkerInput {
		return 2
	}
	out := read(data, maxPages, maxChars, parse)
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		return 1
	}
	return 0
}

var (
	errTooManyPages = errors.New("too many pages")
	errTooMuchText  = errors.New("too much text")
)

// read parses one document with parse. The parsers report malformed input by
// panicking or by error; either way the outcome is an error code, never a
// crash.
func read(data []byte, maxPages, maxChars int, parse func([]byte, int, *textWriter) workerOutput) (out workerOutput) {
	defer func() {
		if r := recover(); r != nil {
			err, _ := r.(error)
			out = failure(err)
		}
	}()
	text := &textWriter{left: maxChars}
	return parse(data, maxPages, text)
}

// failure is the error code of err.
func failure(err error) workerOutput {
	switch {
	case errors.Is(err, errTooManyPages):
		return workerOutput{Error: "too_many_pages"}
	case errors.Is(err, errTooMuchText):
		return workerOutput{Error: "too_much_text"}
	case errors.Is(err, errOtherOffice):
		return workerOutput{Error: "other_office"}
	case errors.Is(err, errPassword):
		return workerOutput{Error: "password"}
	case errors.Is(err, errDistribution):
		return workerOutput{Error: "distribution"}
	case errors.Is(err, errOldHWP):
		return workerOutput{Error: "old_hwp"}
	case errors.Is(err, errOfficePassword):
		return workerOutput{Error: "office_password"}
	case errors.Is(err, errOldPPT):
		return workerOutput{Error: "old_ppt"}
	}
	return workerOutput{Error: "unreadable"}
}

func readPDF(data []byte, maxPages int, text *textWriter) workerOutput {
	doc, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return workerOutput{Error: "unreadable"}
	}
	w := &pageWalk{maxPages: maxPages}
	w.visit(doc.Trailer().Key("Root").Key("Pages"), inherited{}, 0)
	if len(w.pages) == 0 {
		return workerOutput{Error: "unreadable"}
	}
	textPages := 0
	for i, p := range w.pages {
		text.raw(fmt.Sprintf("--- page %d ---\n", i+1))
		before := text.letters
		pageText(p, text)
		// One blank line after the page, however its last line ended.
		text.newline()
		text.raw("\n")
		if text.letters > before {
			textPages++
		}
	}
	return workerOutput{Pages: len(w.pages), TextPages: textPages, Text: strings.TrimSpace(text.b.String())}
}

// readPDFPages is the worker's side of PDFPages.
func readPDFPages(data []byte, maxPages int, _ *textWriter) workerOutput {
	doc, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return workerOutput{Error: "unreadable"}
	}
	w := &pageWalk{maxPages: maxPages}
	w.visit(doc.Trailer().Key("Root").Key("Pages"), inherited{}, 0)
	return workerOutput{Pages: len(w.pages)}
}

// page is a leaf of the page tree with what it inherits: its resources, and
// its boxes and rotation, which say where on the shown page a point is.
type page struct {
	node      pdf.Value
	resources pdf.Value
	inherited
}

// inherited is what a page takes from the nodes above it when it does not
// say it itself.
type inherited struct {
	resources, mediaBox, cropBox, rotate pdf.Value
}

// pageWalk collects the pages in order. It walks the tree itself, top down,
// with a depth and a node limit: the library's own lookups follow Parent and
// Kids links without either, and a crafted file can make those links a cycle.
type pageWalk struct {
	maxPages int
	nodes    int
	pages    []page
}

func (w *pageWalk) visit(node pdf.Value, in inherited, depth int) {
	w.nodes++
	if depth > 64 || w.nodes > 4*w.maxPages+64 {
		panic(errTooManyPages)
	}
	if res := node.Key("Resources"); res.Kind() == pdf.Dict {
		in.resources = res
	}
	if box := node.Key("MediaBox"); box.Kind() == pdf.Array {
		in.mediaBox = box
	}
	if box := node.Key("CropBox"); box.Kind() == pdf.Array {
		in.cropBox = box
	}
	if r := node.Key("Rotate"); r.Kind() == pdf.Integer {
		in.rotate = r
	}
	if kids := node.Key("Kids"); kids.Kind() == pdf.Array {
		for i := range kids.Len() {
			w.visit(kids.Index(i), in, depth+1)
		}
		return
	}
	if node.Kind() != pdf.Dict {
		return
	}
	if len(w.pages) == w.maxPages {
		panic(errTooManyPages)
	}
	w.pages = append(w.pages, page{node: node, resources: in.resources, inherited: in})
}

// textWriter builds the text, keeping line and word breaks tidy, and stops the
// extraction when the character budget is used up.
type textWriter struct {
	b       strings.Builder
	left    int
	letters int
	last    rune // last rune written; 0 at the start
}

func (t *textWriter) raw(s string) {
	for _, r := range s {
		if t.left == 0 {
			panic(errTooMuchText)
		}
		t.left--
		t.b.WriteRune(r)
		t.last = r
	}
}

func (t *textWriter) newline() {
	if t.last != '\n' && t.last != 0 {
		t.raw("\n")
	}
}

func (t *textWriter) space() {
	if t.last != ' ' && t.last != '\n' && t.last != 0 {
		t.raw(" ")
	}
}

func (t *textWriter) show(s string) {
	for _, r := range strings.ToValidUTF8(s, string(utf8.RuneError)) {
		switch {
		case r == '\n' || r == '\r':
			t.newline()
		case r == 0 || (unicode.IsControl(r) && r != '\t'):
			// Bytes of a font that could not be decoded; usable() judges the rest.
			t.raw(string(utf8.RuneError))
		case unicode.IsSpace(r):
			t.space()
		default:
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				t.letters++
			}
			t.raw(string(r))
		}
	}
}

// wordGap is the kerning, in thousandths of the font size, from which a gap
// inside a TJ array is a space between words. Typesetters that do not emit
// space characters (TeX) move by about a third of an em; pair kerning stays
// far below this.
const wordGap = 180

// pageText writes the text of one page: the strings its content stream shows,
// in stream order, with a new line where the text position moves to another
// line and a space at word-sized gaps.
func pageText(p page, out *textWriter) {
	contents := p.node.Key("Contents")
	if contents.Kind() != pdf.Stream && contents.Kind() != pdf.Array {
		return
	}
	fonts := map[string]pdf.TextEncoding{}
	encoding := func(name string) pdf.TextEncoding {
		if enc, ok := fonts[name]; ok {
			return enc
		}
		var enc pdf.TextEncoding = identity{}
		if dict := p.resources.Key("Font").Key(name); dict.Kind() == pdf.Dict {
			font := pdf.Font{V: dict}
			enc = font.Encoder()
		}
		fonts[name] = enc
		return enc
	}
	var enc pdf.TextEncoding = identity{}
	lineY, haveLine := 0.0, false
	pdf.Interpret(contents, func(stack *pdf.Stack, op string) {
		args := make([]pdf.Value, stack.Len())
		for i := len(args) - 1; i >= 0; i-- {
			args[i] = stack.Pop()
		}
		switch op {
		case "BT":
			out.newline()
			haveLine = false
		case "Tf":
			if len(args) == 2 {
				enc = encoding(args[0].Name())
			}
		case "Td", "TD":
			if len(args) == 2 && args[1].Float64() != 0 {
				out.newline()
			}
		case "Tm":
			if len(args) == 6 {
				y := args[5].Float64()
				if haveLine && math.Abs(y-lineY) > 0.5 {
					out.newline()
				}
				lineY, haveLine = y, true
			}
		case "T*":
			out.newline()
		case "'":
			out.newline()
			if len(args) == 1 {
				out.show(enc.Decode(args[0].RawString()))
			}
		case "\"":
			out.newline()
			if len(args) == 3 {
				out.show(enc.Decode(args[2].RawString()))
			}
		case "Tj":
			if len(args) == 1 {
				out.show(enc.Decode(args[0].RawString()))
			}
		case "TJ":
			if len(args) != 1 {
				return
			}
			for i := range args[0].Len() {
				switch x := args[0].Index(i); x.Kind() {
				case pdf.String:
					out.show(enc.Decode(x.RawString()))
				case pdf.Integer, pdf.Real:
					if x.Float64() <= -wordGap {
						out.space()
					}
				}
			}
		}
	})
}

// identity passes bytes through, for text shown before any font is selected or
// with a font the page does not define.
type identity struct{}

func (identity) Decode(raw string) string { return raw }
