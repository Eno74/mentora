//go:build unix

package child

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"harness/internal/child/childtest"
)

// A program that never ends, and that started another one, is killed at the
// deadline together with what it started.
func TestHangingProgramIsKilledAtTheDeadlineWithWhatItStarted(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pids")
	bin := childtest.Script(t, `sleep 30 &
echo "$$ $!" > "$1"
wait`)
	start := time.Now()
	out, err := Output(context.Background(), Spec{Path: bin, Args: []string{pidFile}, MaxStdout: 1024, Timeout: 700 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v out=%q, want the deadline", err, out)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("the run took %v", elapsed)
	}
	childtest.WaitUntilGone(t, childtest.PIDs(t, pidFile, 2)...)
}

// The same when the caller gives up before the deadline.
func TestCancelledRunKillsTheProgram(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pids")
	bin := childtest.Script(t, `echo "$$" > "$1"
exec sleep 30`)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := Output(ctx, Spec{Path: bin, Args: []string{pidFile}, MaxStdout: 1024, Timeout: 20 * time.Second})
		done <- err
	}()
	pids := childtest.PIDs(t, pidFile, 1)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err=%v, want the cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not end when it was cancelled")
	}
	childtest.WaitUntilGone(t, pids...)
}

// A program that ends but leaves something running behind it: that is killed
// when the run returns, not left to finish on its own.
func TestWhatAProgramLeavesBehindIsKilled(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pids")
	bin := childtest.Script(t, `sleep 30 > /dev/null 2>&1 &
echo "$!" > "$1"
echo done`)
	out, err := Output(context.Background(), Spec{Path: bin, Args: []string{pidFile}, MaxStdout: 1024, Timeout: 20 * time.Second})
	if err != nil || string(out) != "done\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	childtest.WaitUntilGone(t, childtest.PIDs(t, pidFile, 1)...)
}

// More output than allowed ends the program at once; the run does not wait
// for the deadline.
func TestOutputPastTheLimitEndsTheProgram(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pids")
	bin := childtest.Script(t, `echo "$$" > "$1"
while :; do echo "the same line again and again and again"; done`)
	start := time.Now()
	out, err := Output(context.Background(), Spec{Path: bin, Args: []string{pidFile}, MaxStdout: 64 << 10, Timeout: 20 * time.Second})
	if !errors.Is(err, ErrTooMuchOutput) || len(out) > 64<<10 {
		t.Fatalf("err=%v with %d bytes, want ErrTooMuchOutput", err, len(out))
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("the run took %v", elapsed)
	}
	childtest.WaitUntilGone(t, childtest.PIDs(t, pidFile, 1)...)
}

// The program sees the environment and the input it is given, and nothing of
// the caller's.
func TestProgramGetsOnlyTheEnvironmentAndInputItIsGiven(t *testing.T) {
	t.Setenv("CALLERS_SECRET", "must-not-leak")
	out, err := Output(context.Background(), Spec{
		Path: childtest.Script(t, "env\ncat"), Env: []string{"GIVEN=yes"}, Stdin: []byte("the input\n"), MaxStdout: 1 << 20, Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if s := string(out); strings.Contains(s, "must-not-leak") || !strings.Contains(s, "GIVEN=yes\n") || !strings.HasSuffix(s, "the input\n") {
		t.Fatalf("output:\n%s", s)
	}
	// With no input given the program reads an empty one; it does not wait on
	// the caller's.
	out, err = Output(context.Background(), Spec{Path: childtest.Script(t, "cat\necho end"), MaxStdout: 1024, Timeout: 20 * time.Second})
	if err != nil || string(out) != "end\n" {
		t.Fatalf("empty input: out=%q err=%v", out, err)
	}
	// A file is read from where it stands; a pipe is not accepted as input.
	path := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(path, []byte("from a file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	out, err = Output(context.Background(), Spec{Path: childtest.Script(t, "cat"), StdinFile: file, MaxStdout: 1024, Timeout: 20 * time.Second})
	if err != nil || string(out) != "from a file\n" {
		t.Fatalf("file input: out=%q err=%v", out, err)
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	if _, err := Output(context.Background(), Spec{Path: childtest.Script(t, "cat"), StdinFile: read, MaxStdout: 1024, Timeout: time.Second}); err == nil {
		t.Fatal("a pipe was accepted as the program's input")
	}
}

func TestFailuresAreToldApart(t *testing.T) {
	out, err := Output(context.Background(), Spec{Path: childtest.Script(t, "echo partial\nexit 3"), MaxStdout: 1024, Timeout: 20 * time.Second})
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || string(out) != "partial\n" {
		t.Fatalf("failing program: out=%q err=%v", out, err)
	}
	if _, err := Output(context.Background(), Spec{Path: filepath.Join(t.TempDir(), "absent"), MaxStdout: 1024, Timeout: time.Second}); err == nil || errors.As(err, new(*exec.ExitError)) {
		t.Fatalf("missing program: err=%v", err)
	}
	// There is no run without a deadline and an output limit.
	marker := filepath.Join(t.TempDir(), "marker")
	bin := childtest.Script(t, `echo started > "$1"`)
	for _, s := range []Spec{
		{Path: bin, Args: []string{marker}, MaxStdout: 1024},
		{Path: bin, Args: []string{marker}, Timeout: time.Second},
	} {
		if _, err := Output(context.Background(), s); err == nil {
			t.Errorf("a run without bounds was started: %+v", s)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the program ran although its run had no bounds")
	}
}
