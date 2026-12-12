package transcript

import (
	"strings"
	"unicode/utf8"
)

// Paragraph is a stretch of a transcript about one thing: what is placed on
// a page of the slides and classified.
type Paragraph struct {
	Start, End int64 // milliseconds; NoTime without times
	Text       string
}

// Size of a paragraph, in characters.
const (
	paragraphTarget = 300  // a paragraph ends at the first sentence end after this
	paragraphMax    = 600  // and is cut here at the latest
	paragraphMin    = 40   // a pause does not end a paragraph shorter than this
	pauseMS         = 4000 // a pause this long between cues ends a paragraph
)

// MaxParagraphs bounds the paragraphs one transcript is cut into: some ten
// times those of a class of ten hours.
const MaxParagraphs = 20_000

// Paragraphs joins segments into paragraphs: at a blank line of a text file,
// at a pause between cues, at the end of a sentence once a paragraph is long
// enough, and before it gets too long. A single segment longer than that is
// cut at sentence ends or, failing those, between words.
func Paragraphs(segments []Segment) []Paragraph {
	var out []Paragraph
	var cur Paragraph
	length := 0
	flush := func() {
		if length > 0 {
			out = append(out, cur)
		}
		cur, length = Paragraph{}, 0
	}
	for _, s := range segments {
		pieces := splitLong(s.Text)
		for i, text := range pieces {
			n := utf8.RuneCountInString(text)
			if length > 0 && ((i == 0 && s.Break) ||
				(i == 0 && s.Start != NoTime && cur.End != NoTime && s.Start-cur.End >= pauseMS && length >= paragraphMin) ||
				length+n > paragraphMax) {
				flush()
			}
			if length == 0 {
				cur = Paragraph{Start: s.Start, End: s.End, Text: text}
			} else {
				cur.Text += " " + text
				cur.End = s.End
			}
			length += n + 1
			if length >= paragraphTarget && sentenceEnd(text) {
				flush()
			}
		}
	}
	flush()
	return out
}

// splitLong cuts a text longer than paragraphMax into pieces of at most that
// many characters, at sentence ends where it can.
func splitLong(text string) []string {
	if utf8.RuneCountInString(text) <= paragraphMax {
		return []string{text}
	}
	var pieces []string
	var cur strings.Builder
	curLen := 0
	for _, word := range strings.Fields(text) {
		n := utf8.RuneCountInString(word)
		if curLen > 0 && curLen+1+n > paragraphMax {
			pieces = append(pieces, cur.String())
			cur.Reset()
			curLen = 0
		}
		for n > paragraphMax { // one "word" longer than a paragraph
			cut := string([]rune(word)[:paragraphMax])
			pieces = append(pieces, cut)
			word = word[len(cut):]
			n -= paragraphMax
		}
		if curLen > 0 {
			cur.WriteByte(' ')
			curLen++
		}
		cur.WriteString(word)
		curLen += n
		if curLen >= paragraphTarget && sentenceEnd(word) {
			pieces = append(pieces, cur.String())
			cur.Reset()
			curLen = 0
		}
	}
	if curLen > 0 {
		pieces = append(pieces, cur.String())
	}
	return pieces
}

// sentenceEnd reports whether a text ends a sentence: with punctuation or,
// since automatic transcripts often have none, with a Korean sentence ending.
func sentenceEnd(text string) bool {
	text = strings.TrimRight(text, `"')”’ `)
	r, _ := utf8.DecodeLastRuneInString(text)
	switch r {
	case '.', '?', '!', '。', '…', '다', '요', '죠', '까':
		return true
	}
	return false
}
