// Package localcli runs the AI CLIs a user installed on their own computer
// (Claude Code, Codex CLI, Antigravity CLI), signed in to with the user's own
// plan, for the desktop app.
//
// The boundary, from the terms of each CLI (read 2026-12-11):
//
//   - The app runs the CLI as published. It never reads, copies, stores or
//     passes on the CLI's sign-in (OAuth tokens, sessions, credential files):
//     whether the user is signed in is asked of the CLI itself (Status), and
//     signing in is the CLI's own command in a window of its own (OpenLogin).
//   - A run hands the CLI one whole task (write the note of these pages, read
//     this syllabus) and takes its one answer. The CLI is never used as a
//     model behind this app's own agent loop: the app does not send it single
//     model turns or relay its tokens.
//   - The CLI gets the narrowest tools its own settings allow: it reads the
//     pictures in a temporary folder of its own and nothing else; commands,
//     web access and MCP servers are off (see each CLI's args).
//
// Usage is the user's, under their own agreement with the CLI's maker.
package localcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"harness/internal/llm/providers"
)

// Provider names of the supported CLIs.
const (
	Claude      = "cli-claude"
	Codex       = "cli-codex"
	Antigravity = "cli-agy"
)

// cli is one supported AI CLI: how to find it, ask it about itself, open its
// own sign-in and run one task without a terminal.
type cli struct {
	name, label string
	program     string // file name without extension
	// dirs are the folders its installers use, tried after PATH: an app
	// started from the desktop may have a PATH older than the install.
	dirs   func(home string) []string
	window int // context window assumed for planning, in tokens

	statusArgs []string
	readStatus func(exit int, out []byte) Login
	loginArgs  []string // the CLI's own sign-in, run in a window

	args func(j job) []string
	// env is added to the environment of a run.
	env   []string
	stdin func(prompt string) []byte
	event func(line []byte, o *outcome)
	// answerFile names a file in the work folder the CLI writes its final
	// answer to, when it does.
	answerFile string
}

var clis = []*cli{claude, codex, antigravity}

func find(name string) *cli {
	for _, c := range clis {
		if c.name == name {
			return c
		}
	}
	return nil
}

// Providers describes the supported CLIs for the provider list.
func Providers() []providers.Info {
	out := make([]providers.Info, len(clis))
	for i, c := range clis {
		out[i] = providers.LocalInfo(c.name, c.label, c.window)
	}
	return out
}

// Runner runs the CLIs. The zero value is not usable: Work must be set.
type Runner struct {
	// Work is the folder under which each run gets a temporary folder of
	// its own, removed when the run ends.
	Work string
	// Timeout bounds one run; 0 means 20 minutes.
	Timeout time.Duration
	// Paths, for tests, names the program to run for a CLI instead of
	// looking it up.
	Paths map[string]string
}

const (
	defaultTimeout = 20 * time.Minute
	// queryTimeout bounds a version or sign-in status query.
	queryTimeout = 20 * time.Second
)

// ErrUnknown is the answer for a name that is not a supported CLI.
var ErrUnknown = errors.New("localcli: no such CLI")

// errMissing: the CLI is not installed, or not where it can be found.
var errMissing = errors.New("localcli: the CLI was not found")

// lookPath finds the CLI's program.
func (r *Runner) lookPath(c *cli) (string, error) {
	if p, ok := r.Paths[c.name]; ok {
		if _, err := os.Stat(p); err != nil {
			return "", errMissing
		}
		return p, nil
	}
	if p, err := exec.LookPath(c.program); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{".exe", ".cmd", ".bat"}
	}
	for _, dir := range c.dirs(home) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		for _, ext := range exts {
			p := filepath.Join(dir, c.program+ext)
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0) {
				return p, nil
			}
		}
	}
	return "", errMissing
}

// batch reports whether the program is a Windows batch file (what npm
// installs), which cmd.exe reads its arguments again for.
func batch(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".cmd" || ext == ".bat"
}

// Login is whether a CLI is signed in, as the CLI itself reports it.
type Login struct {
	// State is "signed_in", "signed_out" or "unknown" (the CLI cannot say,
	// for example an older version without the command).
	State string `json:"state"`
	// Method is "subscription", "api_key", "other" or "" when not known.
	Method string `json:"method,omitempty"`
}

// Status is what the settings screen shows about one CLI.
type Status struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	Login     Login  `json:"login"`
	// LoginCommand is the CLI's own sign-in command, for the user to type
	// in a terminal when no window can be opened for it.
	LoginCommand string `json:"login_command"`
}

// Statuses asks every supported CLI for its version and sign-in, at once.
func (r *Runner) Statuses(ctx context.Context) []Status {
	out := make([]Status, len(clis))
	var wg sync.WaitGroup
	for i, c := range clis {
		wg.Go(func() { out[i] = r.status(ctx, c) })
	}
	wg.Wait()
	return out
}

func (r *Runner) status(ctx context.Context, c *cli) Status {
	s := Status{Name: c.name, Label: c.label, Login: Login{State: "unknown"}, LoginCommand: strings.Join(append([]string{c.program}, c.loginArgs...), " ")}
	path, err := r.lookPath(c)
	if err != nil {
		return s
	}
	s.Installed = true
	if out, _, err := query(ctx, path, "--version"); err == nil {
		s.Version = cleanVersion(out)
	}
	out, exit, err := query(ctx, path, c.statusArgs...)
	if err == nil || exit > 0 {
		s.Login = c.readStatus(exit, out)
	}
	return s
}

// query runs a short command of the CLI and returns its standard output and
// exit code. exit is -1 when the program did not run to an end.
func query(ctx context.Context, path string, args ...string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var stdout bytes.Buffer
	err := run(ctx, process{path: path, args: args, dir: os.TempDir(), stdout: &limited{w: &stdout, left: 1 << 16}})
	var exit *exec.ExitError
	switch {
	case err == nil:
		return stdout.Bytes(), 0, nil
	case errors.As(err, &exit):
		return stdout.Bytes(), exit.ExitCode(), err
	}
	return nil, -1, err
}

// cleanVersion keeps the first line of a version output, in characters that
// are safe to show.
func cleanVersion(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	line = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune(" ._-+()", r):
			return r
		}
		return -1
	}, line)
	if len(line) > 80 {
		line = line[:80]
	}
	return strings.TrimSpace(line)
}

// ErrNoWindow: this system has no way to open a terminal window for the
// CLI's sign-in; the user types LoginCommand in a terminal instead.
var ErrNoWindow = errors.New("localcli: no terminal window can be opened here")

// OpenLogin opens the CLI's own sign-in in a terminal window of its own and
// returns at once. The user signs in there; the app sees nothing of it.
func (r *Runner) OpenLogin(name string) error {
	c := find(name)
	if c == nil {
		return ErrUnknown
	}
	path, err := r.lookPath(c)
	if err != nil {
		return err
	}
	return openWindow(path, c.loginArgs)
}

// IsMissing reports whether err means the CLI is not installed.
func IsMissing(err error) bool { return errors.Is(err, errMissing) }

// environment is the CLI's environment: the user's, without the app's own
// settings.
func environment() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "MENTORA_") {
			env = append(env, kv)
		}
	}
	return env
}

// jsonField reads one top-level string field of a JSON object, or "".
func jsonField(raw []byte, name string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	var s string
	_ = json.Unmarshal(m[name], &s)
	return s
}
