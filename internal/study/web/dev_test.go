//go:build dev

package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func devLoginRequest(email string, mod func(*http.Request)) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "http://localhost:8091/api/dev/login", strings.NewReader(`{"email":"`+email+`"}`))
	req.Header.Set("Origin", testOrigin)
	req.RemoteAddr = "127.0.0.1:50000"
	if mod != nil {
		mod(req)
	}
	return req
}

func TestDevLoginSignsInAnAllowlistedAddressFromTheSameMachine(t *testing.T) {
	e := newEnv(t)
	rec := newRecorder(e, devLoginRequest("alice@example.com", nil))
	session := cookieNamed(rec, sessionCookie)
	if rec.Code != http.StatusNoContent || session == nil {
		t.Fatalf("dev login: %d %s", rec.Code, rec.Body.String())
	}
	c := &client{e: e, cookie: session.Value, csrf: csrfToken(session.Value)}
	expect[[]courseView](t, c.do(http.MethodGet, "/api/courses", nil), http.StatusOK)

	refused(t, "address not on the allowlist", newRecorder(e, devLoginRequest("mallory@example.com", nil)), http.StatusForbidden, "not_allowed")
}

// A dev build must still not hand out sessions to the internet if someone puts
// it behind the tunnel by mistake.
func TestDevLoginRefusesAnythingButADirectLocalBrowser(t *testing.T) {
	e := newEnv(t)
	for name, mod := range map[string]func(*http.Request){
		"peer on the network":        func(r *http.Request) { r.RemoteAddr = "100.88.225.9:50000" },
		"relayed by the tunnel":      func(r *http.Request) { r.Header.Set("CF-Connecting-IP", "198.51.100.7") },
		"relayed by a reverse proxy": func(r *http.Request) { r.Header.Set("X-Forwarded-For", "198.51.100.7") },
		"public host name":           func(r *http.Request) { r.Host = "study.eno74.party" },
	} {
		rec := newRecorder(e, devLoginRequest("alice@example.com", mod))
		if rec.Code != http.StatusNotFound || cookieNamed(rec, sessionCookie) != nil {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
}
