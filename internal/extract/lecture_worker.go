package extract

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/ledongthuc/pdf"
)

// This file is the worker's side of ReadLecture. It runs only in the bounded
// child process.

func lectureMain(args []string) int {
	if len(args) != 4 {
		return 2
	}
	var n [4]int
	for i, a := range args {
		v, err := strconv.Atoi(a)
		if err != nil || v < 0 {
			return 2
		}
		n[i] = v
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxWorkerInput+1))
	if err != nil || len(data) > maxWorkerInput {
		return 2
	}
	out := readLecture(data, LectureLimits{MaxPages: n[0], MaxChars: n[1], MaxImages: n[2], MaxImageBytes: n[3]})
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		return 1
	}
	return 0
}

func readLecture(data []byte, limits LectureLimits) (out lectureOutput) {
	defer func() {
		if r := recover(); r != nil {
			err, _ := r.(error)
			switch {
			case errors.Is(err, errTooManyPages):
				out = lectureOutput{Error: "too_many_pages"}
			case errors.Is(err, errTooMuchText):
				out = lectureOutput{Error: "too_much_text"}
			default:
				out = lectureOutput{Error: "unreadable"}
			}
		}
	}()
	doc, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return lectureOutput{Error: "unreadable"}
	}
	w := &pageWalk{maxPages: limits.MaxPages}
	w.visit(doc.Trailer().Key("Root").Key("Pages"), inherited{}, 0)
	if len(w.pages) == 0 {
		return lectureOutput{Error: "unreadable"}
	}
	pics := &pictures{
		data:      data,
		encrypted: doc.Trailer().Key("Encrypt").Kind() != pdf.Null,
		images:    limits.MaxImages,
		bytes:     limits.MaxImageBytes,
		seen:      map[[32]byte]bool{},
	}
	left := limits.MaxChars
	for _, p := range w.pages {
		page := lecturePage(p, left, pics)
		left -= len([]rune(page.Text))
		out.Pages = append(out.Pages, page)
	}
	return out
}

// matrix is a PDF transformation [a b c d e f]: a point (x, y) goes to
// (a x + c y + e, b x + d y + f).
type matrix [6]float64

var identityMatrix = matrix{1, 0, 0, 1, 0, 0}

// mul returns m followed by n.
func (m matrix) mul(n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[1]*n[2],
		m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2],
		m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4],
		m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

func (m matrix) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

func translate(x, y float64) matrix { return matrix{1, 0, 0, 1, x, y} }

func matrixOf(args []pdf.Value) matrix {
	var m matrix
	for i := range m {
		m[i] = args[i].Float64()
	}
	return m
}

// rect is an area of the page in default user space.
type rect struct{ x0, y0, x1, y1 float64 }

func (r rect) contains(x, y float64) bool { return x >= r.x0 && x <= r.x1 && y >= r.y0 && y <= r.y1 }

func bounds(points [][2]float64) rect {
	r := rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, p := range points {
		r.x0, r.y0 = min(r.x0, p[0]), min(r.y0, p[1])
		r.x1, r.y1 = max(r.x1, p[0]), max(r.y1, p[1])
	}
	return r
}

// cover is something opaque painted over the page: from the paint with
// sequence number seq on, it hides what was painted before it in area.
type cover struct {
	area rect
	seq  int
}

// fontInfo is what the interpreter needs of a font.
type fontInfo struct {
	enc     pdf.TextEncoding
	twoByte bool // codes are two bytes (composite fonts)
	bold    bool
	width   func(code int) float64 // in thousandths of the font size
}

// boldNames are parts of a font name that mean a bold face. The weight in the
// font descriptor says the same where the name does not.
var boldNames = []string{"bold", "black", "heavy", "semibold", "demibold", "-bd", ",bd"}

