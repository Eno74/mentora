//go:build !dev

package main

import "harness/internal/contest"

// devSetup does nothing in a normal build: the backends are the Claude CLI
// and the configured fallback provider, and the fetcher reaches public
// addresses only.
func devSetup(*contest.Runner, []string) error { return nil }
