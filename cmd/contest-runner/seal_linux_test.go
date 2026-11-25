package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"harness/internal/child"
)

// A program started by the runner runs as the runner's user. Before the seal
// it can read the runner's environment, which holds the dashboard token and
// the API key; after it, it cannot.
func TestSealedProcessCannotBeReadByAProgramItStarts(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every process")
	}
	read := func() error {
		_, err := child.Output(context.Background(), child.Spec{
			Path:      "/bin/cat",
			Args:      []string{fmt.Sprintf("/proc/%d/environ", os.Getpid())},
			MaxStdout: 4 << 20,
			Timeout:   20 * time.Second,
		})
		return err
	}
	if err := read(); err != nil {
		t.Fatalf("before the seal the environment should be readable (otherwise this test proves nothing): %v", err)
	}
	if err := seal(); err != nil {
		t.Fatal(err)
	}
	if err := read(); err == nil {
		t.Fatal("a program started by the sealed process read its environment")
	}
}
