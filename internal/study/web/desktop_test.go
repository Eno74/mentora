package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"harness/internal/llm"
	"harness/internal/study"
	"harness/internal/study/store"
)

const testLaunchToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// memVault is a KeyVault in memory.
type memVault struct {
	mu      sync.Mutex
	secrets map[string]string
}

func (v *memVault) Put(name, secret string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.secrets[name] = secret
	return nil
}

func (v *memVault) Get(name string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	secret, ok := v.secrets[name]
	if !ok {
		return "", study.ErrNoSecret
	}
	return secret, nil
}

func (v *memVault) Delete(name string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.secrets, name)
	return nil
}

func desktopEnv(t *testing.T, mods ...func(*options)) *env {
	return newEnv(t, append([]func(*options){func(o *options) {
		o.desktop = &Desktop{LaunchToken: testLaunchToken, Routes: map[string]http.HandlerFunc{
			"GET /api/desktop/ping":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
			"POST /api/desktop/ping": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		}}
	}}, mods...)...)
}

// open does what the app does with its window: it loads the launch address.
func (e *env) open(token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/desktop/open?token="+token, nil)
	req.Host = strings.TrimPrefix(testDesktopOrigin, "http://")
	return newRecorder(e, req)
}

// launch opens the window's session and returns it as a client.
func (e *env) launch() *client {
	e.t.Helper()
	rec := e.open(testLaunchToken)
	cookie := cookieNamed(rec, sessionCookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" || cookie == nil {
		e.t.Fatalf("launch: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	return &client{e: e, userID: e.desktop.User.ID, cookie: cookie.Value, csrf: csrfToken(cookie.Value)}
}

func TestDesktopLaunchTokenOpensOneSession(t *testing.T) {
	e := desktopEnv(t)
	if rec := e.open(strings.Repeat("0", len(testLaunchToken))); rec.Code != http.StatusNotFound || cookieNamed(rec, sessionCookie) != nil {
		t.Fatalf("a wrong token: %d", rec.Code)
	}
	window := e.launch()
	me := expect[struct {
		ID int64 `json:"id"`
	}](t, window.do(http.MethodGet, "/api/auth/me", nil), http.StatusOK)
	if me.ID != e.desktop.User.ID {
		t.Fatalf("signed in as %d, want the app's account %d", me.ID, e.desktop.User.ID)
	}
	// Whatever learns the address later gets nothing from it.
	if rec := e.open(testLaunchToken); rec.Code != http.StatusNotFound || cookieNamed(rec, sessionCookie) != nil {
		t.Fatalf("the token worked twice: %d", rec.Code)
	}
	config := expect[struct {
		Desktop     bool `json:"desktop"`
		GoogleLogin bool `json:"google_login"`
	}](t, window.do(http.MethodGet, "/api/config", nil), http.StatusOK)
	if !config.Desktop || config.GoogleLogin {
		t.Fatalf("config: %+v", config)
	}
}

func TestDesktopAnswersOnlyAtItsOwnAddress(t *testing.T) {
	e := desktopEnv(t)
	window := e.launch()
	for _, host := range []string{"rebound.example:8123", "localhost:8123", "127.0.0.1:9999"} {
		req := httptest.NewRequest(http.MethodGet, "/api/courses", nil)
		req.Host = host
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: window.cookie})
		if rec := newRecorder(e, req); rec.Code != http.StatusMisdirectedRequest {
			t.Errorf("Host %s: %d", host, rec.Code)
		}
	}
	// The web service keeps trusting its proxy for the name.
	web := newEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	req.Host = "127.0.0.1:8091"
	if rec := newRecorder(web, req); rec.Code != http.StatusOK {
		t.Errorf("web service, Host 127.0.0.1:8091: %d", rec.Code)
	}
}

