package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"harness/internal/llm"
	"harness/internal/llm/llmtest"
	"harness/internal/llm/providers"
)

type modelsView struct {
	Models []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"models"`
	Recommended string `json:"recommended"`
}

// upstream plays a provider that knows one key: it lists models to it,
// rejects any other key quoting it back, and answers every model call with
// status call.
type upstream struct {
	key  string
	call int
	mu   sync.Mutex
	gets int
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	sent := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if sent != u.key {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"Incorrect API key provided: `+sent+`"}}`)
		return
	}
	if r.Method == http.MethodGet {
		u.mu.Lock()
		u.gets++
		u.mu.Unlock()
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"deepseek-v4-pro"},{"id":"deepseek-flash"},{"id":"text-embedding-1"},{"id":"llama-5-70b"}]}`)
		return
	}
	w.WriteHeader(u.call)
	_, _ = io.WriteString(w, `{"error":{"type":"authentication_error","code":"invalid_api_key"}}`)
}

func (u *upstream) listed() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.gets
}

// realProviders runs the real providers against srv.
func realProviders(srv *httptest.Server) (func(*options), *llmtest.Route) {
	client, route := llmtest.Client(srv)
	return func(o *options) {
		o.provider = func(name, apiKey string) (llm.Provider, error) { return providers.New(name, apiKey, client) }
		o.custom = func(base, apiKey string) llm.Provider { return providers.NewCustom(base, apiKey, client) }
	}, route
}

func TestModelsAreListedForTheKeyThenSavedWithIt(t *testing.T) {
	key := testKey("alice")
	up := &upstream{key: key, call: http.StatusOK}
	srv := httptest.NewServer(up)
	defer srv.Close()
	withProviders, _ := realProviders(srv)
	e := newEnv(t, withProviders)
	alice := e.signIn("alice@example.com")
	var seen strings.Builder
	list := func(body map[string]string) *httptest.ResponseRecorder {
		rec := alice.do(http.MethodPost, "/api/keys/deepseek/models", body)
		seen.Write(rec.Body.Bytes())
		return rec
	}

	got := expect[modelsView](t, list(map[string]string{"key": " " + key + "\n"}), http.StatusOK)
	if got.Recommended != "deepseek-flash" || len(got.Models) != 3 || got.Models[0].ID != "deepseek-flash" || got.Models[1].ID != "deepseek-v4-pro" {
		t.Fatalf("models: %+v", got)
	}
	// Going back and forth in the dialog asks the provider once.
	expect[modelsView](t, list(map[string]string{"key": key}), http.StatusOK)
	if up.listed() != 1 {
		t.Errorf("the provider was asked %d times, want 1", up.listed())
	}

	// A wrong key is refused on the spot, in words, and quoted nowhere.
	wrong := testKey("mallory")
	refused(t, "wrong key", list(map[string]string{"key": wrong}), http.StatusBadRequest, "key_rejected")
	refused(t, "not a key", list(map[string]string{"key": "sk-short"}), http.StatusBadRequest, "invalid_key")
	refused(t, "no stored key", list(map[string]string{}), http.StatusConflict, "key_missing")
	refused(t, "unknown provider", alice.do(http.MethodPost, "/api/keys/fake/models", map[string]string{"key": key}), http.StatusBadRequest, "unknown_provider")

	// Saved with the model picked from the list: the key is known to work.
	saved := expect[keyView](t, alice.do(http.MethodPut, "/api/keys/deepseek", map[string]string{"key": key, "model": "deepseek-v4-pro"}), http.StatusOK)
	if saved.Model != "deepseek-v4-pro" || saved.CheckedAt == 0 || saved.Problem != "" || saved.BaseURL != "" {
		t.Fatalf("saved: %+v", saved)
	}
	// Changing the model later lists with the stored key, and keeps the key.
	expect[modelsView](t, list(map[string]string{}), http.StatusOK)
	changed := expect[keyView](t, alice.do(http.MethodPut, "/api/keys/deepseek", map[string]string{"model": "deepseek-flash"}), http.StatusOK)
	if changed.Model != "deepseek-flash" || changed.Last4 != key[len(key)-4:] {
		t.Fatalf("model change: %+v", changed)
	}
	refused(t, "model change without a stored key", alice.do(http.MethodPut, "/api/keys/openai", map[string]string{"model": "gpt-6.2-astra"}), http.StatusBadRequest, "invalid_key")

	for _, secret := range []string{key, wrong} {
		mustNotContain(t, "a model list response", []byte(seen.String()), secret)
		mustNotContain(t, "the log", []byte(e.logs.String()), secret)
	}
}

func TestOpenAICompatibleProviderAtTheUsersAddress(t *testing.T) {
	key := testKey("alice")
	up := &upstream{key: key, call: http.StatusUnauthorized}
	srv := httptest.NewServer(up)
	defer srv.Close()
	withProviders, route := realProviders(srv)
	e := newEnv(t, withProviders)
	alice := e.signIn("alice@example.com")
	models := func(base string) *httptest.ResponseRecorder {
		return alice.do(http.MethodPost, "/api/keys/custom/models", map[string]string{"key": key, "base_url": base})
	}

	for _, base := range []string{"", "http://llm.example.com/v1", "https://llm.example.com:8080/v1", "llm.example.com"} {
		refused(t, "address "+base, models(base), http.StatusBadRequest, "invalid_base_url")
	}
	got := expect[modelsView](t, models("https://LLM.example.com/v1/"), http.StatusOK)
	if got.Recommended != "" || len(got.Models) != 3 {
		t.Fatalf("models: %+v", got)
	}
	refused(t, "no model", alice.do(http.MethodPut, "/api/keys/custom", map[string]string{"key": key, "base_url": "https://llm.example.com/v1"}), http.StatusBadRequest, "invalid_model")
	saved := expect[keyView](t, alice.do(http.MethodPut, "/api/keys/custom", map[string]string{"key": key, "model": "llama-5-70b", "base_url": "https://llm.example.com/v1"}), http.StatusOK)
	if saved.BaseURL != "https://llm.example.com/v1" || saved.CheckedAt == 0 {
		t.Fatalf("saved: %+v", saved)
	}

	// A job runs at that address; the provider now refuses the key, which
	// the settings then show.
	course := alice.course("OS")
	job := alice.await(alice.job(course, "custom", alice.material(course, "w1.txt", lecture)))
	if job.Status != "failed" || job.Error.Code != "provider_auth" {
		t.Fatalf("job: %+v", job)
	}
	urls := route.URLs()
	if last := urls[len(urls)-1]; last != "https://llm.example.com/v1/chat/completions" {
		t.Errorf("the job called %s", last)
	}
	keys := expect[[]keyView](t, alice.do(http.MethodGet, "/api/keys", nil), http.StatusOK)
	if len(keys) != 1 || keys[0].Problem != "auth" {
		t.Fatalf("after the refusal: %+v", keys)
	}
	// Saving the key again forgets the refusal.
	saved = expect[keyView](t, alice.do(http.MethodPut, "/api/keys/custom", map[string]string{"key": key, "model": "llama-5-70b", "base_url": "https://llm.example.com/v1"}), http.StatusOK)
	if saved.Problem != "" {
		t.Errorf("after saving again: %+v", saved)
	}
	mustNotContain(t, "the log", []byte(e.logs.String()), key)
}
