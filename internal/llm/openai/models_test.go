package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"harness/internal/llm"
	"harness/internal/llm/llmtest"
)

// lists answers every GET with status and body, and keeps the headers.
func lists(t *testing.T, status int, body string) (*http.Client, *llmtest.Route, *[]http.Header) {
	t.Helper()
	var got []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("%s %s, want GET", r.Method, r.URL)
		}
		got = append(got, r.Header.Clone())
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	client, route := llmtest.Client(srv)
	return client, route, &got
}

func TestModelsAreListedWithTheKeyAndWithoutNonChatModels(t *testing.T) {
	body := `{"object":"list","data":[
		{"id":"gpt-6.2-astra","object":"model"},
		{"id":"text-embedding-3-large"},
		{"id":"gpt-6-tts"},
		{"id":"models/gemini-4-neon"},
		{"id":"bad model id"},
		{"id":"vendor/chat-1","name":"Vendor: Chat 1"}]}`
	for _, c := range []struct{ name, url string }{
		{"deepseek", "https://api.deepseek.com/models"},
		{"openai", "https://api.openai.com/v1/models"},
		{"deploy", "https://api-cdn.deploy.com/api/v1/models"},
		{"google", "https://generativelanguage.googleapis.com/v1beta/openai/models"},
	} {
		client, route, got := lists(t, http.StatusOK, body)
		p, err := New(c.name, testKey, client)
		if err != nil {
			t.Fatal(err)
		}
		models, err := p.Models(context.Background())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		want := []llm.Model{{ID: "gpt-6.2-astra"}, {ID: "gemini-4-neon"}, {ID: "vendor/chat-1", Name: "Vendor: Chat 1"}}
		if len(models) != len(want) {
			t.Fatalf("%s: models %+v", c.name, models)
		}
		for i := range want {
			if models[i] != want[i] {
				t.Errorf("%s: model %d is %+v, want %+v", c.name, i, models[i], want[i])
			}
		}
		if urls := route.URLs(); len(urls) != 1 || urls[0] != c.url {
			t.Errorf("%s: requested %v, want %s", c.name, urls, c.url)
		}
		if (*got)[0].Get("Authorization") != "Bearer "+testKey {
			t.Errorf("%s: the key was not sent", c.name)
		}
	}
}

func TestOpenRouterChecksTheKeyBeforeItsOpenList(t *testing.T) {
	client, route, _ := lists(t, http.StatusUnauthorized, `{"error":{"code":401,"message":"No auth credentials found"}}`)
	p, _ := New("openrouter", testKey, client)
	_, err := p.Models(context.Background())
	var e *llm.Error
	if !errors.As(err, &e) || e.Kind != llm.KindAuth {
		t.Fatalf("wrong key: %v", err)
	}
	if urls := route.URLs(); len(urls) != 1 || urls[0] != "https://openrouter.ai/api/v1/key" {
		t.Errorf("requested %v", urls)
	}
}

func TestModelListRefusalsAreClassified(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		kind   llm.ErrorKind
	}{
		{"openai", 401, `{"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"Incorrect API key provided: ` + testKey + `"}}`, llm.KindAuth},
		// Google answers a wrong key with 400 API_KEY_INVALID.
		{"google", 400, `[{"error":{"code":400,"message":"API key not valid.","status":"INVALID_ARGUMENT"}}]`, llm.KindAuth},
		{"deepseek", 402, `{"error":{"type":"insufficient_balance"}}`, llm.KindBilling},
		// No list at this address: not a missing model.
		{"deploy", 404, `not found`, llm.KindProtocol},
	}
	for _, c := range cases {
		client, _, _ := lists(t, c.status, c.body)
		p, _ := New(c.name, testKey, client)
		_, err := p.Models(context.Background())
		var e *llm.Error
		if !errors.As(err, &e) || e.Kind != c.kind {
			t.Errorf("%s %d: %v, want %s", c.name, c.status, err, c.kind)
		}
		if err != nil && strings.Contains(err.Error(), testKey) {
			t.Errorf("%s: the error quotes the key", c.name)
		}
	}
}

func TestCustomProviderUsesTheGivenAddress(t *testing.T) {
	client, route, _ := lists(t, http.StatusOK, `{"data":[{"id":"llama-5-70b"}]}`)
	p := NewCustom("https://llm.example.com/v1", testKey, client)
	models, err := p.Models(context.Background())
	if err != nil || len(models) != 1 || models[0].ID != "llama-5-70b" {
		t.Fatalf("models %+v, %v", models, err)
	}
	if urls := route.URLs(); urls[0] != "https://llm.example.com/v1/models" {
		t.Errorf("requested %v", urls)
	}
}
