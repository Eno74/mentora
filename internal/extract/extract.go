// Package extract turns an uploaded or fetched file into plain text. It decides
// what a file is by its content, never by its name, and it never runs an
// external program.
package extract

import (
	"bytes"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind is a file type this package reads.
type Kind string

const (
	KindPDF  Kind = "pdf"
	KindText Kind = "text" // plain text or Markdown, UTF-8
	KindHWP  Kind = "hwp"  // Hangul Word Processor 5 (compound file)
	KindHWPX Kind = "hwpx" // Hangul Word Processor, zipped XML
	KindHTML Kind = "html"
	// KindImage is a picture in a format a vision model takes. This package
	// does not read images; it only tells them apart.
	KindImage Kind = "image"
)

var (
	// ErrUnreadable: the file is not a document this code can parse (damaged,
	// encrypted, a newer format), or parsing it ran out of its time or memory.
	ErrUnreadable = errors.New("extract: document cannot be read")
	// ErrTooManyPages: more pages than Limits.MaxPages.
	ErrTooManyPages = errors.New("extract: too many pages")
	// ErrTooMuchText: more text than Limits.MaxChars.
	ErrTooMuchText = errors.New("extract: too much text")
	// ErrNoText: the document was read but holds no usable text, as with scanned
	// pages or fonts that cannot be mapped back to characters.
	ErrNoText = errors.New("extract: no extractable text")
	// ErrNotUTF8: a text file in another encoding.
	ErrNotUTF8 = errors.New("extract: text is not UTF-8")
)

// Document is the text of one file.
type Document struct {
	Text      string
	Pages     int // 0 for a text file
	TextPages int // pages that had any text
	Chars     int // characters in Text
}

// Sniff reports what the first bytes of a file are. A PDF starts with its
// header; anything else counts as text only if it looks like UTF-8 text.
func Sniff(head []byte) (Kind, bool) {
	if bytes.HasPrefix(head, []byte("%PDF-")) {
		return KindPDF, true
	}
	if len(head) == 0 {
		return "", false
	}
	// The sample may end inside a multi-byte character.
	for cut := 0; cut < utf8.UTFMax && len(head) > 0 && !utf8.Valid(head); cut++ {
		head = head[:len(head)-1]
	}
	if !utf8.Valid(head) {
		return "", false
	}
	for _, r := range string(head) {
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' && r != '\f' {
			return "", false
		}
	}
	return KindText, true
}

// SniffWeb reports what a resource fetched from the web is, by its first
// bytes, with the media type when it is an image. Unlike Sniff it knows the
// formats a web page links to; an upload is still judged by Sniff alone.
func SniffWeb(head []byte) (kind Kind, mediaType string, ok bool) {
	switch {
	case bytes.HasPrefix(head, []byte("%PDF-")):
		return KindPDF, "", true
	case bytes.HasPrefix(head, cfbMagic):
		return KindHWP, "", true
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return KindHWPX, "", true
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return KindImage, "image/png", true
	case bytes.HasPrefix(head, []byte("\xFF\xD8\xFF")):
		return KindImage, "image/jpeg", true
	case bytes.HasPrefix(head, []byte("GIF87a")), bytes.HasPrefix(head, []byte("GIF89a")):
		return KindImage, "image/gif", true
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return KindImage, "image/webp", true
	}
	// Markup is recognized before any character decoding: tags are ASCII in
	// every encoding a web page uses (EUC-KR pages are common in Korea).
	sample := bytes.ToLower(head[:min(len(head), 2048)])
	for _, mark := range []string{"<!doctype html", "<html", "<head", "<body", "<meta ", "<title", "<div", "<table", "<script"} {
		if bytes.Contains(sample, []byte(mark)) {
			return KindHTML, "", true
		}
	}
	if kind, ok := Sniff(head); ok {
		return kind, "", true
	}
	return "", "", false
}

// Text reads a plain-text or Markdown file: UTF-8 (a byte-order mark is
// dropped), line endings unified, no control characters.
func Text(data []byte, maxChars int) (Document, error) {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	if !utf8.Valid(data) {
		return Document{}, ErrNotUTF8
	}
	text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	for _, r := range text {
		if r < 0x20 && r != '\n' && r != '\t' && r != '\f' {
			return Document{}, ErrUnreadable
		}
	}
	text = strings.TrimSpace(text)
	chars := utf8.RuneCountInString(text)
	if chars > maxChars {
		return Document{}, ErrTooMuchText
	}
	if !usable(text) {
		return Document{}, ErrNoText
	}
	return Document{Text: text, Chars: chars}, nil
}

// minLetters is the least amount of real text worth calling a document: fewer
// letters than this is page numbers and stray marks, not content.
const minLetters = 20

// usable reports whether text is something a reader could study from: enough
// letters, and not mostly characters that mean a font could not be decoded.
func usable(text string) bool {
	letters, junk, total := 0, 0, 0
	for _, r := range text {
		if unicode.IsSpace(r) {
			continue
		}
		total++
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			letters++
		case r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Co, r):
			junk++
		}
	}
	return letters >= minLetters && junk*10 <= total*3
}
