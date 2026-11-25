package extract

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// RunWorkerIfRequested turns the process into a PDF worker when it was started
// as one, and never returns in that case. Every executable that calls PDF must
// call this first thing in main (tests: in TestMain), before it reads its
// configuration or opens anything.
func RunWorkerIfRequested() {
	if len(os.Args) < 2 || os.Args[1] != workerArg {
		return
	}
	os.Exit(workerMain(os.Args[2:]))
}

func workerMain(args []string) int {
	limitResources()
	if len(args) != 2 {
		return 2
	}
	maxPages, err1 := strconv.Atoi(args[0])
	maxChars, err2 := strconv.Atoi(args[1])
	info, err3 := os.Stdin.Stat()
	if err1 != nil || err2 != nil || err3 != nil || !info.Mode().IsRegular() {
		return 2
	}
	out := readPDF(os.Stdin, info.Size(), maxPages, maxChars)
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		return 1
	}
	return 0
}

var (
	errTooManyPages = errors.New("too many pages")
	errTooMuchText  = errors.New("too much text")
)

// readPDF parses the document. The parser reports malformed input by
// panicking, so every failure is turned into an error code here.
func readPDF(f *os.File, size int64, maxPages, maxChars int) (out workerOutput) {
	defer func() {
		if r := recover(); r != nil {
			out = workerOutput{Error: "unreadable"}
			if err, ok := r.(error); ok {
				switch {
				case errors.Is(err, errTooManyPages):
					out.Error = "too_many_pages"
				case errors.Is(err, errTooMuchText):
					out.Error = "too_much_text"
				}
			}
		}
	}()
	doc, err := pdf.NewReader(f, size)
	if err != nil {
		return workerOutput{Error: "unreadable"}
	}
	w := &pageWalk{maxPages: maxPages}
	w.visit(doc.Trailer().Key("Root").Key("Pages"), pdf.Value{}, 0)
	if len(w.pages) == 0 {
		return workerOutput{Error: "unreadable"}
	}
	text := &textWriter{left: maxChars}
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

// page is a leaf of the page tree with the resources it inherits.
type page struct {
	node      pdf.Value
	resources pdf.Value
}

// pageWalk collects the pages in order. It walks the tree itself, top down,
// with a depth and a node limit: the library's own lookups follow Parent and
// Kids links without either, and a crafted file can make those links a cycle.
type pageWalk struct {
	maxPages int
	nodes    int
	pages    []page
}

func (w *pageWalk) visit(node, inherited pdf.Value, depth int) {
	w.nodes++
	if depth > 64 || w.nodes > 4*w.maxPages+64 {
		panic(errTooManyPages)
	}
	if res := node.Key("Resources"); res.Kind() == pdf.Dict {
		inherited = res
	}
	if kids := node.Key("Kids"); kids.Kind() == pdf.Array {
		for i := range kids.Len() {
			w.visit(kids.Index(i), inherited, depth+1)
		}
		return
	}
	if node.Kind() != pdf.Dict {
		return
	}
	if len(w.pages) == w.maxPages {
		panic(errTooManyPages)
	}
	w.pages = append(w.pages, page{node: node, resources: inherited})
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
