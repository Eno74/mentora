package localcli

import "strings"

// Codes of a failed run, as a job stores them (agent.Describer).
const (
	codeMissing  = "cli_missing"   // not installed, or not found
	codeLogin    = "cli_login"     // not signed in, or the sign-in expired
	codeLimit    = "cli_limit"     // the plan's usage limit or a rate limit
	codeFailed   = "cli_failed"    // any other failure of the CLI
	codeNoResult = "cli_no_result" // ran, but gave no result of the required form
)

// Error is a run that failed for a reason of the CLI. Its text never holds
// what the CLI printed: that goes to the log only.
type Error struct {
	CLI  string
	Code string
	Exit int // exit code of the program, 0 when it did not say
}

func (e *Error) Error() string { return "localcli: " + e.CLI + ": " + e.Code }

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
	}
	return codeFailed, "The AI CLI stopped with an error."
}

// Words of the supported CLIs' messages (their error references, 2026-12-11)
// for a usage limit and for a missing or expired sign-in. Limits are looked
// for first: "Login reached its time limit" is a sign-in, and has no word of
// these.
var (
	limitWords = []string{"usage limit", "hit your", "rate limit", "rate_limit", "rate-limit", "quota", "429",
		"too many requests", "credit balance", "out of credits", "billing", "resource_exhausted", "resource exhausted", "spend limit"}
	loginWords = []string{"/login", "not logged in", "log in", "logged out", "login", "sign in", "signed out", "sign-in",
		"authenticat", "unauthorized", "401", "token has expired", "token expired", "credentials", "re-auth"}
)

// classify names the reason of a failure from what the CLI said.
func classify(text string) string {
	text = strings.ToLower(text)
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
