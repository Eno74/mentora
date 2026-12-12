package extract

import (
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// HWP 5: an OLE compound file. The stream FileHeader says what the document
// is; the storage BodyText holds a stream per section (Section0, Section1,
// …) of records, compressed with raw deflate unless FileHeader says not.

// hwpMaxInflated is the most all the streams of a document may inflate to.
// The text that may come out is a small part of it. A variable for tests.
var hwpMaxInflated int64 = 256 << 20

// hwpMaxRecord is the largest record kept whole (a paragraph's text).
const hwpMaxRecord = 16 << 20

// FileHeader properties.
const (
	hwpCompressed   = 1 << 0
	hwpPassword     = 1 << 1
	hwpDistribution = 1 << 2
	hwpDRM          = 1 << 4
	hwpCertCrypt    = 1 << 8  // encrypted for a certificate
	hwpCertDRM      = 1 << 10 // DRM by certificate
)

// Record tags of the body text.
const (
	tagParaHeader = 66
	tagParaText   = 67
	tagLineSeg    = 69
	tagCtrlHeader = 71
	tagListHeader = 72
	tagTable      = 77
	tagEquation   = 88
)

// Control IDs, four characters read as a little-endian number.
func ctrlID(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

var (
	ctrlTable    = ctrlID("tbl ")
	ctrlObject   = ctrlID("gso ") // a picture, a shape or a text box
	ctrlEquation = ctrlID("eqed")
	ctrlHeader   = ctrlID("head")
	ctrlFooter   = ctrlID("foot")
)

// Paragraph break kinds in a paragraph header.
const (
	breakSection = 0x01
	breakPage    = 0x04
)

// readHWP5 reads the compound file c, of size bytes, which has a FileHeader.
func (d *hwpDoc) readHWP5(c *cfbFile, size int) error {
	header, ok := c.find("FileHeader")
	if !ok {
		return errOtherOffice
	}
	fh, err := c.stream(header, 4096)
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(fh, []byte("HWP Document File")) {
		return errOtherOffice
	}
	if len(fh) < 40 {
		return errDamaged
	}
	props := binary.LittleEndian.Uint32(fh[36:])
	switch {
	case props&(hwpPassword|hwpCertCrypt) != 0:
		return errPassword
	case props&(hwpDistribution|hwpDRM|hwpCertDRM) != 0:
		return errDistribution
	}
	body, ok := c.find("BodyText")
	if !ok {
		if _, view := c.find("ViewText"); view {
			return errDistribution
		}
		return errDamaged
	}
	type section struct {
		n     int
		entry int
	}
	var sections []section
	for _, i := range c.children(body) {
		if n, err := strconv.Atoi(strings.TrimPrefix(c.dir[i].name, "Section")); err == nil && strings.HasPrefix(c.dir[i].name, "Section") {
			sections = append(sections, section{n, i})
		}
	}
	if len(sections) == 0 {
		return errDamaged
	}
	slices.SortFunc(sections, func(a, b section) int { return a.n - b.n })
	budget := &limitedInflate{left: hwpMaxInflated}
	for _, s := range sections {
		raw, err := c.stream(s.entry, size)
		if err != nil {
			return err
		}
		var r io.Reader = bytes.NewReader(raw)
		if props&hwpCompressed != 0 {
			r = flate.NewReader(r)
		}
		budget.r = r
		d.section()
		if err := d.hwp5Section(bufio.NewReader(budget)); err != nil {
			return err
		}
	}
	return nil
}

// limitedInflate fails, rather than ends, past its budget: a stream cut
// short would read as a shorter document.
type limitedInflate struct {
	r    io.Reader
	left int64
}

func (l *limitedInflate) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, errDamaged
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	return n, err
}

// hwp5Section writes the paragraphs of one section's records. A record's
// level says what it is inside: a paragraph at level L holds its text and
// controls at L+1, a control its lists and their paragraphs further down.
// A record at level L ends every open paragraph and control at L or deeper.
func (d *hwpDoc) hwp5Section(r *bufio.Reader) error {
	para := &hwpPara{}
	frames := &hwpFrames{para: para}
	var paras []*hwp5Paragraph
	// closeTo ends the paragraphs and controls at level or deeper, the
	// deepest first.
	closeTo := func(level int) {
		for {
			f := frames.top()
			var p *hwp5Paragraph
			if len(paras) > 0 {
				p = paras[len(paras)-1]
			}
			switch {
			case f != nil && f.level >= level && (p == nil || f.level > p.level):
				frames.pop()
				if f.object && p != nil {
					p.objects = append(p.objects, f.script)
				}
			case p != nil && p.level >= level:
				paras = paras[:len(paras)-1]
				if p.level == 0 {
					para.text.WriteString(p.String())
				} else {
					frames.add(p.String())
				}
			default:
				return
			}
		}
	}
	for {
		tag, level, size, err := recordHeader(r)
		if err == io.EOF {
			break
		}
		if err != nil {
			return errDamaged
		}
		closeTo(level)
		var want uint32
		switch tag {
		case tagParaHeader, tagListHeader:
			want = 12
		case tagParaText, tagLineSeg:
			want = hwpMaxRecord
		case tagCtrlHeader:
			want = 4
		case tagEquation:
			want = 1 << 16
		}
		data, err := recordBody(r, size, want)
		if err != nil {
			return errDamaged
		}
		switch tag {
		case tagParaHeader:
			if level == 0 {
				d.paragraph(para)
				para = &hwpPara{}
				frames = &hwpFrames{para: para}
				if len(data) >= 12 && data[11]&(breakPage|breakSection) != 0 {
					para.pageBreak = true
				}
			}
			paras = append(paras, &hwp5Paragraph{level: level})
		case tagParaText:
			if len(paras) > 0 && paras[len(paras)-1].level == level-1 {
				paras[len(paras)-1].text = hwp5Text(data)
			}
		case tagLineSeg:
			// Nine numbers per line: its place in the text, where it sits on the
			// page, …, its flags.
			if level == 1 && len(data) >= 36 {
				last := (len(data)/36 - 1) * 36
				para.layout = true
				para.firstVert = int32(binary.LittleEndian.Uint32(data[4:]))
				para.flags = binary.LittleEndian.Uint32(data[32:])
				para.lastVert = int32(binary.LittleEndian.Uint32(data[last+4:]))
			}
		case tagCtrlHeader:
			f := &hwpFrame{level: level}
			if len(data) >= 4 {
				switch binary.LittleEndian.Uint32(data) {
				case ctrlTable:
					f.table, f.object = true, true
				case ctrlObject, ctrlEquation:
					f.object = true
				case ctrlHeader, ctrlFooter:
					f.skip = true
				}
			}
			frames.push(f)
		case tagTable:
			if f := frames.top(); f != nil && f.table && level == f.level+1 {
				f.cells = true
			}
		case tagListHeader:
			// A cell: the list's paragraph count and properties, then its column
			// and its row.
			if f := frames.top(); f != nil && f.table && f.cells && level == f.level+1 && len(data) >= 12 {
				f.startCell(int(binary.LittleEndian.Uint16(data[10:])))
			}
		case tagEquation:
			// Its properties, then the script's length and the script.
			if f := frames.top(); f != nil && f.object && level == f.level+1 && len(data) >= 6 {
				n := int(binary.LittleEndian.Uint16(data[4:]))
				script := data[6:]
				if len(script) > 2*n {
					script = script[:2*n]
				}
				f.script = " " + strings.TrimSpace(hwp5Text(script)) + " "
			}
		}
	}
	closeTo(0)
	d.paragraph(para)
	return nil
}

// hwp5Paragraph is an open paragraph: its text, with objectMark where a
// table, a picture or an equation sits, and what each of those reads as in
// the line (an equation its script; a table nothing, its rows follow).
type hwp5Paragraph struct {
	level   int
	text    string
	objects []string
}

// objectMark stands for an object in a paragraph's text.
const objectMark = '\uFFFC'

func (p *hwp5Paragraph) String() string {
	if !strings.ContainsRune(p.text, objectMark) {
		return p.text
	}
	var b strings.Builder
	n := 0
	for _, r := range p.text {
		if r != objectMark {
			b.WriteRune(r)
			continue
		}
		if n < len(p.objects) {
			b.WriteString(p.objects[n])
		}
		n++
	}
	return b.String()
}

// recordHeader reads a record's tag, level and size. A size of 0xFFF means
// the size follows in four more bytes.
func recordHeader(r *bufio.Reader) (tag, level int, size uint32, err error) {
	var b [4]byte
	if _, err = io.ReadFull(r, b[:]); err != nil {
		if err == io.ErrUnexpectedEOF {
			err = errDamaged
		}
		return
	}
	h := binary.LittleEndian.Uint32(b[:])
	tag, level, size = int(h&0x3FF), int(h>>10&0x3FF), h>>20
	if size == 0xFFF {
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return 0, 0, 0, errDamaged
		}
		size = binary.LittleEndian.Uint32(b[:])
	}
	return
}