func loadFont(dict pdf.Value) *fontInfo {
	if dict.Kind() != pdf.Dict {
		return &fontInfo{enc: identity{}, width: func(int) float64 { return 500 }}
	}
	font := pdf.Font{V: dict}
	info := &fontInfo{enc: font.Encoder()}
	name := dict.Key("BaseFont").Name()
	descriptor := dict.Key("FontDescriptor")
	if dict.Key("Subtype").Name() == "Type0" {
		info.twoByte = true
		descendant := dict.Key("DescendantFonts").Index(0)
		descriptor = descendant.Key("FontDescriptor")
		info.width = cidWidths(descendant)
	} else {
		missing := descriptor.Key("MissingWidth").Float64()
		if missing <= 0 {
			missing = 500
		}
		info.width = func(code int) float64 {
			if w := font.Width(code); w > 0 {
				return w
			}
			return missing
		}
	}
	lower := strings.ToLower(name)
	// A subset font is named "ABCDEF+Name".
	if i := strings.IndexByte(lower, '+'); i == 6 {
		lower = lower[i+1:]
	}
	for _, b := range boldNames {
		if strings.Contains(lower, b) {
			info.bold = true
		}
	}
	if descriptor.Key("FontWeight").Float64() >= 600 || descriptor.Key("Flags").Int64()&(1<<18) != 0 {
		info.bold = true
	}
	return info
}

// maxWidthEntries bounds the reading of a composite font's width table.
const maxWidthEntries = 20_000

// cidWidths reads the W array of a CIDFont: "c [w1 w2 …]" gives widths from c
// on, "c1 c2 w" one width for a range.
func cidWidths(font pdf.Value) func(int) float64 {
	fallback := 1000.0
	if dw := font.Key("DW"); dw.Kind() == pdf.Integer || dw.Kind() == pdf.Real {
		fallback = dw.Float64()
	}
	type span struct {
		from, to int
		widths   []float64 // one per code from `from`, or one for all
	}
	var spans []span
	w := font.Key("W")
	entries := 0
	for i := 0; i < w.Len() && entries < maxWidthEntries; {
		first := int(w.Index(i).Int64())
		next := w.Index(i + 1)
		if next.Kind() == pdf.Array {
			s := span{from: first}
			for j := 0; j < next.Len() && entries < maxWidthEntries; j++ {
				s.widths = append(s.widths, next.Index(j).Float64())
				entries++
			}
			s.to = first + len(s.widths) - 1
			spans = append(spans, s)
			i += 2
			continue
		}
		spans = append(spans, span{from: first, to: int(next.Int64()), widths: []float64{w.Index(i + 2).Float64()}})
		entries++
		i += 3
	}
	return func(code int) float64 {
		for _, s := range spans {
			if code < s.from || code > s.to {
				continue
			}
			if len(s.widths) == 1 {
				return s.widths[0]
			}
			return s.widths[code-s.from]
		}
		return fallback
	}
}

// piece is one step of a page's text in reading order.
type piece struct {
	kind  byte // 'g' glyph, 's' space, 'n' new line
	text  string
	bold  bool
	x, y  float64 // the middle of a glyph, in default user space
	w, h  float64 // how wide the glyph is and how tall its font, there
	seq   int     // paint order of a glyph
	under bool    // something painted later hides it
}

// lecturePage reads one page.
func lecturePage(p page, budget int, pics *pictures) LecturePage {
	var pieces []piece
	var covers []cover
	var shown []shownImage
	interpretPage(p, &pieces, &covers, &shown, nil)

	out := LecturePage{}
	for _, a := range coveringAnnotations(p.node.Key("Annots")) {
		covers = append(covers, cover{area: a, seq: math.MaxInt})
	}
	out.Covers = len(covers)
	for i := range pieces {
		if pieces[i].kind != 'g' {
			continue
		}
		for _, c := range covers {
			if c.seq > pieces[i].seq && c.area.contains(pieces[i].x, pieces[i].y) {
				pieces[i].under = true
				break
			}
		}
	}
	out.Text, out.Covered = markText(pieces, budget)
	out.Images, out.ImagesLeft = pics.take(p, shown)
	return out
}

