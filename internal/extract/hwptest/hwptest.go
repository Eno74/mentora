// Package hwptest builds small HWP and HWPX documents for tests, so no binary
// fixture has to be checked in.
package hwptest

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"unicode/utf16"
)

const (
	sectorSize    = 512
	miniSize      = 64
	miniCutoff    = 4096
	endOfChain    = 0xFFFFFFFE
	fatSector     = 0xFFFFFFFD
	free          = 0xFFFFFFFF
	paraHeaderTag = 0x10 + 50
	paraTextTag   = 0x10 + 51
)

// Flags of the HWP file header.
const (
	Compressed  = 1
	Encrypted   = 2
	Distributed = 4
)

// HWP returns an HWP 5 document, compressed as Hangul writes it, with one
// paragraph per argument.
func HWP(paragraphs ...string) []byte {
	units := make([][]uint16, len(paragraphs))
	for i, p := range paragraphs {
		units[i] = utf16.Encode([]rune(p))
	}
	return HWPRaw(Compressed, units...)
}

// HWPRaw returns an HWP 5 document with the given header flags whose
// paragraphs hold exactly these UTF-16 units, control codes included.
func HWPRaw(flags uint32, paragraphs ...[]uint16) []byte {
	var body bytes.Buffer
	record := func(tag uint32, payload []byte) {
		if len(payload) < 0xFFF {
			_ = binary.Write(&body, binary.LittleEndian, tag|uint32(len(payload))<<20)
		} else {
			_ = binary.Write(&body, binary.LittleEndian, tag|0xFFF<<20)
			_ = binary.Write(&body, binary.LittleEndian, uint32(len(payload)))
		}
		body.Write(payload)
	}
	for _, p := range paragraphs {
		record(paraHeaderTag, make([]byte, 22))
		text := make([]byte, 0, 2*len(p)+2)
		for _, u := range append(append([]uint16(nil), p...), 13) { // 13 ends the paragraph
			text = binary.LittleEndian.AppendUint16(text, u)
		}
		record(paraTextTag, text)
	}
	section := body.Bytes()
	if flags&Compressed != 0 {
		var packed bytes.Buffer
		w, _ := flate.NewWriter(&packed, flate.DefaultCompression)
		_, _ = w.Write(section)
		_ = w.Close()
		section = packed.Bytes()
	}
	header := make([]byte, 256)
	copy(header, "HWP Document File")
	binary.LittleEndian.PutUint32(header[32:], 0x05000300)
	binary.LittleEndian.PutUint32(header[36:], flags)
	return Compound(map[string][]byte{"FileHeader": header, "BodyText/Section0": section})
}

