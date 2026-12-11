package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"harness/internal/desktop/gdrive"
	"harness/internal/desktop/gdrive/gdrivetest"
)

func newDriveSync(t *testing.T, g *gdrivetest.Server, d *device, oauth gdrive.OAuth) (*DriveSync, *memVault) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	vault := newVault()
	return &DriveSync{OAuth: oauth, Secrets: vault, Sync: d.sync, NewDrive: g.NewDrive, Ctx: ctx}, vault
}

func call(t *testing.T, s *DriveSync, pattern string) *httptest.ResponseRecorder {
	t.Helper()
	h, ok := s.Routes()[pattern]
	if !ok {
		t.Fatalf("no route %s", pattern)
	}
	method, path, _ := strings.Cut(pattern, " ")
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var out T
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// settle polls the status until cond holds.
func settle(t *testing.T, s *DriveSync, cond func(driveStatus) bool) driveStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st := decode[driveStatus](t, call(t, s, "GET /api/desktop/drive"), http.StatusOK)
		if cond(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("status stuck at %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// signIn connects through the endpoint and the fake's consent screen.
func signIn(t *testing.T, g *gdrivetest.Server, s *DriveSync) {
	t.Helper()
	start := decode[struct {
		AuthURL string `json:"auth_url"`
	}](t, call(t, s, "POST /api/desktop/drive/connect"), http.StatusOK)
	resp, err := http.Get(g.Consent(start.AuthURL))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	settle(t, s, func(st driveStatus) bool { return st.Connected && !st.Connecting })
}

func TestDriveConnectSyncDisconnect(t *testing.T) {
	g := gdrivetest.New(t)
	d := newDevice(t, "desk-a")
	d.course("OS")
	s, vault := newDriveSync(t, g, d, g.OAuth())

	st := decode[driveStatus](t, call(t, s, "GET /api/desktop/drive"), http.StatusOK)
	if !st.Configured || st.Connected {
		t.Fatalf("before connecting: %+v", st)
	}
	if rec := call(t, s, "POST /api/desktop/drive/sync"); rec.Code != http.StatusConflict {
		t.Fatalf("sync before connecting: %d", rec.Code)
	}

	signIn(t, g, s)
	if _, err := vault.Get(refreshTokenName); err != nil {
		t.Fatalf("the refresh token is not in the vault: %v", err)
	}
	// A second connect would orphan the first grant at Google.
	if rec := call(t, s, "POST /api/desktop/drive/connect"); rec.Code != http.StatusConflict {
		t.Fatalf("connect while connected: %d", rec.Code)
	}
	decode[driveStatus](t, call(t, s, "POST /api/desktop/drive/sync"), http.StatusAccepted)
	st = settle(t, s, func(st driveStatus) bool { return !st.Syncing })
	if st.Outcome != Uploaded || st.Problem != "" || st.SyncedAt == 0 {
		t.Fatalf("after the sync: %+v", st)
	}
	if _, ok := g.Path("Mentora/mentora-data.db"); !ok {
		t.Fatal("nothing in Drive")
	}

	// The user removed the app from their Google account: the next sync
	// says so, and the dead token is forgotten.
	g.RevokeAll()
	decode[driveStatus](t, call(t, s, "POST /api/desktop/drive/sync"), http.StatusAccepted)
	st = settle(t, s, func(st driveStatus) bool { return !st.Syncing })
	if st.Problem != "drive_revoked" || st.Connected {
		t.Fatalf("after revocation at Google: %+v", st)
	}

	signIn(t, g, s)
	refresh, _ := vault.Get(refreshTokenName)
	out := decode[struct {
		Revoked bool `json:"revoked"`
	}](t, call(t, s, "POST /api/desktop/drive/disconnect"), http.StatusOK)
	if !out.Revoked || !slices.Contains(g.Revoked, refresh) {
		t.Fatalf("disconnect: %+v, revoked at Google: %v", out, g.Revoked)
	}
	st = decode[driveStatus](t, call(t, s, "GET /api/desktop/drive"), http.StatusOK)
	if st.Connected || st.SyncedAt != 0 {
		t.Fatalf("after disconnecting: %+v", st)
	}
	state, err := d.sync.state(context.Background())
	if err != nil || state.BaseMD5 != "" || state.FolderID != "" {
		t.Fatalf("the device still knows the Drive copy: %+v %v", state, err)
	}
}

func TestDriveWithoutAClient(t *testing.T) {
	g := gdrivetest.New(t)
	s, _ := newDriveSync(t, g, newDevice(t, "desk-a"), gdrive.OAuth{})
	if st := decode[driveStatus](t, call(t, s, "GET /api/desktop/drive"), http.StatusOK); st.Configured {
		t.Fatalf("status: %+v", st)
	}
	if rec := call(t, s, "POST /api/desktop/drive/connect"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("connect: %d", rec.Code)
	}
}