// markText writes the pieces with the bold and covered marks. Marks close
// before a line ends and before the space that separates differently marked
// words, so "**bold** plain" never becomes "**bold **plain".
func markText(pieces []piece, budget int) (string, int) {
	t := &textWriter{left: budget}
	bold, under, space := false, false, false
	covered := 0
	closeMarks := func() {
		if bold {
			t.raw(BoldClose)
			bold = false
		}
		if under {
			t.raw(CoveredClose)
			under = false
		}
	}
	for _, p := range pieces {
		switch p.kind {
		case 'n':
			closeMarks()
			t.newline()
			space = false
		case 's':
			space = true
		case 'g':
			if p.bold != bold || p.under != under {
				closeMarks()
			}
			if space {
				t.space()
				space = false
			}
			if p.under && !under {
				t.raw(CoveredOpen)
				under = true
				covered++
			}
			if p.bold && !bold {
				t.raw(BoldOpen)
				bold = true
			}
			t.show(p.text)
		}
	}
	closeMarks()
	return strings.TrimSpace(t.b.String()), covered
}

// coveringAnnotations returns the areas of annotations that hide what is
// under them: shapes with a fill, text boxes with a background, stamps, and
// strokes in a light colour (white ink over an answer). A coloured pen mark
// around a word does not hide it and does not count.
func coveringAnnotations(annots pdf.Value) []rect {
	var out []rect
	for i := 0; i < annots.Len() && i < 1000; i++ {
		a := annots.Index(i)
		// Hidden (2) and NoView (32) annotations are not shown.
		if a.Key("F").Int64()&(2|32) != 0 {
			continue
		}
		r := a.Key("Rect")
		if r.Len() != 4 {
			continue
		}
		area := bounds([][2]float64{{r.Index(0).Float64(), r.Index(1).Float64()}, {r.Index(2).Float64(), r.Index(3).Float64()}})
		filled := a.Key("IC").Len() > 0
		switch a.Key("Subtype").Name() {
		case "Square", "Circle", "Polygon":
			if !filled && !light(a.Key("C")) {
				continue
			}
		case "FreeText":
			if a.Key("C").Len() == 0 {
				continue
			}
		case "Stamp", "Redact":
		case "Ink", "Line", "PolyLine":
			if !light(a.Key("C")) {
				continue
			}
		default:
			continue
		}
		out = append(out, area)
	}
	return out
}

// light reports whether an annotation colour (gray, RGB or CMYK) is near white.
func light(c pdf.Value) bool {
	switch c.Len() {
	case 1, 3:
		for i := range c.Len() {
			if c.Index(i).Float64() < 0.85 {
				return false
			}
		}
		return true
	case 4:
		for i := range 4 {
			if c.Index(i).Float64() > 0.15 {
				return false
			}
		}
		return true
	}
	return false
}

// shownImage is an image XObject the page paints, and where.
type shownImage struct {
	xobject pdf.Value
	area    rect
}

// drawing is a path the page paints, and how.
type drawing struct {
	area rect
	// backdrop: the path is only filled, in white. It shows nothing by itself
	// (the background of a line of code, a cell): no figure.
	backdrop bool
	// straight: the path is made of segments along the axes only (the lines
	// of a box or a table), no curve and no slant.
	straight bool
}

