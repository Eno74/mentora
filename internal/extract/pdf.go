package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits bound the reading of one PDF.
type Limits struct {
	MaxPages int
	MaxChars int
	Timeout  time.Duration // wall time for the whole extraction
}

// workerArg is the first argument of a process started to parse one PDF.
const workerArg = "harness-extract-pdf"

// workerOutput is what the worker prints: either an error code or the text.
type workerOutput struct {
	Error     string `json:"error,omitempty"`
	Pages     int    `json:"pages"`
	TextPages int    `json:"text_pages"`
	Text      string `json:"text"`
}

// PDF extracts the text of the PDF in f.
//
// The parsing runs in a child process of this same executable (see
// RunWorkerIfRequested), not in the caller's process. A PDF comes from a
// stranger, and the parser can be driven into endless loops or huge
// allocations by a crafted file; a child can be given a memory ceiling and be
// killed when its time is up, a goroutine cannot. The child gets the file as
// its standard input, an empty environment and nothing else.
func PDF(ctx context.Context, f *os.File, limits Limits) (Document, error) {
	exe, err := os.Executable()
	if err != nil {
		return Document{}, fmt.Errorf("extract: locate executable: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Document{}, fmt.Errorf("extract: rewind: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, limits.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, workerArg, strconv.Itoa(limits.MaxPages), strconv.Itoa(limits.MaxChars))
	cmd.Stdin = f
	cmd.Env = []string{} // none of the server's environment reaches the parser
	cmd.WaitDelay = time.Second
	// The worker's output is bounded by MaxChars; reading stops a little above
	// that, whatever the worker does.
	maxOutput := int64(limits.MaxChars)*utf8.UTFMax*2 + 4096
	var stdout bytes.Buffer
	cmd.Stdout = &capWriter{buf: &stdout, left: maxOutput}
	if err := cmd.Run(); err != nil {
		// A crash, a kill at the deadline or at the memory ceiling: all mean the
		// same to the caller. The reason is logged without any file content.
		log.Printf("extract: pdf worker failed: %v", err)
		return Document{}, ErrUnreadable
	}
	var out workerOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		log.Printf("extract: pdf worker output not understood")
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
	if !utf8.ValidString(out.Text) || out.Pages < 1 || out.Pages > limits.MaxPages || out.TextPages < 0 || out.TextPages > out.Pages {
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

// capWriter keeps at most left bytes and fails the write that goes past it,
// which ends the child.
type capWriter struct {
	buf  *bytes.Buffer
	left int64
}

func (w *capWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.left {
		return 0, errors.New("extract: worker output too large")
	}
	w.left -= int64(len(p))
	return w.buf.Write(p)
}