// recordBody reads the first want bytes of a record of size bytes and skips
// the rest. A record kept whole may not be larger than want.
func recordBody(r *bufio.Reader, size, want uint32) ([]byte, error) {
	if want == hwpMaxRecord && size > want {
		return nil, errDamaged
	}
	keep := min(size, want)
	data := make([]byte, keep)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	if _, err := r.Discard(int(size - keep)); err != nil {
		return nil, err
	}
	return data, nil
}

// hwp5Text is the text of a paragraph's PARA_TEXT record: UTF-16 with the
// control characters below 32 among it. A control takes one code unit
// (a line break, a hyphen, a fixed space) or eight (a tab, a table, a
// field, a footnote: their content is in records of their own). A table,
// picture or equation leaves objectMark in its place.
func hwp5Text(data []byte) string {
	units := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); {
		c := binary.LittleEndian.Uint16(data[i:])
		if c >= 32 {
			units = append(units, c)
			i += 2
			continue
		}
		switch c {
		case 0, 13, 25, 26, 27, 28, 29:
			i += 2
		case 10:
			units = append(units, '\n')
			i += 2
		case 24:
			units = append(units, '-')
			i += 2
		case 30, 31:
			units = append(units, ' ')
			i += 2
		case 9:
			units = append(units, '\t')
			i += 16
		case 11:
			units = append(units, objectMark)
			i += 16
		default:
			i += 16
		}
	}
	return strings.Map(func(r rune) rune {
		if isPrivateUse(r) {
			return -1
		}
		return r
	}, string(utf16.Decode(units)))
}