// interpretPage runs the page's content stream, collecting the text as pieces,
// what covers it, and the images shown. It tracks the graphics and text state
// far enough to place each glyph; it does not draw anything. drawn, when not
// nil, gets every path the page paints (lines, boxes, curves).
func interpretPage(p page, pieces *[]piece, covers *[]cover, shown *[]shownImage, drawn *[]drawing) {
	contents := p.node.Key("Contents")
	if contents.Kind() != pdf.Stream && contents.Kind() != pdf.Array {
		return
	}
	fonts := map[string]*fontInfo{}
	fontNamed := func(name string) *fontInfo {
		if f, ok := fonts[name]; ok {
			return f
		}
		f := loadFont(p.resources.Key("Font").Key(name))
		fonts[name] = f
		return f
	}
	ctm := identityMatrix
	// white: the colour paths are filled with is white (the start is black).
	white := false
	type saved struct {
		ctm   matrix
		white bool
	}
	var stack []saved
	var tm, tlm matrix
	font := loadFont(pdf.Value{})
	size, charSpace, wordSpace, scale, leading, rise, mode := 0.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0
	var path [][2]float64
	curved := false
	seq := 0
	lineY, haveLine := 0.0, false

	emit := func(kind byte) { *pieces = append(*pieces, piece{kind: kind}) }
	newline := func() { emit('n') }
	show := func(raw string) {
		trm := func() matrix { return matrix{size * scale, 0, 0, size, 0, rise}.mul(tm).mul(ctm) }
		step := 1
		if font.twoByte {
			step = 2
		}
		for i := 0; i+step <= len(raw); i += step {
			code := 0
			for _, b := range []byte(raw[i : i+step]) {
				code = code<<8 | int(b)
			}
			w := font.width(code) / 1000
			text := font.enc.Decode(raw[i : i+step])
			if strings.TrimSpace(text) == "" {
				emit('s')
			} else {
				m := trm()
				x, y := m.apply(w/2, 0.35)
				seq++
				*pieces = append(*pieces, piece{kind: 'g', text: text, bold: font.bold || mode == 2 || mode == 6, x: x, y: y,
					w: w * math.Hypot(m[0], m[1]), h: math.Hypot(m[2], m[3]), seq: seq})
			}
			advance := w*size + charSpace
			if step == 1 && code == ' ' {
				advance += wordSpace
			}
			tm = translate(advance*scale, 0).mul(tm)
		}
	}
	paint := func(area rect) {
		seq++
		*covers = append(*covers, cover{area: area, seq: seq})
	}
	draw := func(path [][2]float64, curved, filledOnly bool) {
		if drawn == nil || len(path) < 2 || len(*drawn) >= 2000 {
			return
		}
		points := make([][2]float64, len(path))
		straight := !curved
		for i, pt := range path {
			x, y := ctm.apply(pt[0], pt[1])
			points[i] = [2]float64{x, y}
			if i > 0 && math.Abs(x-points[i-1][0]) > 0.5 && math.Abs(y-points[i-1][1]) > 0.5 {
				straight = false
			}
		}
		*drawn = append(*drawn, drawing{area: bounds(points), backdrop: filledOnly && white, straight: straight})
	}
	// fill reads the colour of a fill operator's operands: gray, RGB or CMYK.
	fill := func(args []pdf.Value) {
		white = false
		switch len(args) {
		case 1, 3:
			white = true
			for _, a := range args {
				white = white && a.Float64() >= 0.97
			}
		case 4:
			white = true
			for _, a := range args {
				white = white && a.Float64() <= 0.03
			}
		}
	}

	pdf.Interpret(contents, func(stk *pdf.Stack, op string) {
		args := make([]pdf.Value, stk.Len())
		for i := len(args) - 1; i >= 0; i-- {
			args[i] = stk.Pop()
		}
		switch op {
		case "q":
			if len(stack) < 256 {
				stack = append(stack, saved{ctm, white})
			}
		case "Q":
			if n := len(stack); n > 0 {
				ctm, white, stack = stack[n-1].ctm, stack[n-1].white, stack[:n-1]
			}
		case "g", "rg", "k", "sc", "scn":
			fill(args)
		case "cs":
			white = false
		case "cm":
			if len(args) == 6 {
				ctm = matrixOf(args).mul(ctm)
			}
		case "BT":
			tm, tlm = identityMatrix, identityMatrix
			newline()
			haveLine = false
		case "Tf":
			if len(args) == 2 {
				font, size = fontNamed(args[0].Name()), args[1].Float64()
			}
		case "Tc":
			if len(args) == 1 {
				charSpace = args[0].Float64()
			}
		case "Tw":
			if len(args) == 1 {
				wordSpace = args[0].Float64()
			}
		case "Tz":
			if len(args) == 1 {
				scale = args[0].Float64() / 100
			}
		case "TL":
			if len(args) == 1 {
				leading = args[0].Float64()
			}
		case "Ts":
			if len(args) == 1 {
				rise = args[0].Float64()
			}
		case "Tr":
			if len(args) == 1 {
				mode = int(args[0].Int64())
			}
		case "Td", "TD":
			if len(args) == 2 {
				if op == "TD" {
					leading = -args[1].Float64()
				}
				tlm = translate(args[0].Float64(), args[1].Float64()).mul(tlm)
				tm = tlm
				if args[1].Float64() != 0 {
					newline()
				}
			}
		case "Tm":
			if len(args) == 6 {
				tlm = matrixOf(args)
				tm = tlm
				y := args[5].Float64()
				if haveLine && math.Abs(y-lineY) > 0.5 {
					newline()
				}
				lineY, haveLine = y, true
			}
		case "T*":
			tlm = translate(0, -leading).mul(tlm)
			tm = tlm
			newline()
		case "'", "\"":
			tlm = translate(0, -leading).mul(tlm)
			tm = tlm
			newline()
			if op == "'" && len(args) == 1 {
				show(args[0].RawString())
			}
			if op == "\"" && len(args) == 3 {
				wordSpace, charSpace = args[0].Float64(), args[1].Float64()
				show(args[2].RawString())
			}
		case "Tj":
			if len(args) == 1 {
				show(args[0].RawString())
			}
		case "TJ":
			if len(args) != 1 {
				return
			}
			for i := range args[0].Len() {
				switch x := args[0].Index(i); x.Kind() {
				case pdf.String:
					show(x.RawString())
				case pdf.Integer, pdf.Real:
					tm = translate(-x.Float64()/1000*size*scale, 0).mul(tm)
					if x.Float64() <= -wordGap {
						emit('s')
					}
				}
			}
		case "m", "l":
			if len(args) == 2 {
				path = append(path, [2]float64{args[0].Float64(), args[1].Float64()})
			}
		case "c", "v", "y":
			curved = true
			// The end of the curve, so the area of what is drawn is about right;
			// a path with a curve is never taken for a rectangle.
			if n := len(args); n >= 2 {
				path = append(path, [2]float64{args[n-2].Float64(), args[n-1].Float64()})
			}
		case "re":
			if len(args) == 4 {
				x, y, w, h := args[0].Float64(), args[1].Float64(), args[2].Float64(), args[3].Float64()
				path = append(path, [2]float64{x, y}, [2]float64{x + w, y}, [2]float64{x + w, y + h}, [2]float64{x, y + h})
			}
		case "f", "F", "f*", "B", "B*", "b", "b*":
			if area, ok := filledRect(path, curved, ctm); ok {
				paint(area)
			}
			draw(path, curved, op == "f" || op == "F" || op == "f*")
			path, curved = nil, false
		case "S", "s":
			draw(path, curved, false)
			path, curved = nil, false
		case "n":
			path, curved = nil, false
		case "Do":
			if len(args) != 1 {
				return
			}
			x := p.resources.Key("XObject").Key(args[0].Name())
			if x.Key("Subtype").Name() != "Image" {
				return
			}
			corners := make([][2]float64, 0, 4)
			for _, c := range [][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
				px, py := ctm.apply(c[0], c[1])
				corners = append(corners, [2]float64{px, py})
			}
			area := bounds(corners)
			paint(area)
			if len(*shown) < 200 {
				*shown = append(*shown, shownImage{xobject: x, area: area})
			}
		}
	})
}