// Compound returns a compound file (the container format of .hwp) holding a
// stream "FileHeader" and a storage "BodyText" with a stream "Section0", from
// the entries of the same names in streams. Missing entries are left out.
func Compound(streams map[string][]byte) []byte {
	type entry struct {
		name               string
		kind               byte
		left, right, child uint32
		data               []byte
	}
	entries := []entry{{name: "Root Entry", kind: 5, left: free, right: free, child: free}}
	header, hasHeader := streams["FileHeader"]
	section, hasSection := streams["BodyText/Section0"]
	if hasSection {
		entries[0].child = 1
		body := entry{name: "BodyText", kind: 1, left: free, right: free, child: uint32(len(entries) + 1)}
		if hasHeader {
			body.right = uint32(len(entries) + 2)
		}
		entries = append(entries, body, entry{name: "Section0", kind: 2, left: free, right: free, child: free, data: section})
	}
	if hasHeader {
		if !hasSection {
			entries[0].child = uint32(len(entries))
		}
		entries = append(entries, entry{name: "FileHeader", kind: 2, left: free, right: free, child: free, data: header})
	}

	// Sectors, in file order: directory, mini allocation table, mini stream,
	// large streams, allocation table.
	var sectors [][]byte
	var fat []uint32
	chain := func(data []byte) uint32 {
		if len(data) == 0 {
			return endOfChain
		}
		first := uint32(len(sectors))
		for off := 0; off < len(data); off += sectorSize {
			s := make([]byte, sectorSize)
			copy(s, data[off:])
			sectors = append(sectors, s)
			fat = append(fat, uint32(len(sectors)))
		}
		fat[len(fat)-1] = endOfChain
		return first
	}
	var mini []byte
	var miniFAT []uint32
	starts := make([]uint32, len(entries))
	for i, e := range entries {
		if e.kind != 2 || len(e.data) >= miniCutoff {
			continue
		}
		starts[i] = uint32(len(miniFAT))
		for off := 0; off < len(e.data); off += miniSize {
			s := make([]byte, miniSize)
			copy(s, e.data[off:])
			mini = append(mini, s...)
			miniFAT = append(miniFAT, uint32(len(miniFAT)+1))
		}
		miniFAT[len(miniFAT)-1] = endOfChain
	}
	dirSector := chain(make([]byte, 128*((len(entries)+3)/4*4))) // filled in below
	miniFATBytes := make([]byte, 0, 4*len(miniFAT))
	for _, v := range miniFAT {
		miniFATBytes = binary.LittleEndian.AppendUint32(miniFATBytes, v)
	}
	for len(miniFATBytes)%sectorSize != 0 {
		miniFATBytes = binary.LittleEndian.AppendUint32(miniFATBytes, free)
	}
	miniFATSector := chain(miniFATBytes)
	miniStreamSector := chain(mini)
	for i, e := range entries {
		if e.kind == 2 && len(e.data) >= miniCutoff {
			starts[i] = chain(e.data)
		}
	}
	starts[0] = miniStreamSector

	dir := make([]byte, 0, 128*len(entries))
	for i, e := range entries {
		rec := make([]byte, 128)
		name := utf16.Encode([]rune(e.name))
		for j, u := range name {
			binary.LittleEndian.PutUint16(rec[2*j:], u)
		}
		binary.LittleEndian.PutUint16(rec[0x40:], uint16(2*len(name)+2))
		rec[0x42] = e.kind
		rec[0x43] = 1
		binary.LittleEndian.PutUint32(rec[0x44:], e.left)
		binary.LittleEndian.PutUint32(rec[0x48:], e.right)
		binary.LittleEndian.PutUint32(rec[0x4C:], e.child)
		binary.LittleEndian.PutUint32(rec[0x74:], starts[i])
		size := uint64(len(e.data))
		if i == 0 {
			size = uint64(len(mini))
		}
		binary.LittleEndian.PutUint64(rec[0x78:], size)
		dir = append(dir, rec...)
	}
	for n := dirSector; ; n = fat[n] {
		copy(sectors[n], dir)
		if len(dir) <= sectorSize || fat[n] == endOfChain {
			break
		}
		dir = dir[sectorSize:]
	}

	// The allocation table covers every sector, its own included.
	fatSectors := 1
	for (len(sectors)+fatSectors+127)/128 > fatSectors {
		fatSectors++
	}
	firstFAT := uint32(len(sectors))
	for range fatSectors {
		fat = append(fat, fatSector)
	}
	table := make([]byte, 0, fatSectors*sectorSize)
	for _, v := range fat {
		table = binary.LittleEndian.AppendUint32(table, v)
	}
	for len(table) < fatSectors*sectorSize {
		table = binary.LittleEndian.AppendUint32(table, free)
	}

	head := make([]byte, sectorSize)
	copy(head, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	binary.LittleEndian.PutUint16(head[0x18:], 0x3E)
	binary.LittleEndian.PutUint16(head[0x1A:], 3)
	binary.LittleEndian.PutUint16(head[0x1C:], 0xFFFE)
	binary.LittleEndian.PutUint16(head[0x1E:], 9)
	binary.LittleEndian.PutUint16(head[0x20:], 6)
	binary.LittleEndian.PutUint32(head[0x2C:], uint32(fatSectors))
	binary.LittleEndian.PutUint32(head[0x30:], dirSector)
	binary.LittleEndian.PutUint32(head[0x38:], miniCutoff)
	binary.LittleEndian.PutUint32(head[0x3C:], miniFATSector)
	binary.LittleEndian.PutUint32(head[0x40:], uint32(len(miniFATBytes)/sectorSize))
	binary.LittleEndian.PutUint32(head[0x44:], endOfChain)
	for i := range 109 {
		v := uint32(free)
		if i < fatSectors {
			v = firstFAT + uint32(i)
		}
		binary.LittleEndian.PutUint32(head[0x4C+4*i:], v)
	}
	out := bytes.NewBuffer(head)
	for _, s := range sectors {
		out.Write(s)
	}
	out.Write(table)
	return out.Bytes()
}

// HWPX returns an HWPX document with one paragraph per argument.
func HWPX(paragraphs ...string) []byte {
	var section bytes.Buffer
	section.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><hs:sec xmlns:hs="http://www.hancom.co.kr/hwpml/2011/section" xmlns:hp="http://www.hancom.co.kr/hwpml/2011/paragraph">`)
	for i, p := range paragraphs {
		fmt.Fprintf(&section, `<hp:p id="%d"><hp:run charPrIDRef="0"><hp:t>`, i)
		_ = xml.EscapeText(&section, []byte(p))
		section.WriteString(`</hp:t></hp:run></hp:p>`)
	}
	section.WriteString(`</hs:sec>`)
	return Zip(map[string]string{
		"mimetype":              "application/hwp+zip",
		"Contents/header.xml":   `<?xml version="1.0"?><hh:head xmlns:hh="http://www.hancom.co.kr/hwpml/2011/head"/>`,
		"Contents/section0.xml": section.String(),
	})
}

// Zip returns a zip archive with the given files.
func Zip(files map[string]string) []byte {
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for name, content := range files {
		f, _ := w.Create(name)
		_, _ = f.Write([]byte(content))
	}
	_ = w.Close()
	return out.Bytes()
}
