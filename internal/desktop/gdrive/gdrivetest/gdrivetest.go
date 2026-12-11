// Package gdrivetest is a stand-in for Google's OAuth and Drive endpoints, in
// memory, for tests. It implements what package gdrive calls and checks what
// Google checks: the client, PKCE, the redirect address and access tokens.
package gdrivetest

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/desktop/gdrive"
)

const (
	ClientID     = "test-client.apps.googleusercontent.com"
	ClientSecret = "test-client-secret"
)

type grant struct {
	challenge, redirect, scope string
}

type upload struct {
	id   string // the file an update replaces; "" for a new file
	meta gdrive.File
}

// Server is the fake. Lock mu to read its fields while it serves.
type Server struct {
	*httptest.Server
	t *testing.T

	mu sync.Mutex
	// Grant is the scope the consent screen grants; Google's default is the
	// app's whole request.
	Grant   string
	codes   map[string]grant
	refresh map[string]bool
	access  map[string]bool
	// Revoked lists the refresh tokens revoked through the revoke endpoint.
	Revoked []string
	files   map[string]*file
	uploads map[string]upload
	clock   int
}

type file struct {
	gdrive.File
	content []byte
}

// New starts the fake; it stops when the test ends.
func New(t *testing.T) *Server {
	s := &Server{
		t: t, Grant: gdrive.Scope, codes: map[string]grant{}, refresh: map[string]bool{}, access: map[string]bool{},
		files: map[string]*file{}, uploads: map[string]upload{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", s.token)
	mux.HandleFunc("POST /revoke", s.revoke)
	mux.HandleFunc("GET /drive/v3/files", s.authed(s.list))
	mux.HandleFunc("POST /drive/v3/files", s.authed(s.createFolder))
	mux.HandleFunc("GET /drive/v3/files/{id}", s.authed(s.get))
	mux.HandleFunc("PATCH /drive/v3/files/{id}", s.authed(s.patch))
	mux.HandleFunc("POST /drive/v3/files/{id}/copy", s.authed(s.copy))
	mux.HandleFunc("POST /upload/drive/v3/files", s.authed(s.startUpload))
	mux.HandleFunc("PATCH /upload/drive/v3/files/{id}", s.authed(s.startUpload))
	mux.HandleFunc("PUT /upload/drive/v3/files", s.authed(s.finishUpload))
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// OAuth returns a client of the fake.
func (s *Server) OAuth() gdrive.OAuth {
	return gdrive.OAuth{
		ClientID: ClientID, ClientSecret: ClientSecret,
		AuthURL: s.URL + "/auth", TokenURL: s.URL + "/token", RevokeURL: s.URL + "/revoke",
		HTTP: s.Client(),
	}
}

// NewDrive is gdrive.NewDrive for the fake.
func (s *Server) NewDrive(token func(context.Context) (string, error)) *gdrive.Drive {
	return &gdrive.Drive{HTTP: s.Client(), API: s.URL + "/drive/v3", Upload: s.URL + "/upload/drive/v3", Token: token}
}

func random() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Consent plays the user on Google's consent screen for the sign-in at
// authURL and returns where Google sends the browser back to.
func (s *Server) Consent(authURL string) string {
	s.t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		s.t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != ClientID || q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" || q.Get("scope") != gdrive.Scope {
		s.t.Fatalf("unexpected sign-in request: %s", authURL)
	}
	code := random()
	s.mu.Lock()
	s.codes[code] = grant{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), scope: s.Grant}
	s.mu.Unlock()
	return q.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {q.Get("state")}, "scope": {s.Grant}}.Encode()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("client_id") != ClientID || r.FormValue("client_secret") != ClientSecret {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	scope := gdrive.Scope
	switch r.FormValue("grant_type") {
	case "authorization_code":
		g, ok := s.codes[r.FormValue("code")]
		delete(s.codes, r.FormValue("code"))
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if !ok || g.redirect != r.FormValue("redirect_uri") || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
		refresh := "refresh-" + random()
		s.refresh[refresh] = true
		access := "access-" + random()
		s.access[access] = true
		writeJSON(w, http.StatusOK, map[string]any{"access_token": access, "refresh_token": refresh, "expires_in": 3599, "scope": g.scope, "token_type": "Bearer"})
	case "refresh_token":
		if !s.refresh[r.FormValue("refresh_token")] {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
		access := "access-" + random()
		s.access[access] = true
		writeJSON(w, http.StatusOK, map[string]any{"access_token": access, "expires_in": 3599, "scope": scope, "token_type": "Bearer"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
	}
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token := r.FormValue("token")
	if !s.refresh[token] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_token"})
		return
	}
	delete(s.refresh, token)
	s.Revoked = append(s.Revoked, token)
	w.WriteHeader(http.StatusOK)
}

// RevokeAll makes every refresh token stop working, as revoking the app in
// the Google account does.
func (s *Server) RevokeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refresh = map[string]bool{}
	s.access = map[string]bool{}
}

// RefreshTokens returns the refresh tokens that still work.
func (s *Server) RefreshTokens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for token := range s.refresh {
		out = append(out, token)
	}
	return out
}

func (s *Server) authed(h func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		// The handlers run under the lock.
		s.mu.Lock()
		defer s.mu.Unlock()
		if !ok || !s.access[token] {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{"status": "UNAUTHENTICATED"}})
			return
		}
		h(w, r)
	}
}

