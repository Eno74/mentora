package extract

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// This file is the worker's side of ReadExam. It runs only in the bounded
// child process.

const (
	// maxFigures is how many pictures and drawings of one page are told.
	maxFigures = 200
	// minFigure is the least width and height, in points, of what counts as a
	// figure: rules, underlines and bullets are below it.
	minFigure = 10
	// scanShare is how much of a page a picture covers to be the page's scan.
	scanShare = 0.5
)

func examMain(args []string) int {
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
	out := readExam(data, ExamLimits{MaxPages: n[0], MaxChars: n[1], MaxImages: n[2], MaxImageBytes: n[3]})
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		return 1
	}
	return 0
}

func readExam(data []byte, limits ExamLimits) (out examOutput) {
	defer func() {
		if r := recover(); r != nil {
			err, _ := r.(error)
			switch {
			case errors.Is(err, errTooManyPages):
				out = examOutput{Error: "too_many_pages"}
			case errors.Is(err, errTooMuchText):
				out = examOutput{Error: "too_much_text"}
			default:
				out = examOutput{Error: "unreadable"}
			}
		}
	}()
	doc, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return examOutput{Error: "unreadable"}
	}
	w := &pageWalk{maxPages: limits.MaxPages}
	w.visit(doc.Trailer().Key("Root").Key("Pages"), inherited{}, 0)
	if len(w.pages) == 0 {
		return examOutput{Error: "unreadable"}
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
		page := examPage(p, &left, pics)
		out.Pages = append(out.Pages, page)
	}
	return out
}

// pageView is the part of the page a viewer shows (its crop box inside its
// media box) and how it is turned, which says where on the shown page a point
// of the page's own space is.
type pageView struct {
	box    rect
	rotate int // 0, 90, 180 or 270, clockwise
}

func viewOf(p page) pageView {
	read := func(v pdf.Value) (rect, bool) {
		if v.Kind() != pdf.Array || v.Len() != 4 {
			return rect{}, false
		}
		r := bounds([][2]float64{{v.Index(0).Float64(), v.Index(1).Float64()}, {v.Index(2).Float64(), v.Index(3).Float64()}})
		return r, r.x1-r.x0 >= 1 && r.y1-r.y0 >= 1
	}
	// US Letter, what a viewer assumes of a page that does not say.
	box := rect{0, 0, 612, 792}
	if media, ok := read(p.mediaBox); ok {
		box = media
	}
	if crop, ok := read(p.cropBox); ok {
		crop = rect{max(crop.x0, box.x0), max(crop.y0, box.y0), min(crop.x1, box.x1), min(crop.y1, box.y1)}
		if crop.x1-crop.x0 >= 1 && crop.y1-crop.y0 >= 1 {
			box = crop
		}
	}
	rotate := 0
	if p.rotate.Kind() == pdf.Integer {
		rotate = int(((p.rotate.Int64() % 360) + 360) % 360)
		if rotate%90 != 0 {
			rotate = 0
		}
	}
	return pageView{box: box, rotate: rotate}
}

// point is where (x, y) of the page's own space is on the shown page, in
// fractions of its width and height from the top left.
func (v pageView) point(x, y float64) (float64, float64) {
	fx := (x - v.box.x0) / (v.box.x1 - v.box.x0)
	fy := (y - v.box.y0) / (v.box.y1 - v.box.y0)
	switch v.rotate {
	case 90:
		return fy, fx
	case 180:
		return 1 - fx, fy
	case 270:
		return 1 - fy, 1 - fx
	}
	return fx, 1 - fy
}

