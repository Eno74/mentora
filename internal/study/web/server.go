// Package web is the HTTP face of the study service: sign-in, the JSON API the
// page calls on its own origin, the token-authenticated widget endpoint, and
// the built page itself.
package web

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"harness/internal/study"
)

// Config is what the server needs besides the service.
type Config struct {
	// PublicURL is the one origin browsers reach the service at, for example
	// https://study.eno74.party. Cross-site checks and the OAuth redirect
	// address are derived from it; the request's Host header is not trusted.
	PublicURL string
	Google    Google
	Allowed   Allowlist
	// WebDir holds the built page (web/dist). Empty serves no page.
	WebDir string
	// Desktop, when set, makes this the local backend of the desktop app
	// instead of the web service (see Desktop). Nil for the web service.
	Desktop *Desktop
}

// Allowlist is the set of Google accounts that may use the service.
type Allowlist struct {
	everyone bool
	emails   map[string]bool
}

// ParseAllowlist reads a comma-separated list of email addresses. "*" alone
// admits every Google account with a verified address. An empty list admits
// nobody.
func ParseAllowlist(s string) Allowlist {
	if strings.TrimSpace(s) == "*" {
		return Allowlist{everyone: true}
	}
	a := Allowlist{emails: map[string]bool{}}
	for _, email := range strings.Split(s, ",") {
		if email = strings.ToLower(strings.TrimSpace(email)); email != "" {
			a.emails[email] = true
		}
	}
	return a
}

func (a Allowlist) Permits(email string) bool {
	return a.everyone || a.emails[strings.ToLower(email)]
}

// Empty reports whether nobody can sign in.
func (a Allowlist) Empty() bool { return !a.everyone && len(a.emails) == 0 }

type Server struct {
	cfg    Config
	origin string // scheme://host[:port] of PublicURL
	host   string // host[:port] of PublicURL
	svc    *study.Service
	google *http.Client

	authLimit   *rateLimiter
	widgetLimit *rateLimiter
	uploadLimit *rateLimiter
	// inboxLimit bounds the files an account drops in to be sorted.
	inboxLimit *rateLimiter
	// pastLimit bounds the files of past exams an account uploads.
	pastLimit *rateLimiter
	// timetableLimit bounds the requests an account has the service send to Everytime.
	timetableLimit *rateLimiter
	chatLimit      *rateLimiter
	// modelsLimit bounds the model lists an account has the service ask providers for.
	modelsLimit *rateLimiter

	launchMu sync.Mutex
	launched bool // the desktop launch token was used
}

// devRoutes is set by dev.go, which only a build with the "dev" tag contains.
// In every other build it is nil and the routes it would add do not exist.
var devRoutes func(*Server, *http.ServeMux)

// New checks cfg and returns the server.
func New(cfg Config, svc *study.Service) (*Server, error) {
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("web: the public URL must be an origin such as https://study.example.org")
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return nil, errors.New("web: the public URL must be https (http is accepted for localhost only)")
	}
	if cfg.Desktop != nil {
		if err := cfg.Desktop.check(local); err != nil {
			return nil, err
		}
		// The one account of the app, and nobody else.
		cfg.Allowed = ParseAllowlist(cfg.Desktop.User.Email)
	}
	return &Server{
		cfg:    cfg,
		origin: u.Scheme + "://" + u.Host,
		host:   u.Host,
		svc:    svc,
		// No redirects: the token request carries the client secret.
		google: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		// Sign-in is a login plus a callback per attempt. The widget limit also
		// slows guessing a token, which is 256 random bits anyway. Uploads start
		// a PDF worker each, so they are limited per account.
		authLimit:   newRateLimiter(20, time.Minute),
		widgetLimit: newRateLimiter(60, time.Minute),
		uploadLimit: newRateLimiter(30, 10*time.Minute),
		// A folder of a term's files at once; each still starts a PDF worker.
		inboxLimit: newRateLimiter(study.MaxInboxFiles, 10*time.Minute),
		// Several past exams at once, a picture a page; each still starts a PDF worker.
		pastLimit:      newRateLimiter(study.MaxPastUploads, 10*time.Minute),
		timetableLimit: newRateLimiter(20, 10*time.Minute),
		// Each question is a model call on the student's key.
		chatLimit:   newRateLimiter(60, 10*time.Minute),
		modelsLimit: newRateLimiter(30, 10*time.Minute),
	}, nil
}

