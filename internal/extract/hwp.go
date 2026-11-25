package extract

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf16"
)

// Hangul Word Processor documents, the usual attachment of a Korean contest
// announcement. .hwp (version 5) is a compound file whose BodyText streams
// hold deflated records; .hwpx is a zip of XML. Both parsers run inside the
// extraction worker and take only the text.

const (
	// maxInflated bounds what one compressed part may expand to. The worker's
	// memory ceiling is the backstop; this turns a zip bomb into a clean refusal.
	maxInflated = 64 << 20
	maxSections = 2000

	hwpSignature = "HWP Document File"
	hwpParaText  = 0x10 + 51 // HWPTAG_PARA_TEXT
)

var errEncrypted = errors.New("document is encrypted")

// readHWP extracts the text of an HWP 5 document.
func readHWP(data []byte, out *textWriter) error {
	c, err := openCFB(data)
	if err != nil {
		return err
	}
	header, ok, err := c.stream("FileHeader", 256)
	if err != nil || !ok || len(header) < 40 || !strings.HasPrefix(string(header), hwpSignature) {
		return errCFB
	}
	flags := le32(header[36:])
	compressed, encrypted, distributed := flags&1 != 0, flags&2 != 0, flags&4 != 0
	// A password-protected document cannot be read; a "distribution" document
	// keeps its body scrambled in another storage and is not supported.
	if encrypted || distributed {
		return errEncrypted
	}
	found := false
	for n := range maxSections {
		section, ok, err := c.stream(fmt.Sprintf("BodyText/Section%d", n), maxInflated)
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		found = true
		if compressed {
			// Raw deflate, without the zlib header.
			inflated, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(section)), maxInflated+1))
			if err != nil && len(inflated) == 0 {
				return errCFB
			}
			if len(inflated) > maxInflated {
				return errTooMuchText
			}
			section = inflated
		}
		hwpRecords(section, out)
	}
	if !found {
		return errCFB
	}
	return nil
}

// hwpRecords walks the records of a section and writes the text of every
// paragraph, including paragraphs inside tables and text boxes, in file order.
func hwpRecords(section []byte, out *textWriter) {
	for len(section) >= 4 {
		header := le32(section)
		tag, size := header&0x3FF, int(header>>20)
		section = section[4:]
		if size == 0xFFF {
			if len(section) < 4 {
				return
			}
			size = int(le32(section))
			section = section[4:]
		}
		if size < 0 || size > len(section) {
			return
		}
		if tag == hwpParaText {
			hwpParagraph(section[:size], out)
			out.newline()
		}
		section = section[size:]
	}
}

// hwpParagraph writes one paragraph's characters. Codes below 32 are controls:
// some are a single unit, the others stand for an object (a table, a field, a
// tab) and take eight units, the code itself included.
func hwpParagraph(text []byte, out *textWriter) {
	units := make([]uint16, 0, len(text)/2)
	for i := 0; i+1 < len(text); i += 2 {
		u := binary.LittleEndian.Uint16(text[i:])
		switch {
		case u >= 32:
			units = append(units, u)
		case u == 10 || u == 13:
			units = append(units, '\n')
		case u == 30 || u == 31:
			units = append(units, ' ')
		case u == 24:
			units = append(units, '-')
		case u == 0 || (u >= 25 && u <= 29):
			// single-unit controls with nothing to show
		default:
			if u == 9 {
				units = append(units, '\t')
			}
			i += 14 // seven more units belong to this control
		}
	}
	out.show(string(utf16.Decode(units)))
}

// readHWPX extracts the text of an HWPX document: the <t> elements of
// Contents/section*.xml, one line per paragraph.
func readHWPX(data []byte, out *textWriter) error {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return errCFB
	}
	type section struct {
		number int
		file   *zip.File
	}
	var sections []section
	for i, f := range archive.File {
		if i >= 10_000 {
			break
		}
		var n int
		if _, err := fmt.Sscanf(strings.ToLower(f.Name), "contents/section%d.xml", &n); err == nil && len(sections) < maxSections {
			sections = append(sections, section{n, f})
		}
	}
	if len(sections) == 0 {
		// A zip that is something else: a .docx, an archive of files.
		return errCFB
	}
	sort.Slice(sections, func(i, j int) bool { return sections[i].number < sections[j].number })
	budget := int64(maxInflated)
	for _, s := range sections {
		rc, err := s.file.Open()
		if err != nil {
			return errCFB
		}
		counted := &countingReader{r: io.LimitReader(rc, budget+1)}
		err = hwpxSection(counted, out)
		rc.Close()
		budget -= counted.n
		if budget < 0 {
			return errTooMuchText
		}
		if err != nil {
			return errCFB
		}
	}
	return nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func hwpxSection(r io.Reader, out *textWriter) error {
	dec := xml.NewDecoder(r)
	inText := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inText++
			case "lineBreak":
				out.newline()
			case "tab":
				out.show("\t")
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText--
			case "p":
				out.newline()
			}
		case xml.CharData:
			if inText > 0 {
				out.show(string(t))
			}
		}
	}
}