// filledRect returns the area of a filled path that is a rectangle on the page
// (an "re", or four lines along the axes). Other shapes are left out: the box
// around a curve says little about what the curve hides.
func filledRect(path [][2]float64, curved bool, ctm matrix) (rect, bool) {
	if curved || len(path) < 4 || len(path) > 5 {
		return rect{}, false
	}
	points := make([][2]float64, len(path))
	for i, p := range path {
		x, y := ctm.apply(p[0], p[1])
		points[i] = [2]float64{x, y}
	}
	area := bounds(points)
	if area.x1-area.x0 < 2 || area.y1-area.y0 < 2 {
		return rect{}, false
	}
	const near = 0.5
	for _, p := range points {
		onX := math.Abs(p[0]-area.x0) < near || math.Abs(p[0]-area.x1) < near
		onY := math.Abs(p[1]-area.y0) < near || math.Abs(p[1]-area.y1) < near
		if !onX || !onY {
			return rect{}, false
		}
	}
	return area, true
}

// pictures turns the images pages show into files for the model, within the
// limits of the whole document.
type pictures struct {
	data      []byte
	encrypted bool
	images    int // left to take
	bytes     int // left to take
	seen      map[[32]byte]bool
}

// Smallest picture worth passing on: on the page (points) and in pixels.
// Bullets, rules and icons are below this.
const (
	minShownWidth  = 36
	minShownHeight = 18
	minPixels      = 32
	perPage        = 6
)