// cfbFile is an OLE compound file (MS-CFB) held in memory.
type cfbFile struct {
	data    []byte
	shift   uint
	sectors uint32
	fat     []uint32
	miniFat []uint32
	mini    []byte
	cutoff  uint64
	dir     []cfbEntry
}

type cfbEntry struct {
	name               string
	kind               byte // 1 storage, 2 stream, 5 root
	left, right, child uint32
	start              uint32
	size               uint64
}

const (
	cfbEndOfChain = 0xFFFFFFFE
	cfbNoStream   = 0xFFFFFFFF
	// cfbMaxEntries bounds the directory: an HWP document has a few dozen.
	cfbMaxEntries = 1 << 16
)

var errCFB = errors.New("damaged compound file")

func openCFB(data []byte) (*cfbFile, error) {
	if len(data) < 512 || !bytes.HasPrefix(data, oleMagic) {
		return nil, errCFB
	}
	le := binary.LittleEndian
	c := &cfbFile{data: data, shift: uint(le.Uint16(data[30:]))}
	if (c.shift != 9 && c.shift != 12) || le.Uint16(data[32:]) != 6 {
		return nil, errCFB
	}
	size := 1 << c.shift
	c.sectors = uint32((len(data) - 1) / size) // the header takes the first sector's place
	numFAT := le.Uint32(data[44:])
	if numFAT > c.sectors {
		return nil, errCFB
	}
	c.cutoff = uint64(le.Uint32(data[56:]))
	// Where the allocation table is: 109 sectors in the header, the rest in a
	// chain of DIFAT sectors.
	var fatSectors []uint32
	for i := 0; i < 109 && uint32(len(fatSectors)) < numFAT; i++ {
		fatSectors = append(fatSectors, le.Uint32(data[76+4*i:]))
	}
	next := le.Uint32(data[68:])
	for seen := uint32(0); uint32(len(fatSectors)) < numFAT; seen++ {
		if seen > c.sectors {
			return nil, errCFB
		}
		s, ok := c.sector(next)
		if !ok {
			return nil, errCFB
		}
		for i := 0; i+4 < len(s) && uint32(len(fatSectors)) < numFAT; i += 4 {
			fatSectors = append(fatSectors, le.Uint32(s[i:]))
		}
		next = le.Uint32(s[len(s)-4:])
	}
	for _, n := range fatSectors {
		s, ok := c.sector(n)
		if !ok {
			return nil, errCFB
		}
		for i := 0; i+4 <= len(s); i += 4 {
			c.fat = append(c.fat, le.Uint32(s[i:]))
		}
	}
	dir, err := c.chainBytes(le.Uint32(data[48:]), c.fat, c.sector, -1)
	if err != nil {
		return nil, err
	}
	for i := 0; i+128 <= len(dir) && len(c.dir) < cfbMaxEntries; i += 128 {
		e := dir[i : i+128]
		n := int(le.Uint16(e[64:]))
		if n > 64 {
			n = 64
		}
		units := make([]uint16, 0, n/2)
		for j := 0; j+1 < n; j += 2 {
			if u := le.Uint16(e[j:]); u != 0 {
				units = append(units, u)
			}
		}
		entry := cfbEntry{name: string(utf16.Decode(units)), kind: e[66], left: le.Uint32(e[68:]), right: le.Uint32(e[72:]),
			child: le.Uint32(e[76:]), start: le.Uint32(e[116:]), size: le.Uint64(e[120:])}
		if c.shift == 9 {
			entry.size &= 0xFFFFFFFF // version 3 files may leave garbage in the high half
		}
		c.dir = append(c.dir, entry)
	}
	if len(c.dir) == 0 || c.dir[0].kind != 5 {
		return nil, errCFB
	}
	// Small streams live in the mini stream, in 64-byte sectors of their own.
	if root := c.dir[0]; root.size > 0 {
		if c.mini, err = c.chainBytes(root.start, c.fat, c.sector, int64(root.size)); err != nil {
			return nil, err
		}
	}
	miniFat, err := c.chainBytes(le.Uint32(data[60:]), c.fat, c.sector, -1)
	if err != nil {
		return nil, err
	}
	for i := 0; i+4 <= len(miniFat); i += 4 {
		c.miniFat = append(c.miniFat, le.Uint32(miniFat[i:]))
	}
	return c, nil
}

