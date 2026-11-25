package extract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"harness/internal/child"
)

// Limits bound the reading of one document.
type Limits struct {
	MaxPages int // PDF only
	MaxChars int
	Timeout  time.Duration // wall time for the whole extraction
}

// workerEnv marks a process as started to parse one document. It is the whole
// environment of such a process; see init in worker.go for what it does there.
const workerEnv = "HARNESS_EXTRACT_WORKER"

// errInsideWorker: a process that carries the worker mark asked for a worker.
var errInsideWorker = errors.New("extract: a parsing process cannot start another one")

// workerOutput is what the worker prints: either an error code or the text.
type workerOutput struct {
	Error     string `json:"error,omitempty"`
	Pages     int    `json:"pages"`
	TextPages int    `json:"text_pages"`
	Text      string `json:"text"`
}

// PDF extracts the text of the PDF in f. See parse for how.
func PDF(ctx context.Context, f *os.File, limits Limits) (Document, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Document{}, fmt.Errorf("extract: rewind: %w", err)
	}
	return parse(ctx, KindPDF, child.Spec{StdinFile: f}, limits)
}

// Bytes extracts the text of a PDF, HWP or HWPX document held in memory.
func Bytes(ctx context.Context, kind Kind, data []byte, limits Limits) (Document, error) {
	switch kind {
	case KindPDF, KindHWP, KindHWPX:
		return parse(ctx, kind, child.Spec{Stdin: data}, limits)
	}
	return Document{}, ErrUnreadable
}

// parse runs the parser for kind in a child process of this same executable
// (see init in worker.go), not in the caller's process. The document comes
// from a stranger, and a parser can be driven into endless loops or huge
// allocations by a crafted file; a child can be given a memory ceiling and be
// killed when its time is up, a goroutine cannot. The child gets the document
// as its standard input (input says from where), the worker mark as its only
// environment variable, and nothing else.
func parse(ctx context.Context, kind Kind, input child.Spec, limits Limits) (Document, error) {
	// A worker never gets here: it exits in init. Should an executable ever be
	// started with the mark and still reach this line, it must not start
	// workers of its own, or each of those would do the same.
	if os.Getenv(workerEnv) != "" {
		return Document{}, errInsideWorker
	}
	exe, err := os.Executable()
	if err != nil {
		return Document{}, fmt.Errorf("extract: locate executable: %w", err)
	}
	input.Path = exe
	input.Args = []string{string(kind), strconv.Itoa(limits.MaxPages), strconv.Itoa(limits.MaxChars)}
	input.Env = []string{workerEnv + "=1"}
	// The worker's output is bounded by MaxChars; reading stops a little above
	// that, whatever the worker does.
	input.MaxStdout = int64(limits.MaxChars)*utf8.UTFMax*2 + 4096
	input.Timeout = limits.Timeout
	stdout, err := child.Output(ctx, input)
	if err != nil {
		// A crash, a kill at the deadline or at the memory ceiling: all mean the
		// same to the caller. The reason is logged without any file content.
		log.Printf("extract: %s worker failed: %v", kind, err)
		return Document{}, ErrUnreadable
	}
	var out workerOutput
	if err := json.Unmarshal(stdout, &out); err != nil {
		log.Printf("extract: %s worker output not understood", kind)
		return Document{}, ErrUnreadable
	}
	switch out.Error {
	case "":
	case "too_many_pages":
		return Document{}, ErrTooManyPages
	case "too_much_text":
		return Document{}, ErrTooMuchText
	default:
		return Document{}, ErrUnreadable
	}
	// The worker read hostile input; its answer is checked, not trusted.
	chars := utf8.RuneCountInString(out.Text)
	if !utf8.ValidString(out.Text) || out.Pages < 0 || out.TextPages < 0 || out.TextPages > out.Pages {
		return Document{}, ErrUnreadable
	}
	if kind == KindPDF && (out.Pages < 1 || out.Pages > limits.MaxPages) {
		return Document{}, ErrUnreadable
	}
	if chars > limits.MaxChars {
		return Document{}, ErrTooMuchText
	}
	if !usable(withoutPageMarkers(out.Text)) {
		return Document{}, ErrNoText
	}
	return Document{Text: out.Text, Pages: out.Pages, TextPages: out.TextPages, Chars: chars}, nil
}

// withoutPageMarkers drops the "--- page N ---" lines the worker adds between
// pages. They are words, and forty scanned pages would otherwise count as text.
func withoutPageMarkers(text string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "--- page ") && strings.HasSuffix(line, " ---") {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}
