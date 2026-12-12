package localcli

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
	"path/filepath"
	"strings"
	"time"

	"harness/internal/llm"
	"harness/internal/llm/providers"
)

// Task is one whole piece of work for a CLI.
type Task struct {
	Prompt string
	// Images are put in the work folder (image-01.png, ...), the one place
	// the CLI may read, and attached where the CLI takes attachments. The
	// prompt names them.
	Images []llm.Image
	// Schema, when set, is the JSON Schema of the answer, given to the CLI's
	// own structured output where it has one.
	Schema json.RawMessage
	// OnText, when set, receives the answer's text as the CLI streams it. It
	// is called from one goroutine at a time.
	OnText func(string)
}

// Output is the CLI's answer.
type Output struct {
	// Text is the final answer as text.
	Text string
	// Structured is the answer the CLI checked against Task.Schema itself,
	// when it did.
	Structured json.RawMessage
	Usage      llm.Usage
}

// ImageName is the file name of the nth picture (from 1) of a task.
func ImageName(n int, mediaType string) string {
	ext := ".png"
	switch mediaType {
	case "image/jpeg":
		ext = ".jpg"
	case "image/webp":
		ext = ".webp"
	}
	return fmt.Sprintf("image-%02d%s", n, ext)
}

// Limits on what a run may print.
const (
	maxLine   = 32 << 20 // one event
	maxStdout = 64 << 20 // all of them
	maxStderr = 8 << 10  // kept from the end, for the reason of a failure
)

// Run gives the task to the CLI called name in a temporary folder and returns
// its answer. model "" (or providers.LocalDefaultModel) leaves the model to the
// CLI's own settings. The CLI and everything it started are killed when ctx
// ends or the run's time is up. A failure of the CLI is an *Error.
func (r *Runner) Run(ctx context.Context, name, model string, t Task) (Output, error) {
	c := find(name)
	if c == nil {
		return Output{}, ErrUnknown
	}
	path, err := r.lookPath(c)
	if err != nil {
		return Output{}, &Error{CLI: name, Code: codeMissing}
	}
	if r.Work == "" {
		return Output{}, errors.New("localcli: no work folder")
	}
	if err := os.MkdirAll(r.Work, 0o700); err != nil {
		return Output{}, err
	}
	dir, err := os.MkdirTemp(r.Work, "run-")
	if err != nil {
		return Output{}, err
	}
	defer os.RemoveAll(dir)

	j := job{dir: dir, batch: batch(path)}
	if model != "" && model != providers.LocalDefaultModel {
		j.model = model
	}
	if t.Schema != nil {
		j.schema = t.Schema
		j.schemaFile = filepath.Join(dir, "schema.json")
		if err := os.WriteFile(j.schemaFile, t.Schema, 0o600); err != nil {
			return Output{}, err
		}
	}
	for i, img := range t.Images {
		p := filepath.Join(dir, ImageName(i+1, img.MediaType))
		if err := os.WriteFile(p, img.Data, 0o600); err != nil {
			return Output{}, err
		}
		j.images = append(j.images, p)
	}

	timeout := r.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// Output past the limit stops the run too.
	limitCtx, overLimit := context.WithCancel(runCtx)
	defer overLimit()
	o := &outcome{onText: t.OnText}
	lines := &lineWriter{left: maxStdout, line: func(l []byte) { c.event(l, o) }, over: overLimit}
	stderr := &tail{max: maxStderr}
	err = run(limitCtx, process{path: path, args: c.args(j), env: c.env, dir: dir, stdin: c.stdin(t.Prompt), stdout: lines, stderr: stderr})
	lines.flush()
	switch {
	case ctx.Err() != nil:
		return Output{}, ctx.Err()
	case lines.err != nil:
		return Output{}, r.failed(name, &Error{CLI: name, Code: codeFailed}, lines.err.Error())
	case runCtx.Err() != nil:
		return Output{}, context.DeadlineExceeded
	}
	exit := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		exit = exitErr.ExitCode()
	} else if err != nil {
		return Output{}, err
	}
	if c.answerFile != "" {
		if raw, err := os.ReadFile(filepath.Join(dir, c.answerFile)); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			o.answer = string(raw)
		}
	}
	if o.failed || exit != 0 || !o.finished {
		detail := strings.Join(append([]string{o.failure}, o.notes...), " ") + " " + stderr.String()
		if !o.finished && strings.TrimSpace(detail) == "" {
			detail = "the CLI ended without reporting a result"
		}
		code := o.hint
		if code == "" {
			code = classify(detail)
		}
		return Output{Usage: o.usage}, r.failed(name, &Error{CLI: name, Code: code, Exit: exit}, detail)
	}
	return Output{Text: o.answer, Structured: o.structured, Usage: o.usage}, nil
}

