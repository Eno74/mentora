// Package gdrive is the little of Google's API the desktop app uses: sign-in
// for an installed app (system browser, loopback redirect, PKCE) and the Drive
// v3 calls that keep one folder of the app's own files.
package gdrive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Scope gives the app the files it created and nothing else in the account.
// It is a non-sensitive scope, so the OAuth client needs no Google review.
const Scope = "https://www.googleapis.com/auth/drive.file"

// LoginTimeout is how long a sign-in waits for the browser to come back.
const LoginTimeout = 5 * time.Minute

var (
	// ErrDenied: the user cancelled or refused in the browser.
	ErrDenied = errors.New("gdrive: access denied")
	// ErrScope: the user signed in but did not grant access to Drive.
	ErrScope = errors.New("gdrive: drive access not granted")
	// ErrRevoked: the refresh token no longer works (revoked, or expired).
	ErrRevoked = errors.New("gdrive: refresh token revoked or expired")
	// ErrTimeout: the browser did not come back in time.
	ErrTimeout = errors.New("gdrive: sign-in timed out")
)

// OAuth is an OAuth client of the type "Desktop app". Google treats its
// secret as not confidential (it ships inside the app); PKCE and the loopback
// redirect protect the sign-in.
type OAuth struct {
	ClientID     string
	ClientSecret string
	// Endpoints; Google returns Google's, tests point them at a local server.
	AuthURL   string
	TokenURL  string
	RevokeURL string
	HTTP      *http.Client
}

// Google returns the client with Google's endpoints.
func Google(clientID, clientSecret string) OAuth {
	return OAuth{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:     "https://oauth2.googleapis.com/token",
		RevokeURL:    "https://oauth2.googleapis.com/revoke",
		HTTP:         &http.Client{Timeout: 30 * time.Second},
	}
}

// Configured reports whether the build carries a client.
func (o OAuth) Configured() bool { return o.ClientID != "" && o.ClientSecret != "" }

func randomString() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("gdrive: secure random source unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// Login is one sign-in in the system browser. Google sends the browser back
// to a listener on the loopback interface that lives only for this sign-in.
type Login struct {
	// URL is the address to open in the system browser.
	URL string

	oauth    OAuth
	state    string
	verifier string
	redirect string
	server   *http.Server
	once     sync.Once
	done     chan struct{}
	refresh  string
	err      error
}

// StartLogin opens the loopback listener and returns the sign-in. It ends
// with the first answer that carries its state, when ctx ends, or after
// LoginTimeout.
func (o OAuth) StartLogin(ctx context.Context) (*Login, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("gdrive: loopback listener: %w", err)
	}
	l := &Login{
		oauth:    o,
		state:    randomString(),
		verifier: randomString(),
		redirect: "http://127.0.0.1:" + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port) + "/",
		done:     make(chan struct{}),
	}
	challenge := sha256.Sum256([]byte(l.verifier))
	q := url.Values{
		"client_id": {o.ClientID}, "redirect_uri": {l.redirect}, "response_type": {"code"}, "scope": {Scope},
		"state": {l.state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
		// A refresh token, and a new one on every sign-in, so that connecting
		// again after a disconnect works.
		"access_type": {"offline"}, "prompt": {"consent"},
	}
	l.URL = o.AuthURL + "?" + q.Encode()
	l.server = &http.Server{Handler: http.HandlerFunc(l.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = l.server.Serve(ln) }()
	go func() {
		timer := time.NewTimer(LoginTimeout)
		defer timer.Stop()
		select {
		case <-l.done:
		case <-timer.C:
			l.finish("", ErrTimeout)
		case <-ctx.Done():
			l.finish("", ctx.Err())
		}
	}()
	return l, nil
}

// Wait blocks until the sign-in ends and returns the refresh token.
func (l *Login) Wait() (string, error) {
	<-l.done
	return l.refresh, l.err
}

// Cancel ends the sign-in if it is still waiting.
func (l *Login) Cancel() { l.finish("", context.Canceled) }

func (l *Login) finish(refresh string, err error) {
	l.once.Do(func() {
		l.refresh, l.err = refresh, err
		close(l.done)
		// Shutdown waits for the answer being written, so not on this goroutine
		// when it is the handler's own.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = l.server.Shutdown(ctx)
		}()
	})
}

