package extract

import (
	"encoding/binary"
	"errors"
	"unicode/utf16"
)

// A compound file (the container of .hwp, and of old .doc/.xls) is a small
// file system: sectors chained through an allocation table, and a directory of
// named streams. This reader does what text extraction needs, read named
// streams, and treats every number in the file as hostile: chains are bounded
// by the size of the file, so a loop in the table ends in an error.

var errCFB = errors.New("not a readable compound file")

var cfbMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

const (
	cfbEndOfChain = 0xFFFFFFFE
	cfbFree       = 0xFFFFFFFF
	cfbNoStream   = 0xFFFFFFFF
	cfbDirEntry   = 128
)

type cfbEntry struct {
	name               string
	kind               byte // 1 storage, 2 stream, 5 root
	left, right, child uint32
	start              uint32
	size               uint64
}

type cfbFile struct {
	data       []byte
	sectorSize int
	miniSize   int
	miniCutoff uint64
	fat        []uint32
	miniFAT    []uint32
	entries    []cfbEntry
	miniStream []byte
	// streams maps a path such as "BodyText/Section0" to its entry.
	streams map[string]int
}

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// sector returns sector n, or nil when the file does not hold it.
func (c *cfbFile) sector(n uint32) []byte {
	start := (int64(n) + 1) * int64(c.sectorSize)
	end := start + int64(c.sectorSize)
	if start < 0 || end > int64(len(c.data)) {
		return nil
	}
	return c.data[start:end]
}

// chain reads the sectors linked from first through the allocation table, at
// most limit bytes.
func (c *cfbFile) chain(first uint32, limit uint64) ([]byte, error) {
	var out []byte
	steps := 0
	for n := first; n != cfbEndOfChain && uint64(len(out)) < limit; n = c.fat[n] {
		s := c.sector(n)
		// A chain cannot be longer than the file has sectors; more means a loop.
		if s == nil || int(n) >= len(c.fat) || steps > len(c.fat) {
			return nil, errCFB
		}
		out = append(out, s...)
		steps++
	}
	if uint64(len(out)) > limit {
		out = out[:limit]
	}
	return out, nil
}

func openCFB(data []byte) (*cfbFile, error) {
	if len(data) < 512 || string(data[:8]) != string(cfbMagic) {
		return nil, errCFB
	}
	sectorShift, miniShift := binary.LittleEndian.Uint16(data[0x1E:]), binary.LittleEndian.Uint16(data[0x20:])
	if (sectorShift != 9 && sectorShift != 12) || miniShift != 6 {
		return nil, errCFB
	}
	c := &cfbFile{data: data, sectorSize: 1 << sectorShift, miniSize: 1 << miniShift, miniCutoff: uint64(le32(data[0x38:])), streams: map[string]int{}}
	maxSectors := len(data)/c.sectorSize + 1
	perSector := c.sectorSize / 4

	// The table of table sectors: 109 entries in the header, the rest chained.
	var fatSectors []uint32
	for i := range 109 {
		if n := le32(data[0x4C+4*i:]); n != cfbFree && n != cfbEndOfChain {
			fatSectors = append(fatSectors, n)
		}
	}
	for n, steps := le32(data[0x44:]), 0; n != cfbEndOfChain && n != cfbFree; steps++ {
		s := c.sector(n)
		if s == nil || steps > maxSectors {
			return nil, errCFB
		}
		for i := range perSector - 1 {
			if v := le32(s[4*i:]); v != cfbFree && v != cfbEndOfChain {
				fatSectors = append(fatSectors, v)
			}
		}
		n = le32(s[4*(perSector-1):])
	}
	if len(fatSectors) > maxSectors {
		return nil, errCFB
	}
	for _, n := range fatSectors {
		s := c.sector(n)
		if s == nil {
			return nil, errCFB
		}
		for i := range perSector {
			c.fat = append(c.fat, le32(s[4*i:]))
		}
	}

	dir, err := c.chain(le32(data[0x30:]), uint64(len(data)))
	if err != nil {
		return nil, err
	}
	for off := 0; off+cfbDirEntry <= len(dir); off += cfbDirEntry {
		e := dir[off : off+cfbDirEntry]
		nameLen := int(binary.LittleEndian.Uint16(e[0x40:]))
		if nameLen > 64 || nameLen%2 != 0 {
			nameLen = 0
		}
		units := make([]uint16, 0, 32)
		for i := 0; i+1 < nameLen; i += 2 {
			if u := binary.LittleEndian.Uint16(e[i:]); u != 0 {
				units = append(units, u)
			}
		}
		size := binary.LittleEndian.Uint64(e[0x78:])
		if c.sectorSize == 512 {
			size &= 0xFFFFFFFF // version 3 files leave the high half undefined
		}
		c.entries = append(c.entries, cfbEntry{
			name: string(utf16.Decode(units)), kind: e[0x42],
			left: le32(e[0x44:]), right: le32(e[0x48:]), child: le32(e[0x4C:]),
			start: le32(e[0x74:]), size: size,
		})
	}
	if len(c.entries) == 0 || c.entries[0].kind != 5 {
		return nil, errCFB
	}
	miniFAT, err := c.chain(le32(data[0x3C:]), uint64(len(data)))
	if err != nil && le32(data[0x3C:]) != cfbEndOfChain {
		return nil, err
	}
	for i := 0; i+4 <= len(miniFAT); i += 4 {
		c.miniFAT = append(c.miniFAT, le32(miniFAT[i:]))
	}
	if root := c.entries[0]; root.size > 0 {
		if c.miniStream, err = c.chain(root.start, min(root.size, uint64(len(data)))); err != nil {
			return nil, err
		}
	}
	// Name every stream by its path. Each entry is visited once, so sibling
	// and child links that form a loop cannot keep the walk going.
	seen := make([]bool, len(c.entries))
	var walk func(index uint32, prefix string, depth int)
	walk = func(index uint32, prefix string, depth int) {
		if index == cfbNoStream || int(index) >= len(c.entries) || seen[index] || depth > 64 {
			return
		}
		seen[index] = true
		e := c.entries[index]
		walk(e.left, prefix, depth+1)
		switch e.kind {
		case 1:
			walk(e.child, prefix+e.name+"/", depth+1)
		case 2:
			c.streams[prefix+e.name] = int(index)
		}
		walk(e.right, prefix, depth+1)
	}
	walk(c.entries[0].child, "", 0)
	return c, nil
}

// stream returns the bytes of the stream at path, at most limit of them.
func (c *cfbFile) stream(path string, limit uint64) ([]byte, bool, error) {
	index, ok := c.streams[path]
	if !ok {
		return nil, false, nil
	}
	e := c.entries[index]
	size := min(e.size, limit, uint64(len(c.data)))
	if e.size >= c.miniCutoff {
		data, err := c.chain(e.start, size)
		return data, true, err
	}
	// Small streams live in 64-byte sectors inside the root entry's stream.
	var out []byte
	steps := 0
	for n := e.start; n != cfbEndOfChain && uint64(len(out)) < size; n = c.miniFAT[n] {
		start := int64(n) * int64(c.miniSize)
		if int(n) >= len(c.miniFAT) || start+int64(c.miniSize) > int64(len(c.miniStream)) || steps > len(c.miniFAT) {
			return nil, true, errCFB
		}
		out = append(out, c.miniStream[start:start+int64(c.miniSize)]...)
		steps++
	}
	if uint64(len(out)) > size {
		out = out[:size]
	}
	return out, true, nil
}
