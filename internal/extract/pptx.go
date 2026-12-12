package extract

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// PPTX: a PowerPoint presentation, a zip of XML (Office Open XML, ECMA-376).
// ppt/presentation.xml lists the slides in order (sldIdLst), each by a
// relationship to its part, ppt/slides/slideN.xml. A slide's shapes hold
// text bodies of DrawingML paragraphs (a:p) of runs (a:r) of text (a:t);
// a table (a:tbl) has rows (a:tr) of cells (a:tc), each with a text body. A
// slide's relationships lead to its notes (notesSlide) and to the drawings
// of its SmartArt diagrams (diagramDrawing).
//
// What comes out is text like a PDF's: "--- page N ---" before each slide,
// a page per slide, hidden ones too. A line per paragraph, a line per table
// row with its cells between " | ", then the diagrams' text, then the
// speaker notes after a "[발표자 노트]" line. Slide numbers, dates, footers
// and headers are left out; pictures and charts are not read, so a slide of
// only pictures is a page without text.

// pptxPresentation is the part that makes a zip a presentation.
const pptxPresentation = "ppt/presentation.xml"

// pptxNotesHeading is the line before a slide's speaker notes.
const pptxNotesHeading = "[발표자 노트]"

// Placeholders whose text is not the slide's: the slide number, the date,
// the footer, the header, and the picture of the slide on a notes page.
var pptxSkippedPlaceholder = map[string]bool{"sldNum": true, "dt": true, "ftr": true, "hdr": true, "sldImg": true}

// pptxRel is a relationship of a part, its target resolved to a part name.
type pptxRel struct {
	id, kind, target string
}

func readPPTX(files map[string]*zip.File, maxPages int, text *textWriter) (workerOutput, error) {
	pres, err := readPart(files[pptxPresentation])
	if err != nil {
		return workerOutput{}, err
	}
	ids, err := pptxSlideIDs(pres)
	if err != nil {
		return workerOutput{}, err
	}
	rels, err := pptxRels(files, pptxPresentation)
	if err != nil {
		return workerOutput{}, err
	}
	byID := make(map[string]pptxRel, len(rels))
	for _, r := range rels {
		byID[r.id] = r
	}
	if len(ids) > maxPages {
		return workerOutput{}, errTooManyPages
	}
	budget := &limitedInflate{left: hwpMaxInflated}
	out := workerOutput{Format: "pptx"}
	for _, id := range ids {
		r, ok := byID[id]
		if !ok || !strings.HasSuffix(r.kind, "/slide") {
			return workerOutput{}, errDamaged
		}
		lines, notes, err := pptxSlide(files, r.target, budget)
		if err != nil {
			return workerOutput{}, err
		}
		out.Pages++
		text.raw(fmt.Sprintf("--- page %d ---\n", out.Pages))
		before := text.letters
		for _, line := range lines {
			text.show(line)
			text.newline()
		}
		if len(notes) > 0 {
			text.show(pptxNotesHeading)
			text.newline()
			for _, line := range notes {
				text.show(line)
				text.newline()
			}
		}
		// One blank line after the page, as a PDF's.
		text.newline()
		text.raw("\n")
		if text.letters > before {
			out.TextPages++
		}
	}
	return out, nil
}

// pptxSlide reads the text of the slide part name: its own and its diagrams'
// lines, and the lines of its speaker notes.
func pptxSlide(files map[string]*zip.File, name string, budget *limitedInflate) (lines, notes []string, err error) {
	if lines, err = pptxPartText(files, name, budget); err != nil {
		return nil, nil, err
	}
	rels, err := pptxRels(files, name)
	if err != nil {
		return nil, nil, err
	}
	haveNotes := false
	for _, r := range rels {
		switch {
		case strings.HasSuffix(r.kind, "/diagramDrawing"):
			more, err := pptxPartText(files, r.target, budget)
			if err != nil {
				return nil, nil, err
			}
			lines = append(lines, more...)
		case strings.HasSuffix(r.kind, "/notesSlide") && !haveNotes:
			haveNotes = true
			if notes, err = pptxPartText(files, r.target, budget); err != nil {
				return nil, nil, err
			}
		}
	}
	return lines, notes, nil
}

// pptxSlideIDs are the relationship IDs of the slides, in their order.
func pptxSlideIDs(pres []byte) ([]string, error) {
	var p struct {
		Slides []struct {
			Attrs []xml.Attr `xml:",any,attr"`
		} `xml:"sldIdLst>sldId"`
	}
	if err := xml.Unmarshal(pres, &p); err != nil {
		return nil, errDamaged
	}
	ids := make([]string, 0, len(p.Slides))
	for _, s := range p.Slides {
		// r:id, in the relationships namespace; the plain id is a number.
		for _, a := range s.Attrs {
			if a.Name.Local == "id" && a.Name.Space != "" {
				ids = append(ids, a.Value)
			}
		}
	}
	return ids, nil
}

