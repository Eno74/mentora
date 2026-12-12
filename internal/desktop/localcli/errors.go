package localcli

import (
	"strings"

	"harness/internal/agent"
)

// Codes of a failed run, as a job stores them (agent.Describer).
const (
	codeMissing  = "cli_missing"   // not installed, or not found
	codeLogin    = "cli_login"     // not signed in, or the sign-in expired
	codeLimit    = "cli_limit"     // the plan's usage limit or a rate limit
	codeFailed   = "cli_failed"    // any other failure of the CLI
	codeNoResult = "cli_no_result" // ran, but gave no result of the required form
	codeOutput   = "output_limit"  // the answer was cut at the model's output limit
)

// Error is a run that failed for a reason of the CLI. Its text never holds
// what the CLI printed: that goes to the log only.
type Error struct {
	CLI  string
	Code string
	Exit int // exit code of the program, 0 when it did not say
}

func (e *Error) Error() string { return "localcli: " + e.CLI + ": " + e.Code }

// Unwrap makes an answer cut at the output limit the same stop as in a run of
// the app's own loop, so the caller can ask for the work in smaller pieces
// (agent.TooLong).
func (e *Error) Unwrap() error {
	if e.Code == codeOutput {
		return &agent.StopError{Reason: agent.ReasonOutput}
	}
	return nil
}

// Describe gives the code and a fixed sentence for the job's owner.
func (e *Error) Describe() (string, string) {
	switch e.Code {
	case codeMissing:
		return e.Code, "The AI CLI is not installed on this computer, or was not found."
	case codeLogin:
		return e.Code, "The AI CLI is not signed in, or its sign-in has expired. Sign in again in the CLI."
	case codeLimit:
		return e.Code, "The AI CLI's plan has reached its usage limit. Try again later."
	case codeNoResult:
		return e.Code, "The AI CLI did not give a result in the required form."
	case codeOutput:
		return e.Code, "The model's answer was cut off at the output limit."
	}
	return codeFailed, "The AI CLI stopped with an error."
}

// Words of the supported CLIs' messages (their error references, 2026-12-11)
// for a usage limit and for a missing or expired sign-in. Limits are looked
// for first: "Login reached its time limit" is a sign-in, and has no word of
// these. An answer cut at the output limit is looked for before both: Claude
// Code says "Claude's response exceeded the 32000 output token maximum"
// (errors reference, 2026-12-12), and the Responses API behind Codex ends
// such an answer as incomplete for "max_output_tokens".
var (
	outputWords = []string{"output token maximum", "max_output_tokens"}
	limitWords  = []string{"usage limit", "hit your", "rate limit", "rate_limit", "rate-limit", "quota", "429",
		"too many requests", "credit balance", "out of credits", "billing", "resource_exhausted", "resource exhausted", "spend limit"}
	loginWords = []string{"/login", "not logged in", "log in", "logged out", "login", "sign in", "signed out", "sign-in",
		"authenticat", "unauthorized", "401", "token has expired", "token expired", "credentials", "re-auth"}
)

// classify names the reason of a failure from what the CLI said.
func classify(text string) string {
	text = strings.ToLower(text)
	for _, w := range outputWords {
		if strings.Contains(text, w) {
			return codeOutput
		}
	}
	for _, w := range limitWords {
		if strings.Contains(text, w) {
			return codeLimit
		}
	}
	for _, w := range loginWords {
		if strings.Contains(text, w) {
			return codeLogin
		}
	}
	return codeFailed
}
