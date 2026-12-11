package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"harness/internal/study/store"
)

const (
	// The __Host- prefix makes the browser accept the cookie only with Secure,
	// Path=/ and no Domain, so no sibling site of the domain can set or read it.
	sessionCookie = "__Host-study_session"
	oauthCookie   = "__Host-study_oauth"

	sessionTTL        = 30 * 24 * time.Hour
	sessionRenewBelow = 15 * 24 * time.Hour
	// sessionMaxAge bounds renewal, so a stolen or forgotten session cannot live forever.
	sessionMaxAge = 90 * 24 * time.Hour
	oauthTTL      = 10 * time.Minute

	csrfHeader = "X-CSRF-Token"
)

// Google is the OAuth client used for sign-in. Only the address and the
// subject of the account are asked for.
type Google struct {
	ClientID     string
	ClientSecret string
	// The endpoints are fixed in DefaultGoogle; tests point them at a local server.
	AuthURL     string
	TokenURL    string
	UserinfoURL string
}

// DefaultGoogle returns the client with Google's endpoints.
func DefaultGoogle(clientID, clientSecret string) Google {
	return Google{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:     "https://oauth2.googleapis.com/token",
		UserinfoURL:  "https://openidconnect.googleapis.com/v1/userinfo",
	}
}

func (g Google) configured() bool { return g.ClientID != "" && g.ClientSecret != "" }

func (s *Server) redirectURL() string { return s.origin + "/api/auth/callback" }

func setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}

// randomToken returns 256 random bits, URL-safe.
func randomToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("web: secure random source unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// login sends the browser to Google with a state value and a PKCE challenge,
// both remembered in a short-lived cookie.
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.cfg.Google.configured() {
		writeError(w, http.StatusServiceUnavailable, "login_unavailable", "Google sign-in is not configured.")
		return
	}
	state, verifier := randomToken(), randomToken()
	challenge := sha256.Sum256([]byte(verifier))
	u, err := url.Parse(s.cfg.Google.AuthURL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
		return
	}
	q := u.Query()
	for key, value := range map[string]string{
		"client_id": s.cfg.Google.ClientID, "redirect_uri": s.redirectURL(),
		"response_type": "code", "scope": "openid email", "prompt": "select_account", "state": state,
		"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
	} {
		q.Set(key, value)
	}
	u.RawQuery = q.Encode()
	setCookie(w, oauthCookie, state+"."+verifier, int(oauthTTL.Seconds()))
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

// callback finishes the sign-in. Every failure goes back to the page with a
// reason code and nothing else; details are logged without account data.
func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	setCookie(w, oauthCookie, "", -1)
	back := func(result string) { http.Redirect(w, r, "/?login="+result, http.StatusSeeOther) }
	if !s.cfg.Google.configured() {
		back("failed")
		return
	}
	q := r.URL.Query()
	if reason := q.Get("error"); reason != "" {
		if reason == "access_denied" {
			back("denied")
		} else {
			back("failed")
		}
		return
	}
	cookie, err := r.Cookie(oauthCookie)
	if err != nil {
		back("failed")
		return
	}
	state, verifier, ok := strings.Cut(cookie.Value, ".")
	if !ok || len(state) != 43 || len(verifier) != 43 || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 || q.Get("code") == "" {
		back("failed")
		return
	}
	email, subject, err := s.googleAccount(r, q.Get("code"), verifier)
	if err != nil {
		log.Printf("web: google sign-in: %v", err)
		back("failed")
		return
	}
	if !s.cfg.Allowed.Permits(email) {
		log.Print("web: google sign-in: account not on the allowlist")
		back("not_allowed")
		return
	}
	if err := s.startSession(w, r, subject, email); err != nil {
		log.Printf("web: google sign-in: start session: %v", err)
		back("failed")
		return
	}
	back("ok")
}

// googleAccount exchanges the authorization code and returns the verified
// email and the subject of the account. Its errors name the step only.
func (s *Server) googleAccount(r *http.Request, code, verifier string) (email, subject string, err error) {
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {s.cfg.Google.ClientID}, "client_secret": {s.cfg.Google.ClientSecret}, "redirect_uri": {s.redirectURL()},
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, s.cfg.Google.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", errors.New("token request could not be built")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := s.googleJSON(req, &token); err != nil || token.AccessToken == "" {
		return "", "", errors.New("token exchange failed")
	}
	req, err = http.NewRequestWithContext(r.Context(), http.MethodGet, s.cfg.Google.UserinfoURL, nil)
	if err != nil {
		return "", "", errors.New("userinfo request could not be built")
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	var user struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := s.googleJSON(req, &user); err != nil || user.Sub == "" || user.Email == "" || !user.EmailVerified {
		return "", "", errors.New("userinfo missing or email not verified")
	}
	return strings.ToLower(user.Email), user.Sub, nil
}