// sector is the content of a regular sector.
func (c *cfbFile) sector(n uint32) ([]byte, bool) {
	if n >= c.sectors {
		return nil, false
	}
	size := 1 << c.shift
	off := (int(n) + 1) * size
	return c.data[off:min(off+size, len(c.data))], true
}

// miniSector is the content of a sector of the mini stream.
func (c *cfbFile) miniSector(n uint32) ([]byte, bool) {
	off := int(n) * 64
	if off >= len(c.mini) {
		return nil, false
	}
	return c.mini[off:min(off+64, len(c.mini))], true
}

// chainBytes reads the chain of sectors that starts at start, up to size
// bytes (all of it when size is negative). A chain that loops, leaves the
// file or ends early is damage.
func (c *cfbFile) chainBytes(start uint32, table []uint32, sector func(uint32) ([]byte, bool), size int64) ([]byte, error) {
	var out []byte
	if size >= 0 {
		if size > int64(len(c.data)) {
			return nil, errCFB
		}
		out = make([]byte, 0, size)
	}
	seen := make(map[uint32]bool)
	for n := start; n != cfbEndOfChain && n != cfbNoStream; {
		if size >= 0 && int64(len(out)) >= size {
			break
		}
		if seen[n] || int(n) >= len(table) {
			return nil, errCFB
		}
		seen[n] = true
		s, ok := sector(n)
		if !ok {
			return nil, errCFB
		}
		out = append(out, s...)
		n = table[n]
	}
	if size >= 0 {
		if int64(len(out)) < size {
			return nil, errCFB
		}
		out = out[:size]
	}
	return out, nil
}

// stream reads a stream of at most limit bytes.
func (c *cfbFile) stream(entry, limit int) ([]byte, error) {
	e := c.dir[entry]
	if e.kind != 2 || e.size > uint64(limit) {
		return nil, errCFB
	}
	if e.size < c.cutoff {
		return c.chainBytes(e.start, c.miniFat, c.miniSector, int64(e.size))
	}
	return c.chainBytes(e.start, c.fat, c.sector, int64(e.size))
}

// children lists the entries of a storage: a tree of siblings under its
// child.
func (c *cfbFile) children(storage int) []int {
	var out []int
	seen := make(map[uint32]bool)
	var walk func(n uint32)
	walk = func(n uint32) {
		if n == cfbNoStream || int(n) >= len(c.dir) || seen[n] {
			return
		}
		seen[n] = true
		walk(c.dir[n].left)
		out = append(out, int(n))
		walk(c.dir[n].right)
	}
	walk(c.dir[storage].child)
	return out
}

// find returns the root's entry of that name.
func (c *cfbFile) find(name string) (int, bool) {
	for _, i := range c.children(0) {
		if strings.EqualFold(c.dir[i].name, name) {
			return i, true
		}
	}
	return 0, false
}
