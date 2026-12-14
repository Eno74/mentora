// Package study is the study service behind its HTTP layer: what a user may
// store (keys, courses, materials) and the jobs that turn materials into notes.
//
// Every operation takes the *store.UserStore of the user it acts for; nothing
// here can name another user's data.
package study

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"harness/internal/agent"
	"harness/internal/everytime"
	"harness/internal/llm"
	"harness/internal/llm/providers"
	"harness/internal/queue"
	"harness/internal/secretbox"
	"harness/internal/study/store"
)

// Limits on what one request or job may ask for.
const (
	MaxUploadBytes = 20 << 20  // one PDF
	MaxTextBytes   = 2 << 20   // one text or Markdown file
	MaxPDFPages    = 500       //
	MaxChars       = 2_000_000 // characters of text taken from one file
	ExtractTimeout = 45 * time.Second

	MaxMaterialsPerJob = 30
	// MaxJobTokens is the estimated size of the material one job may cover.
	MaxJobTokens = 1_000_000
)

// Service holds what the operations need.
type Service struct {
	Store *store.Store
	Queue *queue.Queue
	// Box seals API keys into the database. Unused when Vault is set.
	Box *secretbox.Box
	// Vault, when set, keeps API keys instead of the database (see KeyVault).
	Vault KeyVault
	Files *Files
	// Providers are the providers a user may store a key for, in display order.
	Providers []providers.Info
	// NewProvider builds the provider called name for one API key. Production
	// passes providers.New; a dev build adds its fake.
	NewProvider func(name, apiKey string) (llm.Provider, error)
	// NewCustom builds the OpenAI-compatible provider (providers.Custom) at
	// the address the user gave. Production passes providers.NewCustom with
	// its public-only client; nil leaves that provider unusable.
	NewCustom func(baseURL, apiKey string) llm.Provider
	// Everytime reads timetables shared from Everytime: everytime.New() in
	// production, a stand-in in tests and the dev build.
	Everytime *everytime.Client
	// Delegate hands the runs of a job to the local AI CLI called provider
	// (one whose Info is Local), asking for model. The desktop app sets it;
	// without it a local provider cannot run.
	Delegate func(provider, model string) agent.Delegate
	// LMS is how school LMSs are reached (lms.go).
	LMS LMSConfig
	// Converter turns HWP documents and presentations into PDF (convert.go);
	// nil keeps them as text with pages.
	Converter *Converter
	pdfs      pdfQueue
	// pastLine starts the reading of waiting past exams one user at a time
	// (pastexam_wait.go).
	pastLine sync.Mutex

	chat      chatRuns
	lmsLogins lmsLogins
	models    modelCache
	// appealing holds the answers being appealed (pastexam_appeal.go), by
	// user and answer: one appeal of an answer at a time.
	appealing sync.Map
}

// Problem is a refusal the user can act on. Message is fixed English text for
// logs and non-browser clients; the web UI words each Code itself.
type Problem struct {
	Status  int // HTTP status
	Code    string
	Message string
}

func (p *Problem) Error() string { return p.Code + ": " + p.Message }

func problem(status int, code, format string, args ...any) *Problem {
	return &Problem{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

var errNotFound = problem(http.StatusNotFound, "not_found", "No such item.")

// storeError turns the store's refusals into problems and passes real failures on.
func storeError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errNotFound
	case errors.Is(err, store.ErrLimit):
		return problem(http.StatusConflict, "limit_reached", "The limit for this kind of item is reached.")
	case errors.Is(err, store.ErrFull):
		return problem(http.StatusConflict, "storage_full", "The account's storage is full. Delete materials to make room.")
	case errors.Is(err, store.ErrShared):
		return problem(http.StatusConflict, "transcript_shared", "A transcript pairs this material with other PDFs of its course. Delete or split the transcript first.")
	}
	return err
}

func (s *Service) provider(name string) (providers.Info, bool) {
	for _, p := range s.Providers {
		if p.Name == name {
			return p, true
		}
	}
	return providers.Info{}, false
}

// cleanName makes a user-supplied label safe to store and show: no control
// characters, trimmed, at most limit characters.
func cleanName(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > limit {
		s = strings.TrimSpace(string([]rune(s)[:limit]))
	}
	return s
}
