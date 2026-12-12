package llm

import (
	"fmt"
	"regexp"
)

// ErrorKind is the reason a call failed, coarse enough to show a user.
type ErrorKind string

const (
	KindAuth        ErrorKind = "auth"            // key missing, wrong, revoked or expired
	KindPermission  ErrorKind = "permission"      // key is valid but may not use this model
	KindBilling     ErrorKind = "billing"         // out of credit or quota
	KindRateLimit   ErrorKind = "rate_limit"      // too many requests or tokens for now
	KindUnavailable ErrorKind = "unavailable"     // provider overloaded or failing
	KindNotFound    ErrorKind = "model_not_found" // the model ID does not exist for this key
	KindTooLarge    ErrorKind = "too_large"       // request or context larger than the model takes
	KindInvalid     ErrorKind = "invalid_request" // the provider rejected the request shape
	KindNetwork     ErrorKind = "network"         // no usable HTTP response
	KindTimeout     ErrorKind = "timeout"         // the answer did not come within CallTimeout
	KindProtocol    ErrorKind = "protocol"        // a response this code does not understand
)

// Error is a failed provider call. It never carries the upstream response body
// or any request header: providers echo parts of the API key in error text, so
// only the status, a kind and the provider's machine code are kept.
type Error struct {
	Provider string
	Kind     ErrorKind
	Status   int    // HTTP status; 0 when there was no response
	Code     string // provider's error identifier when it is a plain token, else ""
	// Cause is the transport error for KindNetwork. net/http puts the URL in it,
	// never a header, and the URL holds no credential.
	Cause error
}

func (e *Error) Error() string {
	s := e.Provider + ": " + string(e.Kind)
	if e.Status != 0 {
		s += fmt.Sprintf(" (HTTP %d", e.Status)
		if e.Code != "" {
			s += " " + e.Code
		}
		s += ")"
	} else if e.Code != "" {
		s += " (" + e.Code + ")"
	}
	if e.Cause != nil {
		s += ": " + e.Cause.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Cause }

var codePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// SafeCode keeps a provider's error identifier only when it is a plain token.
// Anything else (free text that may quote the request) becomes "".
func SafeCode(s string) string {
	if codePattern.MatchString(s) {
		return s
	}
	return ""
}

// KindForStatus maps an HTTP status to a kind the way both supported APIs use
// them. Providers refine the result with their own error codes.
func KindForStatus(status int) ErrorKind {
	switch {
	case status == 401:
		return KindAuth
	case status == 402:
		return KindBilling
	case status == 403:
		return KindPermission
	case status == 404:
		return KindNotFound
	case status == 413:
		return KindTooLarge
	case status == 429:
		return KindRateLimit
	case status == 408, status >= 500:
		return KindUnavailable
	case status >= 400:
		return KindInvalid
	}
	return KindProtocol
}