func (pics *pictures) take(p page, shown []shownImage) ([]Image, int) {
	// The largest first, so the cap per page keeps what matters most.
	slices.SortStableFunc(shown, func(a, b shownImage) int {
		return int(math.Round((b.area.x1-b.area.x0)*(b.area.y1-b.area.y0) - (a.area.x1-a.area.x0)*(a.area.y1-a.area.y0)))
	})
	var out []Image
	left := 0
	for _, s := range shown {
		if s.area.x1-s.area.x0 < minShownWidth || s.area.y1-s.area.y0 < minShownHeight {
			continue
		}
		if len(out) == perPage || pics.images == 0 {
			left++
			continue
		}
		img, ok := pics.convert(s.xobject)
		if !ok {
			left++
			continue
		}
		sum := sha256.Sum256(img.Data)
		if pics.seen[sum] {
			continue
		}
		if len(img.Data) > pics.bytes {
			left++
			continue
		}
		pics.seen[sum] = true
		pics.images--
		pics.bytes -= len(img.Data)
		out = append(out, img)
	}
	return out, left
}

// convert makes a JPEG or PNG file of an image XObject: a JPEG stream as it
// is (or scaled down), 8-bit samples in gray, RGB, CMYK or an indexed palette
// as PNG, with a soft mask laid over white. Any other format is left out.
func (pics *pictures) convert(x pdf.Value) (img Image, ok bool) {
	defer func() {
		// The library panics on filters and predictors it does not know.
		if r := recover(); r != nil {
			ok = false
		}
	}()
	width, height := int(x.Key("Width").Int64()), int(x.Key("Height").Int64())
	if width < minPixels || height < minPixels || width > 20_000 || height > 20_000 || width*height > 40_000_000 {
		return Image{}, false
	}
	filters := filterNames(x.Key("Filter"))
	switch {
	case len(filters) == 1 && filters[0] == "DCTDecode":
		raw, ok := pics.raw(x)
		if !ok {
			return Image{}, false
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return Image{}, false
		}
		if cfg.Width <= MaxImageSide && cfg.Height <= MaxImageSide && cfg.ColorModel != color.CMYKModel {
			return Image{MediaType: "image/jpeg", Data: raw, Width: cfg.Width, Height: cfg.Height}, true
		}
		decoded, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			return Image{}, false
		}
		return encodeJPEG(shrink(decoded))
	case len(filters) == 0 || (len(filters) == 1 && filters[0] == "FlateDecode"):
		decoded, ok := samples(x, width, height)
		if !ok {
			return Image{}, false
		}
		return encodePNG(shrink(decoded))
	}
	return Image{}, false
}

func filterNames(f pdf.Value) []string {
	switch f.Kind() {
	case pdf.Name:
		return []string{f.Name()}
	case pdf.Array:
		names := make([]string, f.Len())
		for i := range names {
			names[i] = f.Index(i).Name()
		}
		return names
	}
	return nil
}

// raw returns the bytes of a stream as they are in the file, without its
// filters applied. The library has no call for that, and a JPEG is wanted as
// the JPEG it is; the stream's offset is read from the library's value.
func (pics *pictures) raw(x pdf.Value) ([]byte, bool) {
	if pics.encrypted {
		return nil, false
	}
	data := reflect.ValueOf(x).FieldByName("data")
	if data.Kind() != reflect.Interface || data.IsNil() {
		return nil, false
	}
	s := data.Elem()
	if s.Kind() != reflect.Struct || s.Type().Name() != "stream" {
		return nil, false
	}
	offset := s.FieldByName("offset")
	if offset.Kind() != reflect.Int64 {
		return nil, false
	}
	from, length := offset.Int(), x.Key("Length").Int64()
	if from < 0 || length <= 0 || from+length > int64(len(pics.data)) {
		return nil, false
	}
	return pics.data[from : from+length], true
}

