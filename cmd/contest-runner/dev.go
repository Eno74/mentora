//go:build dev

package main

import (
	"context"
	"fmt"
	"log"
	"net/netip"
	"os"
	"strings"

	"harness/internal/agent"
	"harness/internal/contest"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/safefetch"
)

// This file exists only in a build made with -tags dev. It lets the whole
// runner be driven on a developer's machine: a model that needs no account,
// and pages served from loopback.
//
//	CONTEST_DEV_FAKE_BACKEND=1        replace the Claude CLI with a fake model
//	CONTEST_DEV_LOOPBACK=127.0.0.1:P  let the fetcher read this one loopback address
func devSetup(r *contest.Runner, deny []string) error {
	log.Print("DEV BUILD: dev-only switches are available. Never deploy this binary.")
	if os.Getenv("CONTEST_DEV_FAKE_BACKEND") == "1" {
		r.Primary = contest.Backend{Name: "fake", Model: "fake-1", Provider: fakeModel(), Images: true}
		r.Login = nil
	}
	if v := os.Getenv("CONTEST_DEV_LOOPBACK"); v != "" {
		addr, err := netip.ParseAddrPort(v)
		if err != nil {
			return fmt.Errorf("CONTEST_DEV_LOOPBACK: %w", err)
		}
		r.NewFetcher = func() *safefetch.Fetcher {
			f := safefetch.New(contest.FetchOptions(deny))
			if err := f.AllowLoopbackForDev(addr); err != nil {
				log.Fatalf("contest-runner: %v", err)
			}
			return f
		}
	}
	return nil
}

// fakeModel writes a brief by copying lines of what it was given, so what
// reaches the dashboard came through the real fetching and extraction.
func fakeModel() llm.Provider {
	return fake.Func(func(_ context.Context, req llm.Request) (*llm.Response, error) {
		first := req.Messages[0]
		var lines []string
		for _, line := range strings.Split(first.Text, "\n") {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "- ") {
				lines = append(lines, line)
			}
		}
		summary := fmt.Sprintf("> 개발용 가짜 모델이 읽은 줄을 그대로 옮긴 것입니다. 실제 요약이 아닙니다.\n\n받은 그림: %d개\n\n", len(first.Images))
		for _, line := range lines[:min(len(lines), 25)] {
			summary += "- " + line + "\n"
		}
		return fake.Reply("", fake.Call("submit", agent.SubmitTool, map[string]any{
			"summary_md":   summary,
			"eligibility":  "",
			"deadline":     "",
			"requirements": []string{},
			"judging":      "",
			"draft_md":     "",
		})), nil
	})
}
