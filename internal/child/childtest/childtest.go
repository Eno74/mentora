//go:build unix

// Package childtest helps tests that start stand-in programs check that
// nothing is left running afterwards.
package childtest

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Script writes an executable shell script with the given body and returns
// its path.
func Script(t testing.TB, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// PIDs reads the process IDs a stand-in wrote to path, separated by spaces,
// waiting until there are want of them.
func PIDs(t testing.TB, path string, want int) []int {
	t.Helper()
	for range 150 {
		raw, _ := os.ReadFile(path)
		if fields := strings.Fields(string(raw)); len(fields) == want {
			pids := make([]int, want)
			for i, f := range fields {
				pid, err := strconv.Atoi(f)
				if err != nil || pid <= 1 {
					t.Fatalf("process IDs: %q", raw)
				}
				pids[i] = pid
			}
			return pids
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the program did not write %d process IDs to %s", want, path)
	return nil
}

// running reports whether pid is a process that still runs. One that was
// killed and waits for its parent to collect it does not count.
func running(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return true
	}
	// "pid (name) state ...": the name may hold spaces and brackets.
	rest := stat[bytes.LastIndexByte(stat, ')')+1:]
	return !bytes.HasPrefix(bytes.TrimSpace(rest), []byte("Z"))
}

// WaitUntilGone fails the test unless every process has ended within a few
// seconds.
func WaitUntilGone(t testing.TB, pids ...int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for _, pid := range pids {
		for running(pid) {
			if time.Now().After(deadline) {
				t.Fatalf("process %d is still running", pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}