func (s *Server) tick() string {
	s.clock++
	return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(s.clock) * time.Second).Format(time.RFC3339)
}

func (s *Server) add(meta gdrive.File, content []byte) *file {
	f := &file{File: meta, content: content}
	f.ID = "f" + random()[:12]
	if len(f.Parents) == 0 {
		f.Parents = []string{"root"}
	}
	f.ModifiedTime = s.tick()
	if f.MimeType != gdrive.FolderType {
		sum := md5.Sum(content)
		f.MD5 = hex.EncodeToString(sum[:])
	}
	s.files[f.ID] = f
	return f
}

var clause = regexp.MustCompile(`^(?:name = ('(?:[^'\\]|\\.)*')|mimeType = ('(?:[^'\\]|\\.)*')|('(?:[^'\\]|\\.)*') in parents|trashed = (false))$`)

func unquote(s string) string {
	return strings.NewReplacer(`\'`, `'`, `\\`, `\`).Replace(s[1 : len(s)-1])
}

// match reports whether f meets the query q, of the forms package gdrive and
// its users write.
func (s *Server) match(q string, f *file) bool {
	for _, part := range strings.Split(q, " and ") {
		m := clause.FindStringSubmatch(part)
		switch {
		case m == nil:
			s.t.Errorf("gdrivetest: query clause %q not understood", part)
			return false
		case m[1] != "" && f.Name != unquote(m[1]):
			return false
		case m[2] != "" && f.MimeType != unquote(m[2]):
			return false
		case m[3] != "" && !slices.Contains(f.Parents, unquote(m[3])):
			return false
		case m[4] != "" && f.Trashed:
			return false
		}
	}
	return true
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	out := []gdrive.File{}
	for _, f := range s.files {
		if s.match(r.URL.Query().Get("q"), f) {
			out = append(out, f.File)
		}
	}
	slices.SortFunc(out, func(a, b gdrive.File) int { return strings.Compare(a.ID, b.ID) })
	writeJSON(w, http.StatusOK, map[string]any{"files": out})
}

func notFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"errors": []map[string]string{{"reason": "notFound"}}}})
}

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
	var meta gdrive.File
	if json.NewDecoder(r.Body).Decode(&meta) != nil || meta.MimeType != gdrive.FolderType {
		writeJSON(w, http.StatusBadRequest, nil)
		return
	}
	writeJSON(w, http.StatusOK, s.add(meta, nil).File)
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	f, ok := s.files[r.PathValue("id")]
	if !ok {
		notFound(w)
		return
	}
	if r.URL.Query().Get("alt") == "media" {
		_, _ = w.Write(f.content)
		return
	}
	writeJSON(w, http.StatusOK, f.File)
}

func (s *Server) patch(w http.ResponseWriter, r *http.Request) {
	f, ok := s.files[r.PathValue("id")]
	if !ok {
		notFound(w)
		return
	}
	var change struct {
		Trashed bool `json:"trashed"`
	}
	if json.NewDecoder(r.Body).Decode(&change) != nil {
		writeJSON(w, http.StatusBadRequest, nil)
		return
	}
	f.Trashed = change.Trashed
	f.ModifiedTime = s.tick()
	writeJSON(w, http.StatusOK, f.File)
}

func (s *Server) copy(w http.ResponseWriter, r *http.Request) {
	f, ok := s.files[r.PathValue("id")]
	if !ok {
		notFound(w)
		return
	}
	var meta gdrive.File
	if json.NewDecoder(r.Body).Decode(&meta) != nil {
		writeJSON(w, http.StatusBadRequest, nil)
		return
	}
	if meta.Name == "" {
		meta.Name = "Copy of " + f.Name
	}
	if len(meta.Parents) == 0 {
		meta.Parents = f.Parents
	}
	meta.AppProperties = f.AppProperties
	writeJSON(w, http.StatusOK, s.add(meta, slices.Clone(f.content)).File)
}

func (s *Server) startUpload(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("uploadType") != "resumable" {
		writeJSON(w, http.StatusBadRequest, nil)
		return
	}
	var meta gdrive.File
	if json.NewDecoder(r.Body).Decode(&meta) != nil {
		writeJSON(w, http.StatusBadRequest, nil)
		return
	}
	id := r.PathValue("id")
	if _, ok := s.files[id]; id != "" && !ok {
		notFound(w)
		return
	}
	session := random()
	s.uploads[session] = upload{id: id, meta: meta}
	w.Header().Set("Location", s.URL+"/upload/drive/v3/files?uploadType=resumable&upload_id="+session)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) finishUpload(w http.ResponseWriter, r *http.Request) {
	session := r.URL.Query().Get("upload_id")
	up, ok := s.uploads[session]
	if !ok {
		notFound(w)
		return
	}
	delete(s.uploads, session)
	content, err := io.ReadAll(r.Body)
	if err != nil || int64(len(content)) != r.ContentLength {
		writeJSON(w, http.StatusBadRequest, nil)
		return
	}
	if up.id == "" {
		writeJSON(w, http.StatusCreated, s.add(up.meta, content).File)
		return
	}
	f := s.files[up.id]
	f.content = content
	sum := md5.Sum(content)
	f.MD5 = hex.EncodeToString(sum[:])
	if up.meta.Name != "" {
		f.Name = up.meta.Name
	}
	if up.meta.AppProperties != nil {
		f.AppProperties = up.meta.AppProperties
	}
	f.ModifiedTime = s.tick()
	writeJSON(w, http.StatusOK, f.File)
}

// Files returns the files in folder parent that are not in the trash, by name.
func (s *Server) Files(parent string) map[string]gdrive.File {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]gdrive.File{}
	for _, f := range s.files {
		if !f.Trashed && slices.Contains(f.Parents, parent) {
			out[f.Name] = f.File
		}
	}
	return out
}

// Content returns a file's content.
func (s *Server) Content(id string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.files[id]
	if !ok {
		s.t.Fatalf("gdrivetest: no file %s", id)
	}
	return slices.Clone(f.content)
}

// Path returns the file at a path of names from the top of My Drive, such as
// "Mentora/materials".
func (s *Server) Path(path string) (gdrive.File, bool) {
	parent := "root"
	var found gdrive.File
	for _, name := range strings.Split(path, "/") {
		f, ok := s.Files(parent)[name]
		if !ok {
			return gdrive.File{}, false
		}
		found, parent = f, f.ID
	}
	return found, true
}

// String helps failure messages.
func (s *Server) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for _, f := range s.files {
		fmt.Fprintf(&b, "%s %q parents=%v trashed=%v\n", f.ID, f.Name, f.Parents, f.Trashed)
	}
	return b.String()
}
