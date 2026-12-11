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
	"bytes"
	"errors"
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

// MaxSegments bounds the cues or lines one transcript may have.
const MaxSegments = 50_000

var (
	// ErrNotUTF8: the file is not UTF-8 text.
	ErrNotUTF8 = errors.New("transcript: not UTF-8")
	// ErrEmpty: the file holds no transcript text.
	ErrEmpty = errors.New("transcript: no text")
	// ErrTooLong: the file has more than MaxSegments cues or lines.
	ErrTooLong = errors.New("transcript: too many cues")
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

// Parse reads a transcript. The format is taken from the content: a WEBVTT
// header is vtt, cue time lines are srt, anything else is text with one
// segment per line.
func Parse(data []byte) (Format, []Segment, error) {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	if !utf8.Valid(data) {
		return "", nil, ErrNotUTF8
	}
	text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	format := TXT
	switch {
	case strings.HasPrefix(text, "WEBVTT"):
		format = VTT
	default:
		for _, line := range lines {
			if timeLine.MatchString(line) {
				format = SRT
				break
			}
		}
	}
	var segments []Segment
	if format == TXT {
		segments = parseText(lines)
	} else {
		segments = parseCues(lines, format)
	}
	if len(segments) > MaxSegments {
		return "", nil, ErrTooLong
	}
	if len(segments) == 0 {
		return "", nil, ErrEmpty
	}
	return format, segments, nil
}

func parseText(lines []string) []Segment {
	var out []Segment
	blank := false
	for _, line := range lines {
		line = clean(line)
		if line == "" {
			blank = true
			continue
		}
		out = append(out, Segment{Start: NoTime, End: NoTime, Text: line, Break: blank && len(out) > 0})
		blank = false
	}
	return out
}

// parseCues reads the cues of an srt or vtt file: blocks separated by blank
// lines, each with a time line and the cue's text after it. Blocks without a
// time line (the vtt header, NOTE, STYLE and REGION blocks, stray text) are
// left out.
func parseCues(lines []string, format Format) []Segment {
	var out []Segment
	for i := 0; i < len(lines); {
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		start := i
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			i++
		}
		block := lines[start:i]
		if len(block) == 0 {
			continue
		}
		if format == VTT {
			first := strings.TrimSpace(block[0])
			if strings.HasPrefix(first, "NOTE") || first == "STYLE" || first == "REGION" || strings.HasPrefix(first, "WEBVTT") {
				continue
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
			continue
		}
		m := timeLine.FindStringSubmatch(block[at])
		from, ok1 := clock(m[1])
		to, ok2 := clock(m[2])
		if !ok1 || !ok2 {
			continue
		}
		parts := make([]string, 0, len(block)-at-1)
		for _, line := range block[at+1:] {
			if line = clean(cueMarkup.ReplaceAllString(line, "")); line != "" {
				parts = append(parts, line)
			}
		}
		text := strings.Join(parts, " ")
		if text == "" {
			continue
		}
		if to < from {
			to = from
		}
		out = appendCue(out, Segment{Start: from, End: to, Text: text})
	}
	return out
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
