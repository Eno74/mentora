package extract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
)

// HWPX: a zip whose first entry, mimetype, says application/hwp+zip. The
// body text is Contents/section0.xml, section1.xml, …: paragraphs (p) of
// runs (run) of text (t), with tables (tbl, tr, tc) and other objects inside
// the runs and the saved layout (linesegarray) at a paragraph's end.

// hwpxMaxPart is the most one small part (mimetype, the manifest) is read to.
const hwpxMaxPart = 1 << 20

// isHWPX reports whether the zip with these parts is an HWPX document.
func isHWPX(files map[string]*zip.File) (bool, error) {
	mimetype, ok := files["mimetype"]
	if !ok {
		return false, nil
	}
	kind, err := readPart(mimetype)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(kind)) == "application/hwp+zip", nil
}

// readHWPX reads an HWPX document, of these parts by name.
func (d *hwpDoc) readHWPX(files map[string]*zip.File) error {
	type section struct {
		n    int
		file *zip.File
	}
	var sections []section
	for name, f := range files {
		if rest, ok := strings.CutPrefix(name, "Contents/section"); ok {
			if n, err := strconv.Atoi(strings.TrimSuffix(rest, ".xml")); err == nil && strings.HasSuffix(rest, ".xml") {
				sections = append(sections, section{n, f})
			}
		}
	}
	// An encrypted package lists how each part was encrypted.
	if manifest, ok := files["META-INF/manifest.xml"]; ok {
		m, err := readPart(manifest)
		if err != nil {
			return err
		}
		if bytes.Contains(m, []byte("encryption-data")) {
			return errPassword
		}
	}
	if len(sections) == 0 {
		return errDamaged
	}
	slices.SortFunc(sections, func(a, b section) int { return a.n - b.n })
	budget := &limitedInflate{left: hwpMaxInflated}
	for _, s := range sections {
		rc, err := s.file.Open()
		if err != nil {
			return errDamaged
		}
		budget.r = rc
		d.section()
		err = d.hwpxSection(budget)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func readPart(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, errDamaged
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, hwpxMaxPart+1))
	if err != nil || len(data) > hwpxMaxPart {
		return nil, errDamaged
	}
	return data, nil
}

// What an open element is, for what its end does.
const (
	elemOther = iota
	elemPara
	elemText
	elemFrame
	elemRow
	elemCell
	elemScript
)

// hwpxSection writes the paragraphs of one section's XML.
func (d *hwpDoc) hwpxSection(r io.Reader) error {
	dec := xml.NewDecoder(r)
	var (
		open   []int              // the kinds of the open elements
		paras  []*strings.Builder // the text of the open paragraphs, outermost first
		para   *hwpPara           // the open paragraph of the body text
		frames *hwpFrames
		inText int // open t elements
	)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.Is(err, errDamaged) {
				return err
			}
			return errDamaged
		}
		switch t := tok.(type) {
		case xml.StartElement:
			kind := elemOther
			switch t.Name.Local {
			case "p":
				kind = elemPara
				if len(paras) == 0 {
					para = &hwpPara{pageBreak: attr(t, "pageBreak") == "1"}
					frames = &hwpFrames{para: para}
				}
				paras = append(paras, &strings.Builder{})
			case "t":
				kind = elemText
				inText++
			case "tab":
				if inText > 0 {
					paras[len(paras)-1].WriteByte('\t')
				}
			case "lineBreak":
				if inText > 0 {
					paras[len(paras)-1].WriteByte('\n')
				}
			case "nbSpace", "fwSpace":
				if inText > 0 {
					paras[len(paras)-1].WriteByte(' ')
				}
			case "hyphen":
				if inText > 0 {
					paras[len(paras)-1].WriteByte('-')
				}
			case "script":
				// An equation's script, in the line where the equation sits.
				if len(paras) > 0 {
					kind = elemScript
					inText++
					paras[len(paras)-1].WriteByte(' ')
				}
			case "tbl":
				if frames != nil {
					kind = elemFrame
					frames.push(&hwpFrame{table: true, row: -1})
				}
			case "header", "footer":
				if frames != nil {
					kind = elemFrame
					frames.push(&hwpFrame{skip: true})
				}
			case "tr":
				if f := frames.top(); f != nil && f.table {
					kind = elemRow
					f.endCell()
					f.row++
				}
			case "tc":
				if f := frames.top(); f != nil && f.table && f.row >= 0 {
					kind = elemCell
					f.startCell(f.row)
				}
			case "lineseg":
				// Only the body paragraph's own lines: its tables' paragraphs have
				// closed by the time its linesegarray comes.
				if len(paras) == 1 {
					vert, _ := strconv.ParseInt(attr(t, "vertpos"), 10, 32)
					if !para.layout {
						flags, _ := strconv.ParseUint(attr(t, "flags"), 10, 32)
						para.layout, para.firstVert, para.flags = true, int32(vert), uint32(flags)
					}
					para.lastVert = int32(vert)
				}
			}
			open = append(open, kind)
		case xml.EndElement:
			if len(open) == 0 {
				return errDamaged
			}
			kind := open[len(open)-1]
			open = open[:len(open)-1]
			switch kind {
			case elemText:
				inText--
			case elemScript:
				inText--
				paras[len(paras)-1].WriteByte(' ')
			case elemPara:
				text := paras[len(paras)-1].String()
				paras = paras[:len(paras)-1]
				if len(paras) == 0 {
					for frames.top() != nil {
						frames.pop()
					}
					para.text.WriteString(text)
					d.paragraph(para)
					para, frames = nil, nil
				} else {
					frames.add(text)
				}
			case elemFrame:
				frames.pop()
			case elemCell:
				if f := frames.top(); f != nil {
					f.endCell()
				}
			}
		case xml.CharData:
			if inText > 0 && len(paras) > 0 {
				paras[len(paras)-1].WriteString(strings.Map(func(r rune) rune {
					if isPrivateUse(r) {
						return -1
					}
					return r
				}, string(t)))
			}
		}
	}
	if len(open) != 0 {
		return errDamaged
	}
	return nil
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
