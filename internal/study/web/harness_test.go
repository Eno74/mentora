package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/agent"
	"harness/internal/everytime"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/llm/providers"
	"harness/internal/lms"
	"harness/internal/queue"
	"harness/internal/secretbox"
	"harness/internal/sqlitedb"
	"harness/internal/study"
	"harness/internal/study/store"
)

const testOrigin = "https://study.test"

// syncBuffer collects what the code under test logs.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type env struct {
	t         *testing.T
	handler   http.Handler
	svc       *study.Service
	db        *sql.DB
	dataDir   string // database and materials
	webDir    string // the "built page"
	logs      *syncBuffer
	masterKey []byte
	origin    string // the PublicURL the server was given
	desktop   *Desktop
}

type options struct {
	allowed  string
	google   Google
	provider func(name, apiKey string) (llm.Provider, error)
	queue    queue.Options
	// desktop, when set, builds the desktop app's backend with these routes
	// and this launch token; newEnv fills in the account.
	desktop *Desktop
	vault   study.KeyVault
	// everytime answers timetable links; nil leaves the service without one.
	everytime *everytime.Client
	// local are local CLI providers, run by delegate.
	local    []providers.Info
	delegate func(provider, model string) agent.Delegate
	// custom builds the OpenAI-compatible provider; nil leaves it unusable.
	custom func(baseURL, apiKey string) llm.Provider
	// lms reaches the LMS stand-ins: http on loopback, no wait between requests.
	lms study.LMSConfig
}

// testDesktopOrigin is where the desktop backend of a test listens.
const testDesktopOrigin = "http://127.0.0.1:8123"

// newEnv builds the whole service on a temporary directory, with the queue
// running. Model calls go to opts.provider; by default a model that reads
// everything and submits (see reader).
func newEnv(t *testing.T, mods ...func(*options)) *env {
	t.Helper()
	opts := options{
		allowed:  "alice@example.com, bob@example.com",
		provider: (&reader{}).provider,
		queue:    queue.Options{Global: 2, PerUser: 1, MaxPending: 3, MaxAttempts: 2, JobTimeout: time.Minute, Poll: 10 * time.Millisecond},
		lms:      study.LMSConfig{AllowPrivate: true, Client: lms.Options{Transport: http.DefaultTransport, Interval: -1}},
	}
	for _, mod := range mods {
		mod(&opts)
	}
	e := &env{t: t, dataDir: t.TempDir(), webDir: t.TempDir(), logs: &syncBuffer{}, masterKey: bytes.Repeat([]byte{7}, 32)}
	previous := log.Writer()
	log.SetOutput(e.logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	if err := os.WriteFile(filepath.Join(e.webDir, "index.html"), []byte("<!doctype html><title>study</title>"), 0o600); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(e.dataDir, "study.db")
	if err := os.WriteFile(dbPath, migratedDB(t), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitedb.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	e.db = db
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	q, err := queue.New(db, opts.queue)
	if err != nil {
		t.Fatal(err)
	}
	files, err := study.OpenFiles(filepath.Join(e.dataDir, "materials"))
	if err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.New(e.masterKey)
	if err != nil {
		t.Fatal(err)
	}
	e.svc = &study.Service{Store: st, Queue: q, Box: box, Vault: opts.vault, Files: files, Providers: append(providers.List(), opts.local...), NewProvider: opts.provider, NewCustom: opts.custom, Everytime: opts.everytime, Delegate: opts.delegate, LMS: opts.lms}
	e.origin = testOrigin
	if opts.desktop != nil {
		user, err := st.SignIn(context.Background(), "desktop", "local@desktop")
		if err != nil {
			t.Fatal(err)
		}
		desktop := *opts.desktop
		desktop.User = user
		e.origin, e.desktop = testDesktopOrigin, &desktop
	}
	srv, err := New(Config{PublicURL: e.origin, Google: opts.google, Allowed: ParseAllowlist(opts.allowed), WebDir: e.webDir, Desktop: e.desktop}, e.svc)
	if err != nil {
		t.Fatal(err)
	}
	e.handler = srv.Handler()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = q.Run(ctx, e.svc.Handlers())
	}()
	// Registered after the TempDir cleanups, so it runs before them: the queue
	// stops and the database closes before the directory is removed.
	t.Cleanup(func() {
		cancel()
		<-done
		db.Close()
	})
	return e
}

// migrated is a database file with the schema and every migration applied,
// made once for the package: migrating takes over a second under the race
// detector, and every test starts from the same empty database. store.Open
// still runs on each copy and finds nothing left to do.
var migrated struct {
	once sync.Once
	file []byte
	err  error
}

func migratedDB(t *testing.T) []byte {
	t.Helper()
	migrated.once.Do(func() {
		dir, err := os.MkdirTemp("", "study-web-db-")
		if err != nil {
			migrated.err = err
			return
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "study.db")
		db, err := sqlitedb.Open(path)
		if err != nil {
			migrated.err = err
			return
		}
		_, err = store.Open(db)
		if cerr := db.Close(); err == nil {
			err = cerr // closing the last connection folds the WAL into the file
		}
		if err != nil {
			migrated.err = err
			return
		}
		migrated.file, migrated.err = os.ReadFile(path)
	})
	if migrated.err != nil {
		t.Fatal(migrated.err)
	}
	return migrated.file
}

// client is one signed-in browser.
type client struct {
	e      *env
	userID int64
	cookie string
	csrf   string
}

// signIn creates the account and a session the way a finished Google sign-in does.
func (e *env) signIn(email string) *client {
	e.t.Helper()
	ctx := context.Background()
	user, err := e.svc.Store.SignIn(ctx, "google-subject-of-"+email, email)
	if err != nil {
		e.t.Fatal(err)
	}
	token, err := e.svc.Store.NewSession(ctx, user.ID, sessionTTL)
	if err != nil {
		e.t.Fatal(err)
	}
	return &client{e: e, userID: user.ID, cookie: token, csrf: csrfToken(token)}
}

// send performs a request the way the page's own script does: same origin,
// session cookie, CSRF token.
func (c *client) send(method, path, contentType string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.Host = strings.TrimPrefix(strings.TrimPrefix(c.e.origin, "https://"), "http://")
	req.Header.Set("Origin", c.e.origin)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: c.cookie})
		req.Header.Set(csrfHeader, c.csrf)
	}
	rec := httptest.NewRecorder()
	c.e.handler.ServeHTTP(rec, req)
	return rec
}

