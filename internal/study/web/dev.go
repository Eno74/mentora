//go:build dev

package web

import (
	"log"
	"net"
	"net/http"
	"strings"
)

// This file exists only in a build made with -tags dev. A normal build does
// not compile it, so the route below is not in a production binary at all;
// there is no setting that could turn it on.

func init() { devRoutes = registerDevRoutes }

func registerDevRoutes(s *Server, mux *http.ServeMux) {
	log.Print("DEV BUILD: test login without Google is enabled at POST /api/dev/login. Never deploy this binary.")
	mux.HandleFunc("POST /api/dev/login", s.devLogin)
}

// devLogin signs in as any allowlisted address without Google, for local
// testing. Even in a dev build it answers only a browser on the same machine
// talking to the server directly: a request relayed by a tunnel or proxy
// carries a forwarding header or a public Host and is refused.
func (s *Server) devLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !directLocal(r) {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email == "" || !s.cfg.Allowed.Permits(email) {
		writeError(w, http.StatusForbidden, "not_allowed", "This address is not on the allowlist.")
		return
	}
	if err := s.startSession(w, r, "dev:"+email, email); err != nil {
		fail(w, "dev login", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func directLocal(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !isLoopback(peer) {
		return false
	}
	for _, name := range []string{"CF-Connecting-IP", "CF-Ray", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-IP", "Forwarded", "Via"} {
		if r.Header.Get(name) != "" {
			return false
		}
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		host = h
	}
	return host == "localhost" || isLoopback(host)
}
