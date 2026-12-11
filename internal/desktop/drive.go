package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"harness/internal/desktop/gdrive"
	"harness/internal/study"
)

// refreshTokenName is the refresh token's name in the credential store. The
// access tokens made from it live in memory only.
const refreshTokenName = "google_drive_refresh_token"

// DriveSync is the app's optional Google Drive copy: connecting an account
// in the system browser, syncing on request, and disconnecting.
type DriveSync struct {
	OAuth gdrive.OAuth
	// Secrets holds the refresh token (the credential store).
	Secrets study.KeyVault
	Sync    *Syncer
	// NewDrive makes the Drive client; nil means Google's.
	NewDrive func(token func(context.Context) (string, error)) *gdrive.Drive
	// Ctx bounds the work that outlives a request: a sign-in, a sync.
	Ctx context.Context

	mu      sync.Mutex
	login   *gdrive.Login
	syncing bool
	outcome Outcome
	problem string // code of the last failure; "" after a success
	access  string
	expiry  time.Time
}

// Routes are the app's endpoints for web.Desktop.Routes.
func (s *DriveSync) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/desktop/drive":             s.status,
		"POST /api/desktop/drive/connect":    s.connect,
		"POST /api/desktop/drive/disconnect": s.disconnect,
		"POST /api/desktop/drive/sync":       s.sync,
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{code, message})
}

func (s *DriveSync) connected() (bool, error) {
	_, err := s.Secrets.Get(refreshTokenName)
	if errors.Is(err, study.ErrNoSecret) {
		return false, nil
	}
	return err == nil, err
}

type driveStatus struct {
	// Configured is false when the build carries no OAuth client.
	Configured bool    `json:"configured"`
	Connected  bool    `json:"connected"`
	Connecting bool    `json:"connecting"`
	Syncing    bool    `json:"syncing"`
	SyncedAt   int64   `json:"synced_at"`
	Outcome    Outcome `json:"outcome,omitempty"`
	// Problem is the code of the last failure, cleared by the next success.
	Problem string `json:"problem,omitempty"`
}