// pptxRels are the relationships of the part name to other parts of the
// package, in their order; none when it has no relationships part.
func pptxRels(files map[string]*zip.File, name string) ([]pptxRel, error) {
	dir, base := path.Split(name)
	f, ok := files[dir+"_rels/"+base+".rels"]
	if !ok {
		return nil, nil
	}
	data, err := readPart(f)
	if err != nil {
		return nil, err
	}
	var rs struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Type   string `xml:"Type,attr"`
			Target string `xml:"Target,attr"`
			Mode   string `xml:"TargetMode,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.Unmarshal(data, &rs); err != nil {
		return nil, errDamaged
	}
	out := make([]pptxRel, 0, len(rs.Rels))
	for _, r := range rs.Rels {
		if r.Mode == "External" {
			continue
		}
		target := strings.TrimPrefix(r.Target, "/")
		if !strings.HasPrefix(r.Target, "/") {
			target = path.Join(dir, r.Target)
		}
		out = append(out, pptxRel{id: r.ID, kind: r.Type, target: target})
	}
	return out, nil
}

// pptxPartText reads the lines of the part name.
func pptxPartText(files map[string]*zip.File, name string, budget *limitedInflate) ([]string, error) {
	f, ok := files[name]
	if !ok {
		return nil, errDamaged
	}
	rc, err := f.Open()
	if err != nil {
		return nil, errDamaged
	}
	defer rc.Close()
	budget.r = rc
	return pptxText(budget)
}

// pptxShape is a shape whose text is being read; skip when it is a
// placeholder left out.
type pptxShape struct {
	skip bool
}

// pptxTable is a table being read.
type pptxTable struct {
	rows   [][]string
	inCell bool
	skip   bool // the cell is the continuation of a merged one
	cell   []string
}

// pptxText reads the lines of a slide, notes or diagram drawing part: its
// paragraphs and table rows in the order of its shapes.
func pptxText(r io.Reader) ([]string, error) {
	dec := xml.NewDecoder(r)
	var (
		lines  []string
		shapes []*pptxShape
		tables []*pptxTable
		// open are the open elements' ends: what each closes.
		open []func()
		para *strings.Builder
		// fallback counts the open elements of an mc:Fallback, which repeats
		// what its mc:Choice holds.
		fallback int
		inText   int
	)
	skipped := func() bool {
		for _, s := range shapes {
			if s.skip {
				return true
			}
		}
		return false
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.Is(err, errDamaged) || errors.Is(err, errTooMuchText) {
				return nil, err
			}
			return nil, errDamaged
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if fallback > 0 {
				fallback++
				continue
			}
			end := func() {}
			drawing := strings.HasSuffix(t.Name.Space, "/drawingml/2006/main") || strings.HasSuffix(t.Name.Space, "/drawingml/main")
			switch {
			case t.Name.Local == "Fallback" && strings.HasSuffix(t.Name.Space, "/markup-compatibility/2006"):
				fallback = 1
				continue
			case t.Name.Local == "sp" && !drawing:
				s := &pptxShape{}
				shapes = append(shapes, s)
				end = func() { shapes = shapes[:len(shapes)-1] }
			case t.Name.Local == "ph" && !drawing:
				if len(shapes) > 0 && pptxSkippedPlaceholder[attr(t, "type")] {
					shapes[len(shapes)-1].skip = true
				}
			case drawing && t.Name.Local == "tbl":
				tbl := &pptxTable{}
				tables = append(tables, tbl)
				end = func() {
					tables = tables[:len(tables)-1]
					var rows []string
					for _, cells := range tbl.rows {
						if hasText(cells) {
							rows = append(rows, strings.Join(cells, " | "))
						}
					}
					pptxAdd(&lines, tables, rows...)
				}
			case drawing && t.Name.Local == "tr" && len(tables) > 0:
				tbl := tables[len(tables)-1]
				tbl.rows = append(tbl.rows, nil)
			case drawing && t.Name.Local == "tc" && len(tables) > 0:
				tbl := tables[len(tables)-1]
				if len(tbl.rows) == 0 {
					return nil, errDamaged
				}
				tbl.inCell, tbl.skip, tbl.cell = true, attr(t, "hMerge") == "1", nil
				end = func() {
					if !tbl.skip {
						row := &tbl.rows[len(tbl.rows)-1]
						*row = append(*row, strings.Join(tbl.cell, " "))
					}
					tbl.inCell = false
				}
			case drawing && t.Name.Local == "p":
				para = &strings.Builder{}
				p := para
				end = func() {
					para = nil
					if !skipped() && strings.TrimSpace(p.String()) != "" {
						pptxAdd(&lines, tables, p.String())
					}
				}
			case drawing && t.Name.Local == "t":
				inText++
				end = func() { inText-- }
			case drawing && t.Name.Local == "br":
				if para != nil {
					para.WriteByte('\n')
				}
			}
			open = append(open, end)
		case xml.EndElement:
			if fallback > 0 {
				fallback--
				continue
			}
			if len(open) == 0 {
				return nil, errDamaged
			}
			open[len(open)-1]()
			open = open[:len(open)-1]
		case xml.CharData:
			if inText > 0 && para != nil && fallback == 0 {
				para.Write(t)
			}
		}
	}
	if len(open) != 0 || fallback != 0 {
		return nil, errDamaged
	}
	return lines, nil
}

// pptxAdd takes lines where they belong: the open cell of the innermost
// table (a line break in a cell is a space), else the part's lines.
func pptxAdd(lines *[]string, tables []*pptxTable, add ...string) {
	if len(tables) > 0 {
		if tbl := tables[len(tables)-1]; tbl.inCell {
			for _, l := range add {
				tbl.cell = append(tbl.cell, strings.ReplaceAll(l, "\n", " "))
			}
			return
		}
	}
	*lines = append(*lines, add...)
}