func (s *Server) googleJSON(req *http.Request, v any) error {
	resp, err := s.google.Do(req)
	if err != nil {
		return errors.New("request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("unexpected status")
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(v)
}

// startSession signs the account in: it ends the session the browser had, if
// any, and sets the cookie of a new one.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, subject, email string) error {
	user, err := s.svc.Store.SignIn(r.Context(), subject, email)
	if err != nil {
		return err
	}
	return s.beginSession(w, r, user.ID)
}

// beginSession replaces the browser's session, if any, with a new one of userID.
func (s *Server) beginSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	if old, err := r.Cookie(sessionCookie); err == nil {
		_ = s.svc.Store.EndSession(r.Context(), old.Value)
	}
	token, err := s.svc.Store.NewSession(r.Context(), userID, sessionTTL)
	if err != nil {
		return err
	}
	setCookie(w, sessionCookie, token, int(sessionTTL.Seconds()))
	return nil
}

// csrfToken is bound to the session without being stored: only a holder of the
// session cookie value can compute it, and page script cannot read that cookie.
func csrfToken(session string) string {
	mac := hmac.New(sha256.New, []byte(session))
	mac.Write([]byte("study-csrf-v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// account is the signed-in user of a request. us is the only way a handler
// reaches data, and it reaches this user's only.
type account struct {
	user  store.User
	us    *store.UserStore
	token string // session cookie value
}

// authed resolves the session, re-checks the allowlist, and on a
// state-changing request demands the session's CSRF token.
func (s *Server) authed(h func(http.ResponseWriter, *http.Request, account)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "login_required", "Sign in first.")
			return
		}
		session, err := s.svc.Store.Session(r.Context(), cookie.Value)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "login_required", "Sign in first.")
			return
		}
		if err != nil {
			fail(w, "read session", err)
			return
		}
		// An account taken off the allowlist loses access at once, not when its
		// session runs out.
		if !s.cfg.Allowed.Permits(session.User.Email) {
			_ = s.svc.Store.EndSession(r.Context(), cookie.Value)
			setCookie(w, sessionCookie, "", -1)
			writeError(w, http.StatusUnauthorized, "login_required", "Sign in first.")
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
		default:
			sent := r.Header.Get(csrfHeader)
			if subtle.ConstantTimeCompare([]byte(sent), []byte(csrfToken(cookie.Value))) != 1 {
				writeError(w, http.StatusForbidden, "csrf", "Missing or wrong CSRF token.")
				return
			}
		}
		now := time.Now().UnixMilli()
		renewed := min(now+sessionTTL.Milliseconds(), session.CreatedAt+sessionMaxAge.Milliseconds())
		if session.ExpiresAt-now < sessionRenewBelow.Milliseconds() && renewed > session.ExpiresAt {
			if err := s.svc.Store.ExtendSession(r.Context(), cookie.Value, renewed); err != nil {
				fail(w, "renew session", err)
				return
			}
			setCookie(w, sessionCookie, cookie.Value, int((renewed-now)/1000))
		}
		h(w, r, account{user: session.User, us: s.svc.Store.ForUser(session.User.ID), token: cookie.Value})
	}
}

func (s *Server) me(w http.ResponseWriter, _ *http.Request, a account) {
	writeJSON(w, http.StatusOK, struct {
		ID    int64  `json:"id"`
		Email string `json:"email"`
		CSRF  string `json:"csrf"`
	}{a.user.ID, a.user.Email, csrfToken(a.token)})
}

// logout ends the browser's session. It needs no CSRF token: the worst a
// forged call does is sign the user out, and guard already refuses other sites.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := s.svc.Store.EndSession(r.Context(), cookie.Value); err != nil {
			fail(w, "end session", err)
			return
		}
	}
	setCookie(w, sessionCookie, "", -1)
	w.WriteHeader(http.StatusNoContent)
}
