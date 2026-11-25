package web

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"harness/internal/llm"
	"harness/internal/llm/llmtest"
	"harness/internal/llm/providers"
	"harness/internal/secretbox"
)

// fragments are pieces of a key long enough that finding one anywhere means
// the key, or a usable part of it, leaked.
func fragments(key string) []string {
	return []string{key, key[:12], key[len(key)/2-6 : len(key)/2+6], key[len(key)-12:]}
}

func mustNotContain(t *testing.T, where string, haystack []byte, key string) {
	t.Helper()
	for _, fragment := range fragments(key) {
		if bytes.Contains(haystack, []byte(fragment)) {
			t.Errorf("%s contains part of the API key (%d characters of it)", where, len(fragment))
		}
	}
}

// databaseBytes is everything SQLite has on disk for the service, write-ahead
// log included.
func databaseBytes(t *testing.T, e *env) []byte {
	t.Helper()
	var all []byte
	matches, err := filepath.Glob(filepath.Join(e.dataDir, "study.db*"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("no database files: %v", err)
	}
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, data...)
	}
	return all
}

func TestKeyNeverComesBackFromTheServer(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	key := testKey("alice")
	var seen bytes.Buffer
	record := func(rec *httptest.ResponseRecorder) *httptest.ResponseRecorder {
		seen.Write(rec.Body.Bytes())
		for name, values := range rec.Header() {
			seen.WriteString(name + ": " + strings.Join(values, ",") + "\n")
		}
		return rec
	}
	saved := expect[keyView](t, record(alice.do(http.MethodPut, "/api/keys/deepseek", map[string]string{"key": "  " + key + "\n", "model": "deepseek-v4-pro"})), http.StatusOK)
	if saved.Provider != "deepseek" || saved.Model != "deepseek-v4-pro" || saved.Last4 != key[len(key)-4:] {
		t.Fatalf("saved: %+v", saved)
	}
	course := alice.course("OS")
	material := alice.material(course, "w1.txt", lecture)
	job := alice.job(course, "deepseek", material)
	alice.await(job)
	for _, path := range []string{"/api/keys", "/api/auth/me", "/api/config", "/api/courses", "/api/courses/1", "/api/jobs/1", "/api/tokens"} {
		record(alice.do(http.MethodGet, path, nil))
	}
	mustNotContain(t, "an API response", seen.Bytes(), key)

	// Replace: the new key takes the slot, the default model applies when none is given.
	replacement := testKey("alice-second")
	saved = expect[keyView](t, alice.do(http.MethodPut, "/api/keys/deepseek", map[string]string{"key": replacement}), http.StatusOK)
	keys := expect[[]keyView](t, alice.do(http.MethodGet, "/api/keys", nil), http.StatusOK)
	if len(keys) != 1 || keys[0].Last4 != replacement[len(replacement)-4:] || keys[0].Model != "deepseek-flash" || saved.Model != "deepseek-flash" {
		t.Fatalf("after replacing: %+v", keys)
	}
	// Delete: gone, and a job can no longer start on it.
	expect[struct{}](t, alice.do(http.MethodDelete, "/api/keys/deepseek", nil), http.StatusNoContent)
	if keys := expect[[]keyView](t, alice.do(http.MethodGet, "/api/keys", nil), http.StatusOK); len(keys) != 0 {
		t.Fatalf("after deleting: %+v", keys)
	}
	refused(t, "job without a key", alice.do(http.MethodPost, "/api/courses/1/jobs", map[string]any{"kind": "summary", "provider": "deepseek", "material_ids": []int64{material}}), http.StatusConflict, "key_missing")
	mustNotContain(t, "the database after the key was replaced and deleted", databaseBytes(t, e), key)
}

func TestKeyInputIsChecked(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	put := func(provider string, body map[string]string) *httptest.ResponseRecorder {
		return alice.do(http.MethodPut, "/api/keys/"+provider, body)
	}
	refused(t, "unknown provider", put("fake", map[string]string{"key": testKey("alice")}), http.StatusBadRequest, "unknown_provider")
	refused(t, "a URL as provider", put("https:%2F%2Fevil.example", map[string]string{"key": testKey("alice")}), http.StatusBadRequest, "unknown_provider")
	refused(t, "too short", put("deepseek", map[string]string{"key": "sk-short"}), http.StatusBadRequest, "invalid_key")
	refused(t, "with a line break", put("deepseek", map[string]string{"key": "sk-0123456789\nX-Injected: 1234567890"}), http.StatusBadRequest, "invalid_key")
	refused(t, "model with odd characters", put("deepseek", map[string]string{"key": testKey("alice"), "model": `x","tools":[]`}), http.StatusBadRequest, "invalid_model")
	if strings.Contains(e.logs.String(), testKey("alice")) {
		t.Error("a refused key was logged")
	}
}

