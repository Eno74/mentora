// Package pdftest builds small PDF files for tests, so no binary fixture has to
// be checked in.
package pdftest

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"unicode/utf16"
)

// toUnicode maps every two-byte code of font F2 to the same UTF-16 unit, which
// is how real producers make CJK text extractable.
const toUnicode = `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CMapName /Adobe-Identity-UCS def
/CMapType 2 def
1 begincodespacerange
<0000> <FFFF>
endcodespacerange
1 beginbfrange
<0000> <FFFF> <0000>
endbfrange
endcmap
CMapName currentdict /CMap defineresource pop
end
end`

// Text returns a PDF with one page per argument. Each page shows its lines
// (split at "\n") top to bottom; non-ASCII lines use a Unicode font.
func Text(pages ...string) []byte {
	contents := make([]string, len(pages))
	for i, page := range pages {
		var b strings.Builder
		b.WriteString("BT 72 720 Td\n")
		for _, line := range strings.Split(page, "\n") {
			b.WriteString(Show(line))
			b.WriteString(" 0 -14 Td\n")
		}
		b.WriteString("ET")
		contents[i] = b.String()
	}
	return Raw(contents...)
}

// Show returns the operators that select a font for s and show it.
func Show(s string) string {
	ascii := true
	for _, r := range s {
		if r >= 0x80 {
			ascii = false
		}
	}
	if ascii {
		escaped := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(s)
		return "/F1 12 Tf (" + escaped + ") Tj"
	}
	var hex strings.Builder
	for _, unit := range utf16.Encode([]rune(s)) {
		fmt.Fprintf(&hex, "%04X", unit)
	}
	return "/F2 12 Tf <" + hex.String() + "> Tj"
}

// Scanned returns a PDF of n pages that only draw a rectangle, like pages that
// are pictures of text: there is nothing to extract.
func Scanned(n int) []byte {
	contents := make([]string, n)
	for i := range contents {
		contents[i] = "0.9 g 72 72 468 648 re f"
	}
	return Raw(contents...)
}

// Raw returns a PDF with one page per content stream. The streams may use
// /F1 (Helvetica, WinAnsi) and /F2 (two-byte codes, see toUnicode). Fonts are
// inherited from the page tree root and the streams are Flate-compressed, as
// in files from real producers.
func Raw(contents ...string) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"", // the page tree root, filled in below
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding /Identity-H /DescendantFonts [5 0 R] /ToUnicode 6 0 R >>",
		"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
		stream(toUnicode),
	}
	var kids []string
	for _, content := range contents {
		pageID := len(objects) + 1
		kids = append(kids, fmt.Sprintf("%d 0 R", pageID))
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R >>", pageID+1),
			stream(content))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> >>",
		strings.Join(kids, " "), len(contents))
	return Assemble(objects, "")
}

// Assemble writes objects (numbered from 1) with a cross-reference table and a
// trailer whose root is object 1. trailerExtra is added to the trailer
// dictionary; "%d" in it is replaced by the offset of the table itself.
func Assemble(objects []string, trailerExtra string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects))
	for i, body := range objects {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	if strings.Contains(trailerExtra, "%d") {
		trailerExtra = fmt.Sprintf(trailerExtra, xref)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R %s >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, trailerExtra, xref)
	return out.Bytes()
}

func stream(data string) string {
	var packed bytes.Buffer
	z := zlib.NewWriter(&packed)
	_, _ = z.Write([]byte(data))
	_ = z.Close()
	return fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", packed.Len(), packed.String())
}

// Page is one page of Pages: a content stream, the annotations drawn over it
// (dictionaries such as "<< /Type /Annot /Subtype /Ink … >>") and the image
// objects it may paint with "/Name Do" (see FlateImage and JPEGImage).
type Page struct {
	Content string
	Annots  []string
	Images  map[string]string
}

// Pages returns a PDF of the given pages. Besides /F1 and /F2 (see Raw) the
// content may use /F3, Helvetica-Bold.
func Pages(pages ...Page) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"", // the page tree root, filled in below
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding /Identity-H /DescendantFonts [5 0 R] /ToUnicode 6 0 R >>",
		"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
		stream(toUnicode),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>",
	}
	var kids []string
	for _, p := range pages {
		var images strings.Builder
		for name, object := range p.Images {
			objects = append(objects, object)
			fmt.Fprintf(&images, " /%s %d 0 R", name, len(objects))
		}
		pageID := len(objects) + 1
		kids = append(kids, fmt.Sprintf("%d 0 R", pageID))
		annots := ""
		if len(p.Annots) > 0 {
			annots = " /Annots [" + strings.Join(p.Annots, " ") + "]"
		}
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /Resources << /Font << /F1 3 0 R /F2 4 0 R /F3 7 0 R >> /XObject <<%s >> >>%s >>",
				pageID+1, images.String(), annots),
			stream(p.Content))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 612 792] >>", strings.Join(kids, " "), len(pages))
	return Assemble(objects, "")
}

// FlateImage is an image object of 8-bit RGB samples (width*height*3 bytes),
// Flate-compressed the way PNG pictures end up in a PDF.
func FlateImage(width, height int, rgb []byte) string {
	var packed bytes.Buffer
	z := zlib.NewWriter(&packed)
	_, _ = z.Write(rgb)
	_ = z.Close()
	return fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>\nstream\n%s\nendstream",
		width, height, packed.Len(), packed.String())
}

// JPEGImage is an image object holding a JPEG file as it is.
func JPEGImage(width, height int, jpeg []byte) string {
	return fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n%s\nendstream",
		width, height, len(jpeg), jpeg)
}