// area is r as a Box of the shown page, cut to the page; false when nothing
// of it is on the page.
func (v pageView) area(r rect) (Box, bool) {
	ax, ay := v.point(r.x0, r.y0)
	bx, by := v.point(r.x1, r.y1)
	x0, x1 := min(ax, bx), max(ax, bx)
	y0, y1 := min(ay, by), max(ay, by)
	x0, y0, x1, y1 = max(x0, 0), max(y0, 0), min(x1, 1), min(y1, 1)
	if !(x1 > x0) || !(y1 > y0) {
		return Box{}, false
	}
	return Box{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
}

// examPage reads one page: its lines with their places, its figures and, of
// a page that is only a picture, the picture.
func examPage(p page, left *int, pics *pictures) ExamPage {
	var pieces []piece
	var covers []cover
	var shown []shownImage
	var drawn []drawing
	interpretPage(p, &pieces, &covers, &shown, &drawn)
	for _, a := range coveringAnnotations(p.node.Key("Annots")) {
		covers = append(covers, cover{area: a, seq: math.MaxInt})
	}
	// Text something painted later hides (white ink, a box over it) is a
	// blank whose answer is still in the file: it is marked.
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
	view := viewOf(p)
	out := ExamPage{Lines: []ExamLine{}, Figures: []Box{}, Shown: []ExamFigure{}}

	// A run is a stretch of text the content stream shows in one go. A
	// producer may show each word, even each letter, by itself: runs on one
	// baseline that follow each other closely are one line.
	type run struct {
		text string
		area rect
		h    float64
	}
	var runs []run
	var text strings.Builder
	var area rect
	glyphs, space, under := 0, false, false
	lineY, lineH := 0.0, 0.0
	flush := func() {
		if under {
			text.WriteString(CoveredClose)
			under = false
		}
		if glyphs > 0 {
			if line := strings.TrimSpace(strings.ToValidUTF8(text.String(), string(utf8.RuneError))); line != "" {
				n := utf8.RuneCountInString(line)
				if n > *left {
					panic(errTooMuchText)
				}
				*left -= n
				runs = append(runs, run{line, area, lineH})
			}
		}
		text.Reset()
		glyphs, space = 0, false
	}
	// emit turns the runs into lines: a run joins the line before it when it
	// stands on the same baseline and starts where that line ends, give or
	// take a word gap. A wider gap (the gutter between two columns, the cells
	// of a table) keeps them apart.
	emit := func() {
		var lines []run
		for _, r := range runs {
			if n := len(lines); n > 0 {
				last := &lines[n-1]
				h := max(last.h, r.h)
				gap := r.area.x0 - last.area.x1
				sameBase := math.Abs((r.area.y0+r.area.y1)/2-(last.area.y0+last.area.y1)/2) <= 0.35*h
				if sameBase && gap >= -0.5*h && gap <= 1.2*h {
					if gap > 0.2*h {
						last.text += " "
					}
					last.text += r.text
					last.area = rect{min(last.area.x0, r.area.x0), min(last.area.y0, r.area.y0), max(last.area.x1, r.area.x1), max(last.area.y1, r.area.y1)}
					last.h = h
					continue
				}
			}
			lines = append(lines, r)
		}
		for _, l := range lines {
			if box, ok := view.area(l.area); ok {
				out.Lines = append(out.Lines, ExamLine{Text: l.text, Box: box})
			}
		}
	}
	for _, pc := range pieces {
		switch pc.kind {
		case 'n':
			flush()
		case 's':
			space = true
		case 'g':
			// A glyph far above or below the line it would join starts a line
			// of its own, whatever the content stream said.
			if glyphs > 0 && math.Abs(pc.y-lineY) > 0.7*max(lineH, pc.h) {
				flush()
			}
			h := pc.h
			if h <= 0 {
				h = 10
			}
			// The glyph's box: the middle is 0.35 em above the baseline.
			g := rect{pc.x - pc.w/2, pc.y - 0.6*h, pc.x + pc.w/2, pc.y + 0.5*h}
			if glyphs == 0 {
				area, lineY, lineH = g, pc.y, h
			} else {
				area = rect{min(area.x0, g.x0), min(area.y0, g.y0), max(area.x1, g.x1), max(area.y1, g.y1)}
				lineH = max(lineH, h)
			}
			if space && glyphs > 0 {
				if under && !pc.under {
					text.WriteString(CoveredClose)
					under = false
				}
				text.WriteByte(' ')
			}
			space = false
			if pc.under != under {
				if pc.under {
					text.WriteString(CoveredOpen)
				} else {
					text.WriteString(CoveredClose)
				}
				under = pc.under
			}
			text.WriteString(pc.text)
			glyphs++
		}
	}
	flush()
	emit()

	pageArea := (view.box.x1 - view.box.x0) * (view.box.y1 - view.box.y0)
	width, height := view.size()
	var scan *shownImage
	for i, s := range shown {
		w, h := s.area.x1-s.area.x0, s.area.y1-s.area.y0
		if w < minFigure || h < minFigure {
			continue
		}
		if box, ok := view.area(s.area); ok && len(out.Figures) < maxFigures {
			out.Figures = append(out.Figures, box)
		}
		if w*h >= scanShare*pageArea && (scan == nil || w*h > (scan.area.x1-scan.area.x0)*(scan.area.y1-scan.area.y0)) {
			scan = &shown[i]
		}
	}
	for _, d := range drawn {
		a := d.area
		if d.backdrop || a.x1-a.x0 < minFigure || a.y1-a.y0 < minFigure {
			continue
		}
		// A frame around the whole page is no figure.
		if (a.x1-a.x0)*(a.y1-a.y0) > 0.8*pageArea {
			continue
		}
		if box, ok := view.area(a); ok && len(out.Figures) < maxFigures {
			out.Figures = append(out.Figures, box)
		}
	}
	if scan != nil && len(out.Lines) == 0 && pics.images > 0 {
		if img, ok := pics.convert(scan.xobject); ok && len(img.Data) <= pics.bytes {
			if box, ok := view.area(scan.area); ok {
				pics.images--
				pics.bytes -= len(img.Data)
				out.Scan, out.ScanBox = &img, box
			}
		}
	}
	if out.Scan != nil {
		return out
	}

	shapes := shapesOf(drawn, view, pageArea)
	out.Lines = withBlanks(out.Lines, shapes, width, height)
	// The figures a question may show by themselves: the pictures, the
	// largest first, and the drawings that are not boxes or tables of text.
	slices.SortStableFunc(shown, func(a, b shownImage) int {
		return cmp.Compare((b.area.x1-b.area.x0)*(b.area.y1-b.area.y0), (a.area.x1-a.area.x0)*(a.area.y1-a.area.y0))
	})
	for _, s := range shown {
		if len(out.Shown) == perPage || s.area.x1-s.area.x0 < minShownWidth || s.area.y1-s.area.y0 < minShownHeight {
			continue
		}
		box, ok := view.area(s.area)
		if !ok {
			continue
		}
		f := ExamFigure{Box: box, Picture: true}
		if pics.images > 0 {
			if img, ok := pics.convert(s.xobject); ok && len(img.Data) <= pics.bytes {
				pics.images--
				pics.bytes -= len(img.Data)
				f.Image = &img
			}
		}
		out.Shown = append(out.Shown, f)
	}
	for _, s := range shapes {
		if len(out.Shown) == maxShown {
			break
		}
		if s.frame || s.box.W*width < minDrawing || s.box.H*height < minDrawing {
			continue
		}
		// A grid with text in it is a table: the text says it.
		if s.straight && len(inside(out.Lines, s.box)) >= 2 {
			continue
		}
		out.Shown = append(out.Shown, ExamFigure{Box: s.box})
	}
	for i, f := range out.Shown {
		out.Lines = append(out.Lines, ExamLine{Box: f.Box, Kind: LineFigure, Figure: i + 1})
	}
	out.Lines = readingOrder(out.Lines)
	return out
}

// Bounds of the figures of a page a question shows by itself.
const (
	// minDrawing is the least width and height, in points, of a drawing
	// that is a figure.
	minDrawing = 30
	// maxShown is how many figures of one page are told, pictures and
	// drawings together.
	maxShown = 12
	// maxShapeParts bounds the paths grouped into shapes, which takes time
	// that grows with their square.
	maxShapeParts = 1500
)

// size is the width and height of the shown page, in points.
func (v pageView) size() (float64, float64) {
	w, h := v.box.x1-v.box.x0, v.box.y1-v.box.y0
	if v.rotate == 90 || v.rotate == 270 {
		return h, w
	}
	return w, h
}

// drawnShape is paths of a page that touch each other: a box, a table, a
// diagram.
type drawnShape struct {
	box Box
	// frame: all of it lies on the edge of its box, a box drawn around
	// something (or nothing).
	frame bool
	// straight: all of it runs along the axes.
	straight bool
}

// shapesOf groups the paths the page draws into shapes. A box drawn as one
// path is taken as its four sides, so what stands inside a box is not part
// of it unless it touches its sides. White backgrounds and frames around the
// whole page are left out.
func shapesOf(drawn []drawing, view pageView, pageArea float64) []drawnShape {
	type part struct {
		area     rect
		straight bool
	}
	var parts []part
	for _, d := range drawn {
		a := d.area
		if d.backdrop || (a.x1-a.x0)*(a.y1-a.y0) > 0.8*pageArea {
			continue
		}
		if d.straight && a.x1-a.x0 >= 2 && a.y1-a.y0 >= 2 {
			parts = append(parts, part{rect{a.x0, a.y0, a.x1, a.y0}, true}, part{rect{a.x0, a.y1, a.x1, a.y1}, true},
				part{rect{a.x0, a.y0, a.x0, a.y1}, true}, part{rect{a.x1, a.y0, a.x1, a.y1}, true})
		} else {
			parts = append(parts, part{a, d.straight})
		}
		if len(parts) >= maxShapeParts {
			break
		}
	}
	group := make([]int, len(parts))
	for i := range group {
		group[i] = i
	}
	var root func(int) int
	root = func(i int) int {
		for group[i] != i {
			group[i] = group[group[i]]
			i = group[i]
		}
		return i
	}
	const touch = 1.5
	for i := range parts {
		a := parts[i].area
		for j := i + 1; j < len(parts); j++ {
			b := parts[j].area
			if a.x0 <= b.x1+touch && b.x0 <= a.x1+touch && a.y0 <= b.y1+touch && b.y0 <= a.y1+touch {
				group[root(i)] = root(j)
			}
		}
	}
	members := map[int][]part{}
	var order []int
	for i := range parts {
		r := root(i)
		if _, ok := members[r]; !ok {
			order = append(order, r)
		}
		members[r] = append(members[r], parts[i])
	}
	var out []drawnShape
	for _, r := range order {
		list := members[r]
		all := rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		straight := true
		for _, m := range list {
			all = rect{min(all.x0, m.area.x0), min(all.y0, m.area.y0), max(all.x1, m.area.x1), max(all.y1, m.area.y1)}
			straight = straight && m.straight
		}
		frame := straight && all.x1-all.x0 >= 2 && all.y1-all.y0 >= 2
		for _, m := range list {
			a := m.area
			onTop := a.y1-a.y0 < touch && (math.Abs(a.y0-all.y0) < touch || math.Abs(a.y0-all.y1) < touch)
			onSide := a.x1-a.x0 < touch && (math.Abs(a.x0-all.x0) < touch || math.Abs(a.x0-all.x1) < touch)
			frame = frame && (onTop || onSide)
		}
		// Lines have no width: the box takes in half a point around them.
		box, ok := view.area(rect{all.x0 - 0.5, all.y0 - 0.5, all.x1 + 0.5, all.y1 + 0.5})
		if ok {
			out = append(out, drawnShape{box: box, frame: frame, straight: straight})
		}
	}
	return out
}

// inside returns the indexes of the lines of text whose middle is in box.
func inside(lines []ExamLine, box Box) []int {
	var out []int
	for i, l := range lines {
		x, y := l.Box.X+l.Box.W/2, l.Box.Y+l.Box.H/2
		if l.Kind == "" && x >= box.X && x <= box.X+box.W && y >= box.Y && y <= box.Y+box.H {
			out = append(out, i)
		}
	}
	return out
}

// Bounds of a box that is a blank to fill in, in points.
const (
	minBlankWidth  = 12
	minBlankHeight = 8
	maxBlankHeight = 120
	// maxBlankLabel is the most characters of what a blank box holds: its
	// label, "(A)" or "㉠".
	maxBlankLabel = 8
)

// withBlanks makes each box drawn around nothing or around a short label (a
// blank of the exam, "(A)") a line of its own, in place of its label: the
// label is said to be a blank where it stands, and where it stands is the box.
func withBlanks(lines []ExamLine, shapes []drawnShape, width, height float64) []ExamLine {
	for _, s := range shapes {
		w, h := s.box.W*width, s.box.H*height
		if !s.frame || w < minBlankWidth || h < minBlankHeight || h > maxBlankHeight {
			continue
		}
		in := inside(lines, s.box)
		if len(in) > 1 {
			continue
		}
		blank := ExamLine{Box: s.box, Kind: LineBlank}
		if len(in) == 1 {
			if utf8.RuneCountInString(lines[in[0]].Text) > maxBlankLabel {
				continue
			}
			blank.Text = lines[in[0]].Text
			lines = slices.Delete(lines, in[0], in[0]+1)
		}
		lines = append(lines, blank)
	}
	return lines
}

// readingOrder puts each line after the lines above it in its column: a
// producer may show a line long after the lines around it (the label of a
// box drawn last, a title), and the order of the content stream is then not
// the order of the page. Lines keep their order otherwise: the columns of a
// page are read one after the other.
func readingOrder(lines []ExamLine) []ExamLine {
	split := gutter(lines)
	column := func(b Box) int {
		switch {
		case split <= 0:
			return 0
		case b.X+b.W <= split:
			return 1
		case b.X >= split:
			return 2
		}
		return 0
	}
	for i := 1; i < len(lines); i++ {
		l := lines[i]
		middle, col := l.Box.Y+l.Box.H/2, column(l.Box)
		j := i
		for ; j > 0; j-- {
			before := lines[j-1].Box
			if before.Y <= middle {
				break
			}
			if c := column(before); c != 0 && col != 0 && c != col {
				break
			}
		}
		if j < i {
			copy(lines[j+1:i+1], lines[j:i])
			lines[j] = l
		}
	}
	return lines
}

// gutter is where the page splits into two columns: a place in its middle
// that at most two lines cross with at least three lines on each side; 0
// when there is none.
func gutter(lines []ExamLine) float64 {
	best, fewest := 0.0, 3
	for x := 0.3; x <= 0.7; x += 0.01 {
		cross, leftOf, rightOf := 0, 0, 0
		for _, l := range lines {
			switch {
			case l.Box.X+l.Box.W <= x:
				leftOf++
			case l.Box.X >= x:
				rightOf++
			default:
				cross++
			}
		}
		if cross < fewest && leftOf >= 3 && rightOf >= 3 {
			best, fewest = x, cross
		}
	}
	return best
}
