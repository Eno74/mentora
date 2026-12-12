// Package transcript reads class transcripts (already transcribed text: txt,
// srt or vtt), takes out the stretches where students are named (roll call),
// cuts the rest into paragraphs and places each paragraph on a page of the
// lecture's slides.
//
// Everything here is plain computation on text; nothing is stored or sent
// anywhere. The service decides what to keep (only the filtered paragraphs)
// and which paragraphs a model has to look at (those Match leaves pending).
package transcript

import (
	"bufio"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Format is the kind of file a transcript came in.
type Format string

const (
	SRT Format = "srt"
	VTT Format = "vtt"
	TXT Format = "txt" // no times
)

// NoTime is the time of a segment or paragraph of a transcript without times.
const NoTime = -1

// Bounds of one transcript. A class of ten hours has some 300,000 characters
// of speech; these leave room for many times that, and keep what one upload
// holds in memory to some tens of megabytes.
const (
	MaxSegments = 500_000   // cues or lines kept
	MaxChars    = 3_000_000 // characters of text kept
)

// detectLines is how many lines are read for a cue time line before a file
// without one is taken for text.
const detectLines = 1000

var (
	// ErrNotUTF8: the file is not UTF-8 text.
	ErrNotUTF8 = errors.New("transcript: not UTF-8")
	// ErrEmpty: the file holds no transcript text.
	ErrEmpty = errors.New("transcript: no text")
	// ErrTooLong: the file has more than MaxSegments cues or lines, or more
	// than MaxChars characters of text.
	ErrTooLong = errors.New("transcript: too long")
)

// Segment is one cue of a subtitle file or one line of a text file.
type Segment struct {
	Start, End int64 // milliseconds from the start of the recording; NoTime without times
	Text       string
	// Break: a blank line comes before this line of a text file, so it starts
	// a paragraph of its own.
	Break bool
}

var (
	// 00:01:02,345 --> 00:01:05,000 (srt) or 01:02.345 --> 01:05.000 (vtt),
	// with vtt cue settings after it.
	timeLine = regexp.MustCompile(`^\s*((?:\d+:)?\d{1,2}:\d{2}(?:[.,]\d{1,3})?)\s*-->\s*((?:\d+:)?\d{1,2}:\d{2}(?:[.,]\d{1,3})?)`)
	// Markup inside cues: <i>, <v Speaker>, <c.red>, <00:00:01.000>, {\an8}.
	// A <v> tag names the speaker; it goes with the rest of the tag.
	cueMarkup = regexp.MustCompile(`<[^>\n]*>|\{\\[^}\n]*\}`)
	entities  = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&nbsp;", " ", "&lrm;", "", "&rlm;", "")
)

// Parse reads a transcript line by line; only what it keeps stays in memory.
// The format is taken from the content: a WEBVTT header is vtt, a cue time
// line within the first detectLines lines is srt, anything else is text with
// one segment per line. An error reading r is returned as it is.
func Parse(r io.Reader) (Format, []Segment, error) {
	in := bufio.NewReaderSize(r, 64<<10)
	p := &parser{}
	var head []string // lines read while the format is not known yet
	first := true
	for {
		raw, err := in.ReadString('\n')
		if raw != "" {
			if first {
				raw = strings.TrimPrefix(raw, "\xEF\xBB\xBF")
			}
			// A line break never falls inside a UTF-8 sequence: the file is
			// valid exactly when each line is.
			if !utf8.ValidString(raw) {
				return "", nil, ErrNotUTF8
			}
			raw = strings.TrimSuffix(strings.TrimSuffix(raw, "\n"), "\r")
			for line := range strings.SplitSeq(raw, "\r") { // old Mac line ends
				switch {
				case p.format != "":
					p.line(line)
				case first && strings.HasPrefix(line, "WEBVTT"):
					p.format = VTT
					p.line(line)
				case timeLine.MatchString(line):
					p.start(SRT, head)
					p.line(line)
				default:
					head = append(head, line)
					if len(head) >= detectLines {
						p.start(TXT, head)
					}
				}
				first = false
				if p.err != nil {
					return "", nil, p.err
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, err
		}
	}
	if p.format == "" {
		p.start(TXT, head)
	}
	p.end()
	if p.err != nil {
		return "", nil, p.err
	}
	if len(p.out) == 0 {
		return "", nil, ErrEmpty
	}
	return p.format, p.out, nil
}

// parser takes the lines of a transcript one at a time.
type parser struct {
	format Format
	out    []Segment
	chars  int
	err    error
	blank  bool     // text: a blank line came since the last line kept
	block  []string // cues: the lines of the block being read
}

// start sets the format and reads the lines held back until it was known.
func (p *parser) start(format Format, head []string) {
	p.format = format
	for _, line := range head {
		p.line(line)
	}
}

func (p *parser) line(line string) {
	if p.err != nil {
		return
	}
	if p.format == TXT {
		line = clean(line)
		if line == "" {
			p.blank = true
			return
		}
		p.add(Segment{Start: NoTime, End: NoTime, Text: line, Break: p.blank && len(p.out) > 0})
		p.blank = false
		return
	}
	if strings.TrimSpace(line) == "" {
		p.cue()
		return
	}
	p.block = append(p.block, line)
}

// end reads the last block of a subtitle file.
func (p *parser) end() {
	if p.err == nil && p.format != TXT {
		p.cue()
	}
}

// add keeps a segment; for cues, folding in the repetition of automatic
// captions.
func (p *parser) add(s Segment) {
	n := len(p.out)
	if p.format == TXT {
		p.out = append(p.out, s)
	} else {
		p.out = appendCue(p.out, s)
	}
	if len(p.out) > n {
		p.chars += utf8.RuneCountInString(p.out[n].Text)
	}
	if len(p.out) > MaxSegments || p.chars > MaxChars {
		p.err = ErrTooLong
	}
}

// cue reads the block of an srt or vtt file just ended: a time line and the
// cue's text after it. Blocks without a time line (the vtt header, NOTE,
// STYLE and REGION blocks, stray text) are left out.
func (p *parser) cue() {
	block := p.block
	p.block = p.block[:0]
	if len(block) == 0 {
		return
	}
	if p.format == VTT {
		first := strings.TrimSpace(block[0])
		if strings.HasPrefix(first, "NOTE") || first == "STYLE" || first == "REGION" || strings.HasPrefix(first, "WEBVTT") {
			return
		}
	}
	at := -1
	for j, line := range block {
		if timeLine.MatchString(line) {
			at = j
			break
		}
	}
	// Only an id (srt number, vtt identifier) may come before the time line.
	if at < 0 || at > 1 {
		return
	}
	m := timeLine.FindStringSubmatch(block[at])
	from, ok1 := clock(m[1])
	to, ok2 := clock(m[2])
	if !ok1 || !ok2 {
		return
	}
	parts := make([]string, 0, len(block)-at-1)
	for _, line := range block[at+1:] {
		if line = clean(cueMarkup.ReplaceAllString(line, "")); line != "" {
			parts = append(parts, line)
		}
	}
	text := strings.Join(parts, " ")
	if text == "" {
		return
	}
	if to < from {
		to = from
	}
	p.add(Segment{Start: from, End: to, Text: text})
}

// appendCue adds a cue, folding in the repetition of automatic captions,
// where each cue repeats the line before it and adds a few words.
func appendCue(out []Segment, cue Segment) []Segment {
	if n := len(out); n > 0 {
		prev := &out[n-1]
		if cue.Text == prev.Text {
			prev.End = max(prev.End, cue.End)
			return out
		}
		if rest, ok := strings.CutPrefix(cue.Text, prev.Text+" "); ok && cue.Start <= prev.End+1000 {
			cue.Text = rest
		}
	}
	return append(out, cue)
}

// clock reads 01:02:03,456, 01:02:03.456 or 02:03.456 as milliseconds.
func clock(s string) (int64, bool) {
	s = strings.ReplaceAll(s, ",", ".")
	whole, frac, _ := strings.Cut(s, ".")
	fields := strings.Split(whole, ":")
	var ms int64
	for _, f := range fields {
		n, err := strconv.ParseInt(f, 10, 64)
		if err != nil || n < 0 {
			return 0, false
		}
		ms = ms*60 + n
	}
	ms *= 1000
	if frac != "" {
		for len(frac) < 3 {
			frac += "0"
		}
		n, err := strconv.ParseInt(frac[:3], 10, 64)
		if err != nil {
			return 0, false
		}
		ms += n
	}
	return ms, true
}

// clean drops control characters and character references and collapses
// spaces.
func clean(s string) string {
	s = entities.Replace(s)
	s = strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f || r == utf8.RuneError || (r >= 0x200b && r <= 0x200f) || r == 0xfeff {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