// samples decodes an image of 8-bit samples.
func samples(x pdf.Value, width, height int) (image.Image, bool) {
	if x.Key("BitsPerComponent").Int64() != 8 || x.Key("ImageMask").Bool() {
		return nil, false
	}
	space := x.Key("ColorSpace")
	var palette []byte
	var paletteN int
	n := components(space)
	if space.Kind() == pdf.Array && space.Index(0).Name() == "Indexed" {
		paletteN = components(space.Index(1))
		lookup := space.Index(3)
		if lookup.Kind() == pdf.Stream {
			palette, _ = io.ReadAll(io.LimitReader(lookup.Reader(), 256*4))
		} else {
			palette = []byte(lookup.RawString())
		}
		if paletteN == 0 {
			return nil, false
		}
		n = 1
	}
	if n == 0 {
		return nil, false
	}
	buf := make([]byte, width*height*n)
	if _, err := io.ReadFull(x.Reader(), buf); err != nil {
		return nil, false
	}
	var alpha []byte
	if mask := x.Key("SMask"); mask.Kind() == pdf.Stream && int(mask.Key("Width").Int64()) == width && int(mask.Key("Height").Int64()) == height &&
		mask.Key("BitsPerComponent").Int64() == 8 && len(filterNames(mask.Key("Filter"))) <= 1 {
		alpha = make([]byte, width*height)
		if _, err := io.ReadFull(mask.Reader(), alpha); err != nil {
			alpha = nil
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := range width * height {
		var r, g, b byte
		px := buf[i*n : i*n+n]
		if palette != nil {
			at := int(px[0]) * paletteN
			if at+paletteN > len(palette) {
				return nil, false
			}
			px = palette[at : at+paletteN]
		}
		switch len(px) {
		case 1:
			r, g, b = px[0], px[0], px[0]
		case 3:
			r, g, b = px[0], px[1], px[2]
		case 4:
			c := color.CMYK{C: px[0], M: px[1], Y: px[2], K: px[3]}
			r, g, b = color.CMYKToRGB(c.C, c.M, c.Y, c.K)
		}
		if alpha != nil {
			a := int(alpha[i])
			r = byte((int(r)*a + 255*(255-a)) / 255)
			g = byte((int(g)*a + 255*(255-a)) / 255)
			b = byte((int(b)*a + 255*(255-a)) / 255)
		}
		out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2], out.Pix[i*4+3] = r, g, b, 255
	}
	return out, true
}

// components is the number of samples per pixel of a colour space, 0 for one
// this code does not read.
func components(space pdf.Value) int {
	name := space.Name()
	if space.Kind() == pdf.Array {
		name = space.Index(0).Name()
		if name == "ICCBased" {
			switch n := space.Index(1).Key("N").Int64(); n {
			case 1, 3, 4:
				return int(n)
			}
			return 0
		}
	}
	switch name {
	case "DeviceGray", "CalGray":
		return 1
	case "DeviceRGB", "CalRGB":
		return 3
	case "DeviceCMYK":
		return 4
	}
	return 0
}

// shrink scales an image down, by whole steps, until no side is longer than
// MaxImageSide.
func shrink(src image.Image) image.Image {
	b := src.Bounds()
	step := (max(b.Dx(), b.Dy()) + MaxImageSide - 1) / MaxImageSide
	if step <= 1 {
		return src
	}
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()/step, b.Dy()/step))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			out.Set(x, y, src.At(b.Min.X+x*step, b.Min.Y+y*step))
		}
	}
	return out
}

func encodePNG(img image.Image) (Image, bool) {
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return Image{}, false
	}
	return Image{MediaType: "image/png", Data: buf.Bytes(), Width: img.Bounds().Dx(), Height: img.Bounds().Dy()}, true
}

func encodeJPEG(img image.Image) (Image, bool) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		return Image{}, false
	}
	return Image{MediaType: "image/jpeg", Data: buf.Bytes(), Width: img.Bounds().Dx(), Height: img.Bounds().Dy()}, true
}
