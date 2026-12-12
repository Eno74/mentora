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
	Error string `json:"error,omitempty"`
	// Format is what an office document was: "hwp" or "pptx".
	Format    string `json:"format,omitempty"`
	Pages     int    `json:"pages"`
	TextPages int    `json:"text_pages"`
	Text      string `json:"text"`
}

// PDF extracts text in a bounded child process of this executable.
func PDF(ctx context.Context, f *os.File, limits Limits) (Document, error) {
	out, err := runWorker(ctx, "PDF", f, nil, limits)
	if err != nil {
		return Document{}, err
	}
	if out.Pages < 1 {
		return Document{}, ErrUnreadable
	}
	if !usable(withoutPageMarkers(out.Text)) {
		return Document{}, ErrNoText
	}
	return Document{Format: "pdf", Text: out.Text, Pages: out.Pages, TextPages: out.TextPages, Chars: utf8.RuneCountInString(out.Text)}, nil
}

// pagesMode is the first worker argument that asks for the pages of a PDF
// and not its text.
const pagesMode = "pages"

// PDFPages counts the pages of a PDF in a bounded child process of this
// executable, without reading its text: a PDF converted from an office
// document may draw its letters as shapes. ErrTooManyPages past
// limits.MaxPages, ErrUnreadable when it is no PDF this code can parse.
func PDFPages(ctx context.Context, f *os.File, limits Limits) (int, error) {
	out, err := runWorker(ctx, "PDF", f, []string{pagesMode}, limits)
	if err != nil {
		return 0, err
	}
	if out.Pages < 1 {
		return 0, ErrUnreadable
	}
	return out.Pages, nil
}

// runWorker reads f in a bounded child process of this executable: mode
// names the reader (none for a PDF). The answer is checked against limits.
func runWorker(ctx context.Context, what string, f *os.File, mode []string, limits Limits) (workerOutput, error) {
	// A worker never gets here: it exits in init. Should an executable ever be
	// started with the mark and still reach this line, it must not start
	// workers of its own, or each of those would do the same.
	if os.Getenv(workerEnv) != "" {
		return workerOutput{}, errInsideWorker
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return workerOutput{}, fmt.Errorf("extract: rewind: %w", err)
	}
	input := child.Spec{StdinFile: f}
	exe, err := os.Executable()
	if err != nil {
		return workerOutput{}, fmt.Errorf("extract: locate executable: %w", err)
	}
	input.Path = exe
	input.Args = append(mode, strconv.Itoa(limits.MaxPages), strconv.Itoa(limits.MaxChars))
	input.Env = []string{workerEnv + "=1"}
	// The worker's output is bounded by MaxChars; reading stops a little above
	// that, whatever the worker does.
	input.MaxStdout = int64(limits.MaxChars)*utf8.UTFMax*2 + 4096
	input.Timeout = limits.Timeout
	stdout, err := child.Output(ctx, input)
	if err != nil {
		// A crash, a kill at the deadline or at the memory ceiling: all mean the
		// same to the caller. The reason is logged without any file content.
		log.Printf("extract: %s worker failed: %v", what, err)
		return workerOutput{}, ErrUnreadable
	}
	var out workerOutput
	if err := json.Unmarshal(stdout, &out); err != nil {
		log.Printf("extract: %s worker output not understood", what)
		return workerOutput{}, ErrUnreadable
	}
	switch out.Error {
	case "":
	case "too_many_pages":
		return workerOutput{}, ErrTooManyPages
	case "too_much_text":
		return workerOutput{}, ErrTooMuchText
	case "other_office":
		return workerOutput{}, ErrOtherOffice
	case "password":
		return workerOutput{}, ErrPassword
	case "distribution":
		return workerOutput{}, ErrDistribution
	case "old_hwp":
		return workerOutput{}, ErrOldHWP
	case "office_password":
		return workerOutput{}, ErrOfficePassword
	case "old_ppt":
		return workerOutput{}, ErrOldPPT
	default:
		return workerOutput{}, ErrUnreadable
	}
	// The worker read hostile input; its answer is checked, not trusted.
	if !utf8.ValidString(out.Text) || out.Pages < 0 || out.TextPages < 0 || out.TextPages > out.Pages || out.Pages > limits.MaxPages {
		return workerOutput{}, ErrUnreadable
	}
	if utf8.RuneCountInString(out.Text) > limits.MaxChars {
		return workerOutput{}, ErrTooMuchText
	}
	return out, nil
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