func TestDesktopRoutesSitBehindSessionAndCSRF(t *testing.T) {
	e := desktopEnv(t)
	stranger := &client{e: e}
	refused(t, "GET without a session", stranger.do(http.MethodGet, "/api/desktop/ping", nil), http.StatusUnauthorized, "login_required")
	refused(t, "POST without a session", stranger.do(http.MethodPost, "/api/desktop/ping", nil), http.StatusUnauthorized, "login_required")
	window := e.launch()
	noToken := &client{e: e, cookie: window.cookie}
	refused(t, "POST without the CSRF token", noToken.do(http.MethodPost, "/api/desktop/ping", nil), http.StatusForbidden, "csrf")
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if rec := window.do(method, "/api/desktop/ping", nil); rec.Code != http.StatusNoContent {
			t.Errorf("%s with a session: %d", method, rec.Code)
		}
	}
	// The web service has none of the app's routes.
	web := newEnv(t)
	alice := web.signIn("alice@example.com")
	if rec := alice.do(http.MethodGet, "/api/desktop/ping", nil); rec.Code != http.StatusNotFound {
		t.Errorf("web service, /api/desktop/ping: %d", rec.Code)
	}
	if rec := newRecorder(web, httptest.NewRequest(http.MethodGet, "/api/desktop/open?token="+testLaunchToken, nil)); rec.Code != http.StatusNotFound {
		t.Errorf("web service, /api/desktop/open: %d", rec.Code)
	}
}

func TestDesktopConfigIsChecked(t *testing.T) {
	user := store.User{ID: 1, Email: "local@desktop"}
	for name, cfg := range map[string]Config{
		"public origin":   {PublicURL: "https://study.test", Desktop: &Desktop{User: user, LaunchToken: testLaunchToken}},
		"short token":     {PublicURL: testDesktopOrigin, Desktop: &Desktop{User: user, LaunchToken: "abc"}},
		"no account":      {PublicURL: testDesktopOrigin, Desktop: &Desktop{LaunchToken: testLaunchToken}},
		"route elsewhere": {PublicURL: testDesktopOrigin, Desktop: &Desktop{User: user, LaunchToken: testLaunchToken, Routes: map[string]http.HandlerFunc{"GET /api/courses": nil}}},
	} {
		if _, err := New(cfg, &study.Service{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDesktopKeysLiveInTheVault(t *testing.T) {
	vault := &memVault{secrets: map[string]string{}}
	used := make(chan string, 1)
	e := desktopEnv(t, func(o *options) {
		o.vault = vault
		o.provider = func(name, apiKey string) (llm.Provider, error) {
			select {
			case used <- apiKey:
			default:
			}
			return (&reader{}).provider(name, apiKey)
		}
	})
	window := e.launch()
	key := testKey("desktop")
	window.key("deepseek", key)
	if got, _ := vault.Get("provider_keys:" + strconv.FormatInt(window.userID, 10) + ":deepseek"); got != key {
		t.Fatalf("the vault holds %q", got)
	}
	mustNotContain(t, "the database", databaseBytes(t, e), key)
	keys := expect[[]keyView](t, window.do(http.MethodGet, "/api/keys", nil), http.StatusOK)
	if len(keys) != 1 || keys[0].Last4 != key[len(key)-4:] {
		t.Fatalf("keys: %+v", keys)
	}

	course := window.course("OS")
	material := window.material(course, "a.txt", "Paging maps virtual pages to frames.")
	job := window.await(window.job(course, "deepseek", material))
	if job.Status != "done" {
		t.Fatalf("job: %+v", job)
	}
	if got := <-used; got != key {
		t.Fatalf("the job called the provider with %q", got)
	}

	// A key gone from the credential store (removed by hand) fails the job
	// the way a missing key does.
	name := "provider_keys:" + strconv.FormatInt(window.userID, 10) + ":deepseek"
	if err := vault.Delete(name); err != nil {
		t.Fatal(err)
	}
	failed := window.await(window.job(course, "deepseek", material))
	if failed.Status != "failed" || failed.Error == nil || failed.Error.Code != "key_missing" {
		t.Fatalf("job whose key left the vault: %+v", failed)
	}

	window.key("deepseek", key)
	if rec := window.do(http.MethodDelete, "/api/keys/deepseek", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete key: %d", rec.Code)
	}
	if _, err := vault.Get(name); !errors.Is(err, study.ErrNoSecret) {
		t.Fatalf("the vault still holds the key: %v", err)
	}
}