// Handler returns the routes behind the checks that apply to every request.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.serveStatic)

	mux.HandleFunc("GET /api/config", s.getConfig)
	mux.HandleFunc("GET /api/auth/login", limited(s.authLimit, s.login))
	mux.HandleFunc("GET /api/auth/callback", limited(s.authLimit, s.callback))
	mux.HandleFunc("GET /api/auth/me", s.authed(s.me))
	mux.HandleFunc("POST /api/auth/logout", s.logout)

	mux.HandleFunc("GET /api/keys", s.authed(s.listKeys))
	mux.HandleFunc("PUT /api/keys/{provider}", s.authed(s.putKey))
	mux.HandleFunc("POST /api/keys/{provider}/models", s.authed(s.listModels))
	mux.HandleFunc("DELETE /api/keys/{provider}", s.authed(s.deleteKey))

	mux.HandleFunc("GET /api/courses", s.authed(s.listCourses))
	mux.HandleFunc("POST /api/courses", s.authed(s.createCourse))
	mux.HandleFunc("GET /api/courses/{id}", s.authed(s.getCourse))
	mux.HandleFunc("DELETE /api/courses/{id}", s.authed(s.deleteCourse))
	mux.HandleFunc("PUT /api/courses/{id}/term", s.authed(s.setCourseTerm))
	mux.HandleFunc("POST /api/courses/{id}/materials", s.authed(s.uploadMaterial))
	mux.HandleFunc("DELETE /api/materials/{id}", s.authed(s.deleteMaterial))
	mux.HandleFunc("GET /api/materials/{id}", s.authed(s.getMaterial))
	mux.HandleFunc("GET /api/materials/{id}/file", s.authed(s.materialFile))
	mux.HandleFunc("POST /api/materials/{id}/convert", s.authed(s.convertMaterial))
	mux.HandleFunc("POST /api/materials/{id}/notes", s.authed(s.startNote))
	mux.HandleFunc("GET /api/notes/{id}", s.authed(s.getNote))
	mux.HandleFunc("POST /api/notes/{id}/resume", s.authed(s.resumeNote))
	mux.HandleFunc("POST /api/notes/{id}/retry", s.authed(s.retryNotePage))
	s.chatRoutes(mux)

	mux.HandleFunc("POST /api/materials/{id}/transcripts", s.authed(s.uploadTranscript))
	mux.HandleFunc("POST /api/courses/{id}/transcripts/guess", s.authed(s.guessTranscript))
	mux.HandleFunc("GET /api/transcripts/{id}", s.authed(s.getTranscript))
	mux.HandleFunc("GET /api/transcripts/{id}/estimate", s.authed(s.estimateTranscript))
	mux.HandleFunc("POST /api/transcripts/{id}/place", s.authed(s.placeTranscript))
	mux.HandleFunc("DELETE /api/transcripts/{id}", s.authed(s.deleteTranscript))
	mux.HandleFunc("GET /api/courses/{id}/remarks", s.authed(s.getRemarks))
	s.inboxRoutes(mux)
	s.organizeRoutes(mux)
	s.linkRoutes(mux)

	mux.HandleFunc("GET /api/memories", s.authed(s.listMemories))
	mux.HandleFunc("POST /api/memories", s.authed(s.addMemory))
	mux.HandleFunc("PUT /api/memories/{id}", s.authed(s.updateMemory))
	mux.HandleFunc("DELETE /api/memories/{id}", s.authed(s.deleteMemory))
	mux.HandleFunc("POST /api/memory-suggestions/{id}/accept", s.authed(s.acceptSuggestion))
	mux.HandleFunc("DELETE /api/memory-suggestions/{id}", s.authed(s.dismissSuggestion))

	mux.HandleFunc("PUT /api/courses/{id}/info", s.authed(s.saveCourseInfo))
	mux.HandleFunc("POST /api/planner/importance", s.authed(s.setImportance))
	mux.HandleFunc("POST /api/planner/importance/undo", s.authed(s.undoImportance))
	mux.HandleFunc("POST /api/courses/{id}/syllabus", s.authed(s.applySyllabus))
	mux.HandleFunc("POST /api/courses/{id}/imports", s.authed(s.uploadImport))
	mux.HandleFunc("POST /api/courses/{id}/imports/{import}/extract", s.authed(s.startExtract))
	mux.HandleFunc("POST /api/materials/{id}/studied", s.authed(s.mark(s.svc.MarkMaterial)))
	mux.HandleFunc("PUT /api/materials/{id}/place", s.authed(s.setPlace))
	mux.HandleFunc("POST /api/events/{id}/done", s.authed(s.mark(s.svc.MarkEvent)))
	mux.HandleFunc("POST /api/changes/{id}/accept", s.authed(s.decideChange(true)))
	mux.HandleFunc("POST /api/changes/{id}/reject", s.authed(s.decideChange(false)))
	mux.HandleFunc("POST /api/notice-exams/{id}/apply", s.authed(s.applyNoticeExam))
	mux.HandleFunc("POST /api/notice-exams/{id}/dismiss", s.authed(s.dismissNoticeExam))
	mux.HandleFunc("POST /api/timetables/everytime", s.authed(s.everytimeTimetable))
	mux.HandleFunc("POST /api/timetables/apply", s.authed(s.applyTimetable))

	mux.HandleFunc("GET /api/planner", s.authed(s.getPlanner))
	mux.HandleFunc("PUT /api/planner/time", s.authed(s.saveTime))
	mux.HandleFunc("POST /api/planner/propose", s.authed(s.planFor(false)))
	mux.HandleFunc("POST /api/planner/apply", s.authed(s.planFor(true)))
	mux.HandleFunc("POST /api/plan-items/{id}/done", s.authed(s.setItemDone))
	mux.HandleFunc("GET /api/planner/calendar.ics", s.authed(s.calendarFile))

	mux.HandleFunc("POST /api/courses/{id}/jobs", s.authed(s.startJob))
	mux.HandleFunc("GET /api/jobs/{id}", s.authed(s.getJob))
	mux.HandleFunc("POST /api/jobs/{id}/cancel", s.authed(s.cancelJob))

	s.lmsRoutes(mux)
	s.pastExamRoutes(mux)

	mux.HandleFunc("GET /api/tokens", s.authed(s.listTokens))
	mux.HandleFunc("POST /api/tokens", s.authed(s.createToken))
	mux.HandleFunc("DELETE /api/tokens/{id}", s.authed(s.deleteToken))

	// Read-only, for the dashboard widget; authenticated by a token, not a session.
	mux.HandleFunc("GET /api/widget/recent", limited(s.widgetLimit, s.widgetRecent))

	if devRoutes != nil {
		devRoutes(s, mux)
	}
	if s.cfg.Desktop != nil {
		s.desktopRoutes(mux)
	}
	// An unknown API path is a 404, never the page.
	mux.HandleFunc("/api/", http.NotFound)
	return s.guard(mux)
}

