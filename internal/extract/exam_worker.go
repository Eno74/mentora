package extract

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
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
	var drawn []rect
	interpretPage(p, &pieces, &covers, &shown, &drawn)
	view := viewOf(p)
	out := ExamPage{Lines: []ExamLine{}, Figures: []Box{}}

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
	glyphs, space := 0, false
	lineY, lineH := 0.0, 0.0
	flush := func() {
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
				text.WriteByte(' ')
			}
			space = false
			text.WriteString(pc.text)
			glyphs++
		}
	}
	flush()
	emit()

	pageArea := (view.box.x1 - view.box.x0) * (view.box.y1 - view.box.y0)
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
		if d.x1-d.x0 < minFigure || d.y1-d.y0 < minFigure {
			continue
		}
		// A frame around the whole page is no figure.
		if (d.x1-d.x0)*(d.y1-d.y0) > 0.8*pageArea {
			continue
		}
		if box, ok := view.area(d); ok && len(out.Figures) < maxFigures {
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
	return out
}
