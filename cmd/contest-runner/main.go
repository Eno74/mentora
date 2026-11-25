// Command contest-runner does one pass over the dashboard's list of contests
// waiting for a brief, writes the briefs, reports its state and exits. A
// systemd timer starts it every few minutes.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"harness/internal/contest"
	"harness/internal/llm/claudecli"
	"harness/internal/safefetch"
)

func main() {
	// A process started to parse one document never gets here: it does that
	// and exits while internal/extract is initialized, before any configuration
	// or secret is read.
	if err := run(); err != nil {
		if errors.Is(err, contest.ErrBusy) {
			log.Print("contest-runner: the previous run is still going; nothing to do")
			return
		}
		log.Fatalf("contest-runner: %v", err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func run() error {
	if err := seal(); err != nil {
		return fmt.Errorf("cannot hide this process from the programs it starts: %w", err)
	}
	// Errors from here name the variable, never its value.
	base := os.Getenv("CONTEST_DASHBOARD_URL")
	dashboard, err := url.Parse(base)
	if err != nil || (dashboard.Scheme != "http" && dashboard.Scheme != "https") || dashboard.Host == "" {
		return errors.New("CONTEST_DASHBOARD_URL must be the dashboard's http(s) address")
	}
	// The same name and value as in the dashboard's own configuration; the
	// owner copies the line. This program never reads the dashboard's files.
	token := os.Getenv("DASHBOARD_RUNNER_TOKEN")
	if len(token) < 32 {
		return errors.New("DASHBOARD_RUNNER_TOKEN is missing or shorter than 32 characters")
	}
	stateDir := envOr("CONTEST_STATE_DIR", "state")
	scratch := filepath.Join(stateDir, "cli-workdir")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return fmt.Errorf("CONTEST_STATE_DIR: %w", err)
	}
	release, err := contest.Lock(filepath.Join(stateDir, "run.lock"))
	if err != nil {
		return err
	}
	defer release()

	// The fetcher never reads the operator's own services, whatever a page
	// links to: not the dashboard by its public name, nor any name listed.
	deny := []string{dashboard.Hostname()}
	for _, host := range strings.Split(os.Getenv("CONTEST_DENY_HOSTS"), ",") {
		if host = strings.TrimSpace(host); host != "" {
			deny = append(deny, host)
		}
	}

	cli := claudecli.New(envOr("CONTEST_CLAUDE_BIN", "claude"), scratch)
	r := &contest.Runner{
		Dashboard: contest.NewClient(base, token),
		Primary: contest.Backend{
			Name:      claudecli.Name,
			Model:     envOr("CONTEST_CLAUDE_MODEL", "sonnet"),
			Provider:  cli,
			Images:    true,
			UsedModel: cli.Model,
		},
		Login:       cli.Login,
		StatePath:   filepath.Join(stateDir, "state.json"),
		NewFetcher:  func() *safefetch.Fetcher { return safefetch.New(contest.FetchOptions(deny)) },
		MaxContests: 3,
		Now:         time.Now,
	}
	// The fallback used to be DeepSeek's own API; a file still naming it would
	// otherwise leave the runner without a fallback and nothing saying why.
	if os.Getenv("CONTEST_DEEPSEEK_API_KEY") != "" || os.Getenv("CONTEST_DEEPSEEK_MODEL") != "" {
		return errors.New("CONTEST_DEEPSEEK_API_KEY and CONTEST_DEEPSEEK_MODEL are no longer read: set CONTEST_FALLBACK_PROVIDER, CONTEST_FALLBACK_API_KEY and CONTEST_FALLBACK_MODEL instead")
	}
	if key := os.Getenv("CONTEST_FALLBACK_API_KEY"); key != "" {
		fallback, err := contest.NewBackend(envOr("CONTEST_FALLBACK_PROVIDER", "deploy"), key, os.Getenv("CONTEST_FALLBACK_MODEL"), nil)
		if err != nil {
			return fmt.Errorf("CONTEST_FALLBACK_PROVIDER: %w", err)
		}
		r.Fallback = fallback
		log.Printf("contest-runner: fallback backend %s, model %s, pictures %t", fallback.Name, fallback.Model, fallback.Images)
	} else {
		log.Print("contest-runner: CONTEST_FALLBACK_API_KEY is empty: there is no fallback backend")
	}
	if err := devSetup(r, deny); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return r.Run(ctx)
}
