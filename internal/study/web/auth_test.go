package web

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// google is a stand-in for Google's token and userinfo endpoints.
type google struct {
	*httptest.Server
	account   map[string]any // what userinfo answers
	tokenForm url.Values     // the last token request
}

func fakeGoogle(t *testing.T, account map[string]any) *google {
	t.Helper()
	g := &google{account: account}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			g.tokenForm = r.PostForm
			if r.PostForm.Get("code") != "good-code" {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "access-token-1"})
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer access-token-1" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(g.account)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.Close)
	return g
}

func (g *google) config() Google {
	return Google{ClientID: "client-id", ClientSecret: "client-secret", AuthURL: g.URL + "/auth", TokenURL: g.URL + "/token", UserinfoURL: g.URL + "/userinfo"}
}

func withGoogle(g *google) func(*options) {
	return func(o *options) { o.google = g.config() }
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// startLogin runs /api/auth/login and returns Google's query and the OAuth cookie.
func startLogin(t *testing.T, e *env) (url.Values, *http.Cookie) {
	t.Helper()
	rec := newRecorder(e, httptest.NewRequest(http.MethodGet, "/api/auth/login", nil))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	target, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	cookie := cookieNamed(rec, oauthCookie)
	if cookie == nil {
		t.Fatal("login set no OAuth cookie")
	}
	return target.Query(), cookie
}

func finishLogin(e *env, cookie *http.Cookie, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/auth/callback?"+query, nil)
	if cookie != nil {
		req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	}
	return newRecorder(e, req)
}

func TestGoogleSignInCreatesASession(t *testing.T) {
	g := fakeGoogle(t, map[string]any{"sub": "g-123", "email": "Alice@Example.com", "email_verified": true})
	e := newEnv(t, withGoogle(g))
	q, oauth := startLogin(t, e)
	if q.Get("client_id") != "client-id" || q.Get("redirect_uri") != testOrigin+"/api/auth/callback" || q.Get("scope") != "openid email" || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorization request: %v", q)
	}
	rec := finishLogin(e, oauth, "code=good-code&state="+q.Get("state"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?login=ok" {
		t.Fatalf("callback: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	// PKCE: the verifier sent to the token endpoint hashes to the challenge sent to the browser.
	sum := sha256.Sum256([]byte(g.tokenForm.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != q.Get("code_challenge") || g.tokenForm.Get("redirect_uri") != testOrigin+"/api/auth/callback" {
		t.Fatalf("token request: %v", g.tokenForm)
	}
	session := cookieNamed(rec, sessionCookie)
	if session == nil || !session.Secure || !session.HttpOnly || session.SameSite != http.SameSiteLaxMode || session.Path != "/" || session.Domain != "" || !strings.HasPrefix(session.Name, "__Host-") {
		t.Fatalf("session cookie: %+v", session)
	}
	c := &client{e: e, cookie: session.Value}
	me := expect[struct {
		Email string `json:"email"`
		CSRF  string `json:"csrf"`
	}](t, c.do(http.MethodGet, "/api/auth/me", nil), http.StatusOK)
	if me.Email != "alice@example.com" || me.CSRF == "" || me.CSRF == session.Value {
		t.Fatalf("me: %+v", me)
	}
}

func TestGoogleSignInRefusals(t *testing.T) {
	cases := []struct {
		name    string
		account map[string]any
		query   func(state string) string
		cookie  bool
		want    string
	}{
		{"account not on the allowlist", map[string]any{"sub": "g-9", "email": "mallory@example.com", "email_verified": true}, func(s string) string { return "code=good-code&state=" + s }, true, "not_allowed"},
		{"email not verified", map[string]any{"sub": "g-1", "email": "alice@example.com", "email_verified": false}, func(s string) string { return "code=good-code&state=" + s }, true, "failed"},
		{"state from another browser", map[string]any{"sub": "g-1", "email": "alice@example.com", "email_verified": true}, func(string) string { return "code=good-code&state=" + strings.Repeat("A", 43) }, true, "failed"},
		{"no OAuth cookie", map[string]any{"sub": "g-1", "email": "alice@example.com", "email_verified": true}, func(s string) string { return "code=good-code&state=" + s }, false, "failed"},
		{"code Google rejects", map[string]any{"sub": "g-1", "email": "alice@example.com", "email_verified": true}, func(s string) string { return "code=stolen&state=" + s }, true, "failed"},
		{"consent declined", map[string]any{"sub": "g-1", "email": "alice@example.com", "email_verified": true}, func(s string) string { return "error=access_denied&state=" + s }, true, "denied"},
	}
	for _, c := range cases {
		e := newEnv(t, withGoogle(fakeGoogle(t, c.account)))
		q, oauth := startLogin(t, e)
		if !c.cookie {
			oauth = nil
		}
		rec := finishLogin(e, oauth, c.query(q.Get("state")))
		if got := rec.Header().Get("Location"); got != "/?login="+c.want {
			t.Errorf("%s: redirected to %q, want login=%s", c.name, got, c.want)
		}
		if session := cookieNamed(rec, sessionCookie); session != nil && session.Value != "" {
			t.Errorf("%s: a session was started", c.name)
		}
		var users int
		if err := e.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil || users != 0 {
			t.Errorf("%s: %d accounts exist after a refused sign-in (err %v)", c.name, users, err)
		}
	}
}

func TestSessionEndsOnLogoutExpiryAndRemovalFromTheAllowlist(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	expect[struct{}](t, alice.do(http.MethodPost, "/api/auth/logout", nil), http.StatusNoContent)
	refused(t, "after logout", alice.do(http.MethodGet, "/api/courses", nil), http.StatusUnauthorized, "login_required")

	alice = e.signIn("alice@example.com")
	if _, err := e.db.Exec(`UPDATE sessions SET expires_at = 1`); err != nil {
		t.Fatal(err)
	}
	refused(t, "expired session", alice.do(http.MethodGet, "/api/courses", nil), http.StatusUnauthorized, "login_required")
	var left int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&left); err != nil || left != 0 {
		t.Errorf("an expired session stays in the table: %d (err %v)", left, err)
	}

	// A session that was valid when it started ends when its account leaves the list.
	e = newEnv(t, func(o *options) { o.allowed = "bob@example.com" })
	carol, err := e.svc.Store.SignIn(context.Background(), "g-carol", "carol@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, err := e.svc.Store.NewSession(context.Background(), carol.ID, sessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	stale := &client{e: e, cookie: token, csrf: csrfToken(token)}
	refused(t, "account no longer allowed", stale.do(http.MethodGet, "/api/courses", nil), http.StatusUnauthorized, "login_required")
}

func TestAllowlist(t *testing.T) {
	list := ParseAllowlist(" Alice@Example.com ,bob@example.com,, ")
	for email, want := range map[string]bool{"alice@example.com": true, "ALICE@example.com": true, "bob@example.com": true, "carol@example.com": false, "": false, "*": false} {
		if list.Permits(email) != want {
			t.Errorf("%q: permitted=%v", email, !want)
		}
	}
	if !ParseAllowlist("*").Permits("anyone@example.org") {
		t.Error(`"*" does not open the service to everyone`)
	}
	if empty := ParseAllowlist(""); !empty.Empty() || empty.Permits("alice@example.com") {
		t.Error("an empty list lets someone in")
	}
}

// A state-changing request must come from the service's own page and carry the
// token of the session it uses.
func TestCSRF(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	post := func(mod func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/courses", strings.NewReader(`{"name":"Planted"}`))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: alice.cookie})
		mod(req)
		return newRecorder(e, req)
	}
	cases := []struct {
		name   string
		mod    func(*http.Request)
		status int
		code   string
	}{
		{"form on another site", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, http.StatusForbidden, "cross_origin"},
		{"sibling site of the same domain", func(r *http.Request) { r.Header.Set("Origin", "https://dash.study.test") }, http.StatusForbidden, "cross_origin"},
		{"same host over http", func(r *http.Request) { r.Header.Set("Origin", "http://study.test") }, http.StatusForbidden, "cross_origin"},
		{"no Origin and no fetch metadata", func(*http.Request) {}, http.StatusForbidden, "cross_origin"},
		{"cross-site fetch metadata", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, http.StatusForbidden, "cross_origin"},
		{"same origin without the token", func(r *http.Request) { r.Header.Set("Origin", testOrigin) }, http.StatusForbidden, "csrf"},
		{"same origin with another session's token", func(r *http.Request) {
			r.Header.Set("Origin", testOrigin)
			r.Header.Set(csrfHeader, bob.csrf)
		}, http.StatusForbidden, "csrf"},
		{"same origin with the token", func(r *http.Request) {
			r.Header.Set("Origin", testOrigin)
			r.Header.Set(csrfHeader, alice.csrf)
		}, http.StatusCreated, ""},
		{"same-origin fetch metadata with the token", func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set(csrfHeader, alice.csrf)
		}, http.StatusCreated, ""},
	}
	for _, c := range cases {
		rec := post(c.mod)
		var body errorBody
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != c.status || (c.code != "" && body.Code != c.code) {
			t.Errorf("%s: %d %q, want %d %q", c.name, rec.Code, body.Code, c.status, c.code)
		}
	}
	courses := expect[[]courseView](t, alice.do(http.MethodGet, "/api/courses", nil), http.StatusOK)
	if len(courses) != 2 {
		t.Errorf("%d courses exist, want the 2 from the accepted requests", len(courses))
	}
}

func TestEveryAnswerCarriesTheSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/", "/api/config", "/api/courses", "/api/nothing-here"} {
		h := newRecorder(e, httptest.NewRequest(http.MethodGet, path, nil)).Header()
		csp := h.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "frame-ancestors 'none'", "object-src 'none'", "base-uri 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: policy %q lacks %q", path, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "http") {
			t.Errorf("%s: policy %q lets in inline script or another origin", path, csp)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: headers %v", path, h)
		}
	}
}

// The test login is compiled only into a dev build (see dev.go). This test
// runs in the default build and pins that the route is absent there.
func TestDevLoginDoesNotExistInANormalBuild(t *testing.T) {
	if devRoutes != nil {
		t.Skip("dev build")
	}
	e := newEnv(t)
	req := httptest.NewRequest(http.MethodPost, "/api/dev/login", strings.NewReader(`{"email":"alice@example.com"}`))
	req.Header.Set("Origin", testOrigin)
	req.RemoteAddr = "127.0.0.1:50000"
	rec := newRecorder(e, req)
	if rec.Code != http.StatusNotFound || cookieNamed(rec, sessionCookie) != nil {
		t.Fatalf("POST /api/dev/login: %d", rec.Code)
	}
	config := expect[struct {
		DevLogin bool `json:"dev_login"`
	}](t, newRecorder(e, httptest.NewRequest(http.MethodGet, "/api/config", nil)), http.StatusOK)
	if config.DevLogin {
		t.Fatal("the page is told a test login exists")
	}
}