// The evidence for "encrypted at rest": with the database files in hand but
// not the master key, the key is not there to be read.
func TestStoredKeyIsNotRecoverableWithoutTheMasterKey(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	key := testKey("alice")
	alice.key("deepseek", key)
	bob.key("deepseek", testKey("bob"))
	// Force everything out of the write-ahead log into the main file too.
	if _, err := e.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, "the database", databaseBytes(t, e), key)

	var sealed []byte
	if err := e.db.QueryRow(`SELECT sealed FROM provider_keys WHERE user_id = ? AND provider = 'deepseek'`, alice.userID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	// The right master key and the right row: this is how a job gets the key.
	context := "provider_keys:" + itoa(alice.userID) + ":deepseek"
	right, _ := secretbox.New(e.masterKey)
	if plain, err := right.Open(sealed, context); err != nil || string(plain) != key {
		t.Fatalf("the service itself cannot open the key: %v", err)
	}
	// Any other master key: nothing.
	for _, fill := range []byte{0, 8, 255} {
		other, _ := secretbox.New(bytes.Repeat([]byte{fill}, 32))
		if plain, err := other.Open(sealed, context); err == nil {
			t.Fatalf("opened with a different master key: %q", plain)
		}
	}
	// The right master key but Alice's ciphertext planted in Bob's row: a job of
	// Bob's must not run on Alice's key.
	if _, err := e.db.Exec(`UPDATE provider_keys SET sealed = ? WHERE user_id = ?`, sealed, bob.userID); err != nil {
		t.Fatal(err)
	}
	course := bob.course("DB")
	job := bob.await(bob.job(course, "deepseek", bob.material(course, "w1.txt", lecture)))
	if job.Status != "failed" || job.Error.Code != "key_unreadable" {
		t.Fatalf("job on a transplanted key: %+v", job)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// The evidence for "never in logs or error messages": the real provider
// implementations call a server that rejects the key and quotes it back, the
// way providers do. Afterwards the key is in neither the log, nor the job's
// stored error, nor any API response, nor the database.
func TestFailedProviderCallDoesNotLeakTheKey(t *testing.T) {
	for _, provider := range []string{"deepseek", "anthropic", "openai", "openrouter"} {
		t.Run(provider, func(t *testing.T) {
			key := testKey("alice-" + provider)
			var calls int
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				sent := r.Header.Get("Authorization") + r.Header.Get("X-Api-Key")
				if !strings.Contains(sent, key) {
					t.Errorf("the provider did not receive the user's key")
				}
				_, _ = io.Copy(io.Discard, r.Body)
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","code":"invalid_api_key","message":"Incorrect API key provided: `+key+`. Authorization: Bearer `+key+`"}}`)
			}))
			defer upstream.Close()
			client, _ := llmtest.Client(upstream)
			e := newEnv(t, func(o *options) {
				o.provider = func(name, apiKey string) (llm.Provider, error) { return providers.New(name, apiKey, client) }
			})
			alice := e.signIn("alice@example.com")
			alice.key(provider, key)
			course := alice.course("OS")
			jobID := alice.job(course, provider, alice.material(course, "w1.txt", lecture))
			job := alice.await(jobID)
			if job.Status != "failed" || job.Error.Code != "provider_auth" || job.Error.Message != "The provider rejected the API key." {
				t.Fatalf("job: %+v", job)
			}
			if calls != 1 {
				t.Errorf("%d calls reached the provider, want 1", calls)
			}
			logs := e.logs.String()
			if !strings.Contains(logs, "provider call failed") || !strings.Contains(logs, "HTTP 401") {
				t.Errorf("the failure was not logged at all:\n%s", logs)
			}
			mustNotContain(t, "the log", []byte(logs), key)
			var responses bytes.Buffer
			for _, path := range []string{"/api/jobs/" + itoa(jobID), "/api/courses/" + itoa(course), "/api/keys"} {
				responses.Write(alice.do(http.MethodGet, path, nil).Body.Bytes())
			}
			mustNotContain(t, "an API response", responses.Bytes(), key)
			if _, err := e.db.ExecContext(context.Background(), `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
				t.Fatal(err)
			}
			mustNotContain(t, "the database", databaseBytes(t, e), key)
		})
	}
}
