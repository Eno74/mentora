// Package child runs the study document parser with the following limits:
//
//   - a deadline, after which the program is killed together with everything
//     it started (it runs in a process group of its own);
//   - an environment that holds only what the caller lists;
//   - an input that is a regular file or empty, never the caller's
//     terminal or an open pipe;
//   - an output that is read up to a limit.
//
// On Linux the program is also killed when this process dies first.
package child

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// ErrTooMuchOutput: the program printed more than Spec.MaxStdout.
var ErrTooMuchOutput = errors.New("child: the program printed more than allowed")

// Spec is one run of a program. Timeout and MaxStdout must be positive: there
// is no run without bounds.
type Spec struct {
	Path string
	Args []string
	// Env is the whole environment of the program. Nothing of the caller's
	// environment passes unless it is listed here.
	Env []string
	// StdinFile gives the program a regular file at its current position.
	// Without one it reads empty input.
	StdinFile *os.File
	MaxStdout int64
	// Timeout is the wall time of the run. When it is over, or the context
	// ends, the program and every process it started are killed.
	Timeout time.Duration
}

// output passes the program's output on, stops at the limit, and ends the
// program when it is not wanted any more.
type output struct {
	to   *bytes.Buffer
	left int64
	kill func()
	err  error
}

func (o *output) Write(p []byte) (int, error) {
	if o.err != nil {
		return 0, o.err
	}
	if int64(len(p)) > o.left {
		o.err = ErrTooMuchOutput
	} else {
		o.left -= int64(len(p))
		_, o.err = o.to.Write(p)
	}
	if o.err != nil {
		// Nobody reads on: without this the program would block on a full pipe
		// until the deadline.
		o.kill()
		return 0, o.err
	}
	return len(p), nil
}

// Output runs the program and returns its bounded output, including any
// partial output on failure. It kills the process group before returning.
func Output(ctx context.Context, s Spec) ([]byte, error) {
	if s.Timeout <= 0 || s.MaxStdout <= 0 {
		return nil, errors.New("child: a run needs a timeout and a bounded place for its output")
	}
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.Path, s.Args...)
	cmd.Env = append([]string{}, s.Env...) // never nil: nil would mean "inherit"
	if s.StdinFile != nil {
		// A file has an end. A terminal or a pipe does not, and is not passed on.
		if info, err := s.StdinFile.Stat(); err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("child: the input must be a regular file")
		}
		cmd.Stdin = s.StdinFile
	}
	cmd.SysProcAttr = ownGroup()
	cmd.Cancel = func() error { return killGroup(cmd.Process.Pid) }
	// A process that left the group and kept the output open cannot hold Wait
	// longer than this past the program's end or the deadline.
	cmd.WaitDelay = time.Second
	var buf bytes.Buffer
	out := &output{to: &buf, left: s.MaxStdout, kill: func() { _ = killGroup(cmd.Process.Pid) }}
	cmd.Stdout = out
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("child: start: %w", err)
	}
	err := cmd.Wait()
	// The program is gone; whatever it started is not allowed to stay.
	_ = killGroup(cmd.Process.Pid)
	switch {
	case out.err != nil:
		return buf.Bytes(), out.err
	case ctx.Err() != nil:
		return buf.Bytes(), ctx.Err()
	case errors.Is(err, exec.ErrWaitDelay):
		// The program itself ended well; something it left behind held the
		// output open and has just been killed.
		return buf.Bytes(), nil
	}
	return buf.Bytes(), err
}