func (s *DriveSync) current(ctx context.Context) (driveStatus, error) {
	connected, err := s.connected()
	if err != nil {
		return driveStatus{}, err
	}
	syncedAt, err := s.Sync.SyncedAt(ctx)
	if err != nil {
		return driveStatus{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return driveStatus{
		Configured: s.OAuth.Configured(), Connected: connected, Connecting: s.login != nil, Syncing: s.syncing,
		SyncedAt: syncedAt, Outcome: s.outcome, Problem: s.problem,
	}, nil
}

func (s *DriveSync) status(w http.ResponseWriter, r *http.Request) {
	st, err := s.current(r.Context())
	if err != nil {
		log.Printf("desktop: drive status: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// connect starts a sign-in and returns the address the page opens in the
// system browser. A sign-in still waiting is replaced.
func (s *DriveSync) connect(w http.ResponseWriter, _ *http.Request) {
	if !s.OAuth.Configured() {
		writeError(w, http.StatusServiceUnavailable, "drive_unavailable", "This build has no Google OAuth client.")
		return
	}
	// One account at a time: connecting again would leave the old grant
	// alive at Google with nothing on this PC that could revoke it.
	if connected, err := s.connected(); err != nil || connected {
		if err != nil {
			log.Printf("desktop: drive connect: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
			return
		}
		writeError(w, http.StatusConflict, "drive_connected", "Google Drive is already connected. Disconnect it first.")
		return
	}
	login, err := s.OAuth.StartLogin(s.Ctx)
	if err != nil {
		log.Printf("desktop: drive connect: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
		return
	}
	s.mu.Lock()
	if s.login != nil {
		s.login.Cancel()
	}
	s.login = login
	s.mu.Unlock()
	go s.finishLogin(login)
	writeJSON(w, http.StatusOK, struct {
		AuthURL string `json:"auth_url"`
	}{login.URL})
}

func (s *DriveSync) finishLogin(login *gdrive.Login) {
	refresh, err := login.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.login != login {
		// Replaced by a newer sign-in or by a disconnect, which also wins
		// when this one finished at the same moment.
		if err == nil {
			go s.OAuth.Revoke(context.WithoutCancel(s.Ctx), refresh)
		}
		return
	}
	s.login = nil
	s.access = ""
	if err == nil {
		// A token stored meanwhile is replaced; it is withdrawn at Google
		// first, so no grant outlives its last copy.
		if old, getErr := s.Secrets.Get(refreshTokenName); getErr == nil && old != refresh {
			go s.OAuth.Revoke(context.WithoutCancel(s.Ctx), old)
		}
		err = s.Secrets.Put(refreshTokenName, refresh)
	}
	switch {
	case err == nil:
		s.problem = ""
	case errors.Is(err, context.Canceled):
	case errors.Is(err, gdrive.ErrDenied):
		s.problem = "drive_denied"
	case errors.Is(err, gdrive.ErrScope):
		s.problem = "drive_scope"
	case errors.Is(err, gdrive.ErrTimeout):
		s.problem = "drive_timeout"
	default:
		log.Printf("desktop: drive sign-in: %v", err)
		s.problem = "drive_login_failed"
	}
}

// disconnect withdraws the refresh token at Google, forgets it and what the
// device knew about the Drive copy. The files in Drive stay.
func (s *DriveSync) disconnect(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.syncing {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "drive_busy", "A sync is running.")
		return
	}
	if s.login != nil {
		s.login.Cancel()
		s.login = nil
	}
	s.access, s.outcome, s.problem = "", "", ""
	s.mu.Unlock()
	refresh, err := s.Secrets.Get(refreshTokenName)
	revoked := true
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		revoked = s.OAuth.Revoke(ctx, refresh)
		cancel()
		err = s.Secrets.Delete(refreshTokenName)
	}
	if errors.Is(err, study.ErrNoSecret) {
		err = nil
	}
	if err == nil {
		err = s.Sync.Forget(r.Context())
	}
	if err != nil {
		log.Printf("desktop: drive disconnect: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		// Revoked is false when Google could not be told; the user can still
		// remove the app at myaccount.google.com/permissions.
		Revoked bool `json:"revoked"`
	}{revoked})
}

// sync starts a sync in the background; the page follows it through status.
func (s *DriveSync) sync(w http.ResponseWriter, r *http.Request) {
	connected, err := s.connected()
	if err != nil {
		log.Printf("desktop: drive sync: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
		return
	}
	if !connected {
		writeError(w, http.StatusConflict, "drive_not_connected", "Connect Google Drive first.")
		return
	}
	if active, err := s.Sync.ActiveJobs(r.Context()); err != nil || active {
		if err != nil {
			log.Printf("desktop: drive sync: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
			return
		}
		writeError(w, http.StatusConflict, "jobs_active", "Wait until the running jobs finish.")
		return
	}
	s.mu.Lock()
	if s.syncing {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "drive_busy", "A sync is running.")
		return
	}
	s.syncing = true
	s.mu.Unlock()
	go s.run()
	st, err := s.current(r.Context())
	if err != nil {
		log.Printf("desktop: drive sync: %v", err)
	}
	writeJSON(w, http.StatusAccepted, st)
}

func (s *DriveSync) run() {
	newDrive := s.NewDrive
	if newDrive == nil {
		newDrive = gdrive.NewDrive
	}
	drive := newDrive(s.token)
	outcome, err := s.Sync.Run(s.Ctx, drive)
	var apiErr *gdrive.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
		// The access token stopped working before its time, which is what
		// removing the app from the Google account does. Once more with a new
		// one: that either works or finds the refresh token dead too.
		s.mu.Lock()
		s.access = ""
		s.mu.Unlock()
		outcome, err = s.Sync.Run(s.Ctx, drive)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncing = false
	s.outcome = outcome
	s.problem = syncProblem(err)
	if err != nil && s.problem == "drive_failed" {
		log.Printf("desktop: drive sync: %v", err)
	}
	if outcome != "" && err == nil {
		log.Printf("desktop: drive sync: %s", outcome)
	}
}

func syncProblem(err error) string {
	var apiErr *gdrive.APIError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrJobsActive):
		return "jobs_active"
	case errors.Is(err, ErrChanged):
		return "drive_changed"
	case errors.Is(err, gdrive.ErrRevoked):
		return "drive_revoked"
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden && apiErr.Reason == "storageQuotaExceeded":
		return "drive_full"
	}
	return "drive_failed"
}

// token returns an access token, making a new one shortly before the last
// one ends. A refresh token Google no longer accepts is forgotten: the user
// connects again.
func (s *DriveSync) token(ctx context.Context) (string, error) {
	s.mu.Lock()
	if s.access != "" && time.Until(s.expiry) > 2*time.Minute {
		token := s.access
		s.mu.Unlock()
		return token, nil
	}
	s.mu.Unlock()
	refresh, err := s.Secrets.Get(refreshTokenName)
	if err != nil {
		return "", err
	}
	access, expiry, err := s.OAuth.AccessToken(ctx, refresh)
	if errors.Is(err, gdrive.ErrRevoked) {
		if err := s.Secrets.Delete(refreshTokenName); err != nil {
			log.Printf("desktop: forget refresh token: %v", err)
		}
	}
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.access, s.expiry = access, expiry
	s.mu.Unlock()
	return access, nil
}
