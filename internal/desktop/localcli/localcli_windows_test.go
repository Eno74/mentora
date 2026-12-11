package localcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// running counts the processes whose program file is name.
func running(t *testing.T, name string) int {
	t.Helper()
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(snap)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	n := 0
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), name) {
			n++
		}
	}
	return n
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// What npm installs on Windows is a .cmd file, which cmd.exe runs. It is
// found, answers for itself, runs without a window, and cancelling the run
// ends cmd.exe and the program it started.
func TestBatchLauncherIsRunAndCancelledWithWhatItStarted(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "codex.cmd")
	script := "@echo off\r\n" +
		"if \"%1\"==\"--version\" (echo codex-cli 9.9.9& exit /b 0)\r\n" +
		"if \"%1\"==\"login\" (echo Logged in using ChatGPT& exit /b 0)\r\n" +
		"ping -n 60 127.0.0.1 >nul\r\n"
	if err := os.WriteFile(fake, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.exe")
	r := &Runner{Work: filepath.Join(t.TempDir(), "work"), Paths: map[string]string{Codex: fake, Claude: missing, Antigravity: missing}}

	statuses := r.Statuses(context.Background())
	if s := statuses[1]; s.Name != Codex || !s.Installed || s.Version != "codex-cli 9.9.9" || s.Login != (Login{State: "signed_in", Method: "subscription"}) {
		t.Fatalf("status: %+v", s)
	}
	if statuses[0].Installed || statuses[2].Installed {
		t.Fatalf("statuses: %+v", statuses)
	}

	before := running(t, "PING.EXE")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := r.Run(ctx, Codex, "", Task{Prompt: "x"})
		done <- err
	}()
	waitFor(t, "the launcher started ping", func() bool { return running(t, "PING.EXE") > before })
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v, want the cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run did not end when it was cancelled")
	}
	waitFor(t, "ping is gone", func() bool { return running(t, "PING.EXE") <= before })
}