func (c *client) do(method, path string, body any) *httptest.ResponseRecorder {
	if body == nil {
		return c.send(method, path, "", nil)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		c.e.t.Fatal(err)
	}
	return c.send(method, path, "application/json", bytes.NewReader(raw))
}

func (c *client) upload(courseID int64, filename string, data []byte) *httptest.ResponseRecorder {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		c.e.t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = form.Close()
	return c.send(http.MethodPost, fmt.Sprintf("/api/courses/%d/materials", courseID), form.FormDataContentType(), &body)
}

// expect decodes a response of the wanted status.
func expect[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var out T
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, rec.Body.String())
	}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
	}
	return out
}

// refused checks that a request was answered with the given status and code.
func refused(t *testing.T, what string, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body errorBody
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != status || body.Code != code {
		t.Errorf("%s: got %d %q, want %d %q (%s)", what, rec.Code, body.Code, status, code, strings.TrimSpace(rec.Body.String()))
	}
}

func (c *client) course(name string) int64 {
	c.e.t.Helper()
	return expect[courseView](c.e.t, c.do(http.MethodPost, "/api/courses", map[string]string{"name": name}), http.StatusCreated).ID
}

func (c *client) material(courseID int64, name, text string) int64 {
	c.e.t.Helper()
	return expect[materialView](c.e.t, c.upload(courseID, name, []byte(text)), http.StatusCreated).ID
}

func (c *client) key(provider, key string) {
	c.e.t.Helper()
	expect[keyView](c.e.t, c.do(http.MethodPut, "/api/keys/"+provider, map[string]string{"key": key}), http.StatusOK)
}

func (c *client) job(courseID int64, provider string, materialIDs ...int64) int64 {
	c.e.t.Helper()
	rec := c.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/jobs", courseID), map[string]any{"kind": "summary", "provider": provider, "material_ids": materialIDs})
	return expect[jobView](c.e.t, rec, http.StatusCreated).ID
}

// await polls a job as the page does until it is done or failed.
func (c *client) await(jobID int64) jobView {
	c.e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		job := expect[jobView](c.e.t, c.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", jobID), nil), http.StatusOK)
		if job.Status == "done" || job.Status == "failed" {
			return job
		}
		if time.Now().After(deadline) {
			c.e.t.Fatalf("job %d still %s", jobID, job.Status)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// reader is a model that does what the summary instructions say: list the
// materials, read all of them, submit notes. It keeps what it read.
type reader struct {
	mu   sync.Mutex
	read []string // text returned by each read_materials call
	// hold, when set, makes every model call wait until it is closed.
	hold chan struct{}
}

func (m *reader) texts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.read...)
}

func (m *reader) provider(string, string) (llm.Provider, error) {
	return fake.Func(func(ctx context.Context, req llm.Request) (*llm.Response, error) {
		if m.hold != nil {
			select {
			case <-m.hold:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		submit := func(title, notes string) (*llm.Response, error) {
			return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]string{"title": title, "notes_md": notes})), nil
		}
		if len(req.Tools) == 1 {
			return submit("Merged notes", "# Merged\n\n"+fmt.Sprint(strings.Count(req.Messages[0].Text, "--- partial result "))+" parts")
		}
		last := req.Messages[len(req.Messages)-1]
		if len(last.ToolResults) == 0 {
			return fake.Reply("", fake.Call("l", "list_materials", struct{}{})), nil
		}
		text := last.ToolResults[0].Content
		if req.Messages[len(req.Messages)-2].ToolCalls[0].Name == "list_materials" {
			var listing struct {
				Materials []struct {
					ID int64 `json:"id"`
				} `json:"materials"`
			}
			if err := json.Unmarshal([]byte(text), &listing); err != nil {
				return nil, err
			}
			ids := []int64{}
			for _, material := range listing.Materials {
				ids = append(ids, material.ID)
			}
			return fake.Reply("", fake.Call("r", "read_materials", map[string]any{"ids": ids})), nil
		}
		m.mu.Lock()
		m.read = append(m.read, text)
		m.mu.Unlock()
		return submit("Notes", "# Notes\n\nread "+fmt.Sprint(len(text))+" bytes")
	}), nil
}

// lecture is a text material long enough to count as content.
const lecture = "Operating Systems, week 1.\nA process is a program in execution. A thread shares its address space.\n"

func testKey(owner string) string {
	return "sk-" + owner + "-" + base64.RawURLEncoding.EncodeToString([]byte(owner+" secret key material"))
}

// serve runs one prepared request through the server.
func newRecorder(e *env, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}