// failed logs why a run failed and returns err. The log keeps the end of what
// the CLI said: its own error text, which carries no credential.
func (r *Runner) failed(name string, err *Error, detail string) error {
	detail = strings.Join(strings.Fields(detail), " ")
	if len(detail) > 600 {
		detail = detail[len(detail)-600:]
	}
	log.Printf("localcli: %s: %s (exit %d): %s", name, err.Code, err.Exit, detail)
	return err
}

// outcome collects what a CLI's events say.
type outcome struct {
	onText     func(string)
	finished   bool // the CLI reported the end of its turn
	answer     string
	structured json.RawMessage
	usage      llm.Usage
	failed     bool
	failure    string   // the CLI's own words for a failure
	notes      []string // error events that need not be final
	hint       string   // a code the CLI's events name directly
}

func (o *outcome) text(s string) {
	if o.onText != nil && s != "" {
		o.onText(s)
	}
}

func (o *outcome) fail(text string) {
	o.failed = true
	o.failure = strings.TrimSpace(o.failure + " " + text)
}

// process is one program to run with its own process tree.
type process struct {
	path   string
	args   []string
	env    []string // added to the environment; a name already set takes this value
	dir    string
	stdin  []byte
	stdout io.Writer
	stderr io.Writer
}

// run runs the program to its end, or kills it with everything it started
// when ctx ends. Whatever it leaves running is killed before run returns.
func run(ctx context.Context, p process) error {
	cmd := exec.Command(p.path, p.args...)
	cmd.Dir = p.dir
	cmd.Env = append(environment(), p.env...)
	cmd.Stdin = bytes.NewReader(p.stdin)
	cmd.Stdout = p.stdout
	cmd.Stderr = p.stderr
	if cmd.Stderr == nil {
		cmd.Stderr = io.Discard
	}
	// A process the program started may hold the output open after it ends.
	cmd.WaitDelay = 2 * time.Second
	t, err := start(cmd)
	if err != nil {
		return err
	}
	defer t.close()
	stop := context.AfterFunc(ctx, t.kill)
	err = cmd.Wait()
	stop()
	t.kill()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

// lineWriter hands each line of the output to line, up to left bytes in all.
type lineWriter struct {
	buf  []byte
	left int
	line func([]byte)
	over func() // called once the limit is passed
	err  error
}

var errTooMuch = errors.New("localcli: the CLI printed more than allowed")

func (w *lineWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if w.left -= len(p); w.left < 0 {
		return w.tooMuch()
	}
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.handle(w.buf[:i])
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > maxLine {
		return w.tooMuch()
	}
	return len(p), nil
}

func (w *lineWriter) tooMuch() (int, error) {
	w.err = errTooMuch
	w.buf = nil
	if w.over != nil {
		w.over()
	}
	return 0, w.err
}

func (w *lineWriter) handle(l []byte) {
	if l = bytes.TrimSpace(l); len(l) > 0 && l[0] == '{' {
		w.line(l)
	}
}

func (w *lineWriter) flush() {
	if w.err == nil && len(w.buf) > 0 {
		w.handle(w.buf)
	}
	w.buf = nil
}

// tail keeps the last max bytes written to it.
type tail struct {
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.buf) }

// limited passes on up to left bytes and drops the rest.
type limited struct {
	w    io.Writer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	n := min(len(p), l.left)
	if n > 0 {
		_, _ = l.w.Write(p[:n])
		l.left -= n
	}
	return len(p), nil
}