// serve takes Google's redirect. A request without this sign-in's state, from
// whatever else on the machine found the port, is refused and changes nothing.
func (l *Login) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	q := r.URL.Query()
	if r.Method != http.MethodGet || r.URL.Path != "/" || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(l.state)) != 1 {
		http.NotFound(w, r)
		return
	}
	select {
	case <-l.done:
		page(w, http.StatusGone, "이 연결 요청은 이미 끝났습니다. Mentora에서 다시 시도하세요.")
		return
	default:
	}
	if reason := q.Get("error"); reason != "" {
		l.finish("", ErrDenied)
		page(w, http.StatusOK, "Google 드라이브 연결을 취소했습니다. 이 창을 닫고 Mentora로 돌아가세요.")
		return
	}
	refresh, err := l.oauth.exchange(r.Context(), q.Get("code"), l.verifier, l.redirect)
	l.finish(refresh, err)
	switch {
	case err == nil:
		page(w, http.StatusOK, "Google 드라이브를 연결했습니다. 이 창을 닫고 Mentora로 돌아가세요.")
	case errors.Is(err, ErrScope):
		page(w, http.StatusOK, "드라이브 접근을 허용하지 않아 연결하지 못했습니다. Mentora에서 다시 시도하고, 드라이브 항목에 체크하세요.")
	default:
		page(w, http.StatusBadGateway, "Google 드라이브를 연결하지 못했습니다. Mentora에서 다시 시도하세요.")
	}
}

func page(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, "<!doctype html><html lang=\"ko\"><meta charset=\"utf-8\"><title>Mentora</title><p>%s</p></html>", html.EscapeString(message))
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

// exchange trades the authorization code for a refresh token. Google's
// consent screen lets the user leave the Drive box unticked; then the grant
// is of no use and is refused here.
func (o OAuth) exchange(ctx context.Context, code, verifier, redirect string) (string, error) {
	if code == "" {
		return "", errors.New("gdrive: no authorization code")
	}
	tok, err := o.token(ctx, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect},
	})
	if err != nil {
		return "", err
	}
	if tok.RefreshToken == "" {
		return "", errors.New("gdrive: no refresh token in the answer")
	}
	if !slices.Contains(strings.Fields(tok.Scope), Scope) {
		o.Revoke(ctx, tok.RefreshToken)
		return "", ErrScope
	}
	return tok.RefreshToken, nil
}

// AccessToken returns a new access token for a refresh token and when it ends.
func (o OAuth) AccessToken(ctx context.Context, refresh string) (string, time.Time, error) {
	tok, err := o.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	if err != nil {
		return "", time.Time{}, err
	}
	if tok.AccessToken == "" {
		return "", time.Time{}, errors.New("gdrive: no access token in the answer")
	}
	return tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second), nil
}

// token calls the token endpoint. Its errors never carry a token.
func (o OAuth) token(ctx context.Context, form url.Values) (tokenResponse, error) {
	form.Set("client_id", o.ClientID)
	form.Set("client_secret", o.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("gdrive: token request: %w", err)
	}
	defer resp.Body.Close()
	var tok tokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&tok); err != nil {
		return tokenResponse{}, fmt.Errorf("gdrive: token answer %d unreadable", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		if tok.Error == "invalid_grant" && form.Get("grant_type") == "refresh_token" {
			return tokenResponse{}, ErrRevoked
		}
		return tokenResponse{}, fmt.Errorf("gdrive: token answer %d (%s)", resp.StatusCode, tok.Error)
	}
	return tok, nil
}

// Revoke withdraws a refresh token and every access token made from it. It
// reports whether Google confirmed; the caller forgets the token either way.
func (o OAuth) Revoke(ctx context.Context, refresh string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.RevokeURL, strings.NewReader(url.Values{"token": {refresh}}.Encode()))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	// 400 invalid_token: already revoked or expired, which is what was wanted.
	return resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusBadRequest
}