// contentSecurityPolicy lets the page load only its own files. Notes are model
// output: even if markup got past the renderer, no script from elsewhere runs
// and no image from elsewhere is fetched (a picture URL is the usual way to
// send data out of a page).
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// guard sets the response headers every answer carries and refuses a
// state-changing request that does not come from the service's own page.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if strings.HasPrefix(s.origin, "https://") {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		// The desktop backend answers only at its own address. A page of another
		// site whose name was pointed at the loopback address (DNS rebinding)
		// arrives with that name.
		if s.cfg.Desktop != nil && r.Host != s.host {
			http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
			return
		}
		if strings.ContainsAny(r.URL.Path, "\\\x00") {
			http.NotFound(w, r)
			return
		}
		for _, part := range strings.Split(r.URL.Path, "/") {
			if part == "." || part == ".." {
				http.NotFound(w, r)
				return
			}
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if !s.sameOrigin(r) {
				writeError(w, http.StatusForbidden, "cross_origin", "Cross-origin request rejected.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin reports whether a request was made by a page of this service.
// A browser states the origin of every state-changing request in Origin, and
// current ones add Sec-Fetch-Site; neither can be set by page script. A request
// with neither is refused: nothing but the page writes to this API.
func (s *Server) sameOrigin(r *http.Request) bool {
	switch origins := r.Header.Values("Origin"); len(origins) {
	case 0:
		return r.Header.Get("Sec-Fetch-Site") == "same-origin"
	case 1:
		return origins[0] == s.origin
	}
	return false
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Code: code, Message: message})
}

// fail answers with the problem the service reported, or logs anything else
// and answers 500 without detail.
func fail(w http.ResponseWriter, what string, err error) {
	var p *study.Problem
	if errors.As(err, &p) {
		writeError(w, p.Status, p.Code, p.Message)
		return
	}
	log.Printf("web: %s: %v", what, err)
	writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
}

// readJSON decodes a small JSON request body into v.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return readJSONUpTo(w, r, v, 64<<10)
}

// readJSONUpTo decodes a JSON request body of at most limit bytes into v.
func readJSONUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request body is not the expected JSON.")
		return false
	}
	return true
}

// pathID reads a positive integer path value.
func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		// Not a number at all: the same answer as an ID that does not exist.
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return 0, false
	}
	return id, true
}
