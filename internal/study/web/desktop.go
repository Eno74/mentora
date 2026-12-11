package web

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"harness/internal/study/store"
)

// Desktop makes the server the local backend of the Mentora desktop app
// (cmd/mentora). The app's own window is its only client: the server listens
// on a loopback address, knows one account and has no Google sign-in.
type Desktop struct {
	// User is the one account. Only it may have a session.
	User store.User
	// LaunchToken lets the app's window in, once: the app opens
	// /api/desktop/open?token=<LaunchToken> in its window, which starts a
	// session there and sends the window to the page. Nothing else starts a
	// session.
	LaunchToken string
	// Routes are the app's own endpoints, keyed by pattern, for example
	// "POST /api/desktop/drive/sync". They are served behind the same session
	// and CSRF checks as the rest of the API.
	Routes map[string]http.HandlerFunc
}

// minLaunchToken is the shortest launch token accepted: 128 bits as hex.
const minLaunchToken = 32

func (d *Desktop) check(loopback bool) error {
	if !loopback {
		return errors.New("web: the desktop backend must be served on a loopback address")
	}
	if d.User.ID <= 0 || d.User.Email == "" {
		return errors.New("web: the desktop backend needs its account")
	}
	if len(d.LaunchToken) < minLaunchToken {
		return errors.New("web: the desktop launch token is too short")
	}
	for pattern := range d.Routes {
		method, path, ok := strings.Cut(pattern, " ")
		if !ok || method == "" || !strings.HasPrefix(path, "/api/desktop/") {
			return errors.New("web: a desktop route must be \"METHOD /api/desktop/...\"")
		}
	}
	return nil
}

func (s *Server) desktopRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/desktop/open", limited(s.authLimit, s.desktopOpen))
	for pattern, h := range s.cfg.Desktop.Routes {
		mux.HandleFunc(pattern, s.authed(func(w http.ResponseWriter, r *http.Request, _ account) { h(w, r) }))
	}
}

// desktopOpen starts the window's session with the launch token. The token
// works once: a second use, by anything, finds nothing here.
func (s *Server) desktopOpen(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := r.URL.Query().Get("token")
	s.launchMu.Lock()
	ok := !s.launched && subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.Desktop.LaunchToken)) == 1
	if ok {
		s.launched = true
	}
	s.launchMu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.beginSession(w, r, s.cfg.Desktop.User.ID); err != nil {
		fail(w, "desktop session", err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
