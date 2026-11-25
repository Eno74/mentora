// Package child runs the programs this repository starts: its own executable
// as a document parser, and the Claude CLI. It is the only place that starts a
// process, so every one of them gets the same fences and no caller can leave
// one out:
//
//   - a deadline, after which the program is killed together with everything
//     it started (it runs in a process group of its own);
//   - an environment that holds only what the caller lists;
//   - an input that is given bytes or a regular file, never the caller's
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
	"io"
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
	// Dir is the working directory; empty is the caller's.
	Dir string
	// Env is the whole environment of the program. Nothing of the caller's
	// environment passes unless it is listed here.
	Env []string
	// Stdin is everything the program can read. StdinFile instead gives it a
	// regular file to read directly, from the file's current position. With
	// neither the input is empty.
	Stdin     []byte
	StdinFile *os.File
	// Stdout receives what the program prints, at most MaxStdout bytes. When a
	// Write returns an error the program is killed and Run returns that error.
	Stdout    io.Writer
	MaxStdout int64
	// Timeout is the wall time of the run. When it is over, or the context
	// ends, the program and every process it started are killed.
	Timeout time.Duration
}

// output passes the program's output on, stops at the limit, and ends the
// program when it is not wanted any more.
type output struct {
	to   io.Writer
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

// Run runs the program to its end. It returns nil when the program ended
// successfully, the context's error when the deadline or the caller ended it,
// the error of Stdout or ErrTooMuchOutput when the output ended it, and
// otherwise how the program failed (*exec.ExitError when it ran).
//
// Nothing the program started is running when Run returns.
func Run(ctx context.Context, s Spec) error {
	if s.Timeout <= 0 || s.MaxStdout <= 0 || s.Stdout == nil {
		return errors.New("child: a run needs a timeout and a bounded place for its output")
	}
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.Path, s.Args...)
	cmd.Dir = s.Dir
	cmd.Env = append([]string{}, s.Env...) // never nil: nil would mean "inherit"
	switch {
	case s.StdinFile != nil:
		// A file has an end. A terminal or a pipe does not, and is not passed on.
		if info, err := s.StdinFile.Stat(); err != nil || !info.Mode().IsRegular() || len(s.Stdin) > 0 {
			return errors.New("child: the input must be either bytes or a regular file")
		}
		cmd.Stdin = s.StdinFile
	case len(s.Stdin) > 0:
		cmd.Stdin = bytes.NewReader(s.Stdin)
	}
	cmd.SysProcAttr = ownGroup()
	cmd.Cancel = func() error { return killGroup(cmd.Process.Pid) }
	// A process that left the group and kept the output open cannot hold Wait
	// longer than this past the program's end or the deadline.
	cmd.WaitDelay = time.Second
	out := &output{to: s.Stdout, left: s.MaxStdout, kill: func() { _ = killGroup(cmd.Process.Pid) }}
	cmd.Stdout = out
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("child: start: %w", err)
	}
	err := cmd.Wait()
	// The program is gone; whatever it started is not allowed to stay.
	_ = killGroup(cmd.Process.Pid)
	switch {
	case out.err != nil:
		return out.err
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, exec.ErrWaitDelay):
		// The program itself ended well; something it left behind held the
		// output open and has just been killed.
		return nil
	}
	return err
}

// Output runs the program like Run and returns what it printed, also when the
// program ran and failed.
func Output(ctx context.Context, s Spec) ([]byte, error) {
	var out bytes.Buffer
	s.Stdout = &out
	err := Run(ctx, s)
	return out.Bytes(), err
}
