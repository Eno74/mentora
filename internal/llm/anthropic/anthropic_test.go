package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"harness/internal/llm"
	"harness/internal/llm/llmtest"
)

const testKey = "sk-ant-test-0123456789abcdefghij-SECRET"

// serve answers every request with status and body and returns what it received.
func serve(t *testing.T, status int, body string) (*Provider, *llmtest.Route, *[]*http.Request, *[]map[string]json.RawMessage) {
	t.Helper()
	var requests []*http.Request
	var bodies []map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]json.RawMessage
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		requests = append(requests, r)
		bodies = append(bodies, decoded)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	client, route := llmtest.Client(srv)
	return New(testKey, client), route, &requests, &bodies
}

func TestCompleteSendsToolsAndReadsToolCalls(t *testing.T) {
	p, route, requests, bodies := serve(t, 200, `{
		"content": [
			{"type": "thinking", "thinking": "plan", "signature": "sig-1"},
			{"type": "text", "text": "Reading."},
			{"type": "tool_use", "id": "toolu_1", "name": "read_material", "input": {"id": 7}}
		],
		"stop_reason": "tool_use",
		"usage": {"input_tokens": 100, "output_tokens": 30, "cache_read_input_tokens": 50, "cache_creation_input_tokens": 5}
	}`)
	resp, err := p.Complete(context.Background(), llm.Request{
		Model:     "claude-sonnet-5-5",
		System:    "be brief",
		MaxTokens: 1000,
		Messages:  []llm.Message{{Role: llm.RoleUser, Text: "summarize"}},
		Tools:     []llm.Tool{{Name: "read_material", Description: "read", Schema: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := route.URLs(); len(got) != 1 || got[0] != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("requested %v", got)
	}
	r := (*requests)[0]
	if r.Header.Get("X-Api-Key") != testKey || r.Header.Get("Anthropic-Version") != "2026-10-21" {
		t.Fatalf("headers: key set=%v version=%q", r.Header.Get("X-Api-Key") != "", r.Header.Get("Anthropic-Version"))
	}
	body := (*bodies)[0]
	if string(body["system"]) != `"be brief"` || string(body["max_tokens"]) != "1000" {
		t.Fatalf("body: system=%s max_tokens=%s", body["system"], body["max_tokens"])
	}
	if !strings.Contains(string(body["tools"]), `"input_schema":{"type":"object"}`) {
		t.Fatalf("tools: %s", body["tools"])
	}
	for _, removed := range []string{"temperature", "top_p", "top_k"} {
		if _, ok := body[removed]; ok {
			t.Fatalf("%s must not be sent to API version 2026-10-21", removed)
		}
	}
	if resp.Stop != llm.StopToolUse || resp.Message.Text != "Reading." {
		t.Fatalf("stop=%q text=%q", resp.Stop, resp.Message.Text)
	}
	if len(resp.Message.ToolCalls) != 1 || resp.Message.ToolCalls[0].ID != "toolu_1" || string(resp.Message.ToolCalls[0].Input) != `{"id": 7}` {
		t.Fatalf("tool calls: %+v", resp.Message.ToolCalls)
	}
	if resp.Usage != (llm.Usage{InputTokens: 155, OutputTokens: 30}) {
		t.Fatalf("usage: %+v", resp.Usage)
	}
}

// A thinking block is signed; the API rejects a tool-use conversation in which
// it comes back altered or missing.
func TestAssistantTurnIsReplayedUnchanged(t *testing.T) {
	content := `[{"type":"thinking","thinking":"plan","signature":"sig-1"},{"type":"tool_use","id":"toolu_1","name":"read","input":{"id":7}}]`
	p, _, _, bodies := serve(t, 200, `{"content": [{"type":"text","text":"done"}], "stop_reason": "end_turn", "usage": {}}`)
	_, err := p.Complete(context.Background(), llm.Request{Model: "m", MaxTokens: 10, Messages: []llm.Message{
		{Role: llm.RoleUser, Text: "go"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "toolu_1", Name: "read"}}, Wire: json.RawMessage(content)},
		{Role: llm.RoleUser, Text: "one step left", ToolResults: []llm.ToolResult{{CallID: "toolu_1", Content: "page text"}, {CallID: "toolu_2", Content: "no such page", IsError: true}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal((*bodies)[0]["messages"], &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 || messages[1].Role != "assistant" || string(messages[1].Content) != content {
		t.Fatalf("assistant turn: %s", messages[1].Content)
	}
	want := `[{"type":"tool_result","tool_use_id":"toolu_1","content":"page text"},{"type":"tool_result","tool_use_id":"toolu_2","content":"no such page","is_error":true},{"type":"text","text":"one step left"}]`
	if string(messages[2].Content) != want {
		t.Fatalf("tool results:\n got %s\nwant %s", messages[2].Content, want)
	}
}

func TestStopReasons(t *testing.T) {
	for reason, want := range map[string]llm.StopReason{
		"end_turn":                      llm.StopEnd,
		"max_tokens":                    llm.StopMaxTokens,
		"refusal":                       llm.StopRefusal,
		"model_context_window_exceeded": llm.StopContext,
	} {
		p, _, _, _ := serve(t, 200, `{"content": [{"type":"text","text":"x"}], "stop_reason": "`+reason+`", "usage": {}}`)
		resp, err := p.Complete(context.Background(), llm.Request{Model: "m", MaxTokens: 10})
		if err != nil {
			t.Errorf("%s: %v", reason, err)
		} else if resp.Stop != want {
			t.Errorf("%s: stop=%q, want %q", reason, resp.Stop, want)
		}
	}
}

func TestErrorsAreClassifiedAndCarryNoUpstreamText(t *testing.T) {
	cases := []struct {
		status int
		typ    string
		want   llm.ErrorKind
	}{
		{401, "authentication_error", llm.KindAuth},
		{402, "billing_error", llm.KindBilling},
		{403, "permission_error", llm.KindPermission},
		{404, "not_found_error", llm.KindNotFound},
		{413, "request_too_large", llm.KindTooLarge},
		{429, "rate_limit_error", llm.KindRateLimit},
		{400, "invalid_request_error", llm.KindInvalid},
		{500, "api_error", llm.KindUnavailable},
		{529, "overloaded_error", llm.KindUnavailable},
	}
	for _, c := range cases {
		// The message quotes the key, as real providers partly do.
		p, _, _, _ := serve(t, c.status, `{"type":"error","error":{"type":"`+c.typ+`","message":"bad key `+testKey+`"}}`)
		_, err := p.Complete(context.Background(), llm.Request{Model: "m", MaxTokens: 10})
		var e *llm.Error
		if !errors.As(err, &e) {
			t.Fatalf("%d: error %v is not *llm.Error", c.status, err)
		}
		if e.Kind != c.want || e.Status != c.status || e.Code != c.typ {
			t.Errorf("%d: got kind=%s status=%d code=%s", c.status, e.Kind, e.Status, e.Code)
		}
		if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "bad key") {
			t.Errorf("%d: error text leaks the upstream message: %s", c.status, err)
		}
	}
}

func TestUnreadableErrorBodyStillClassifiesByStatus(t *testing.T) {
	p, _, _, _ := serve(t, 502, `<html>bad gateway</html>`)
	_, err := p.Complete(context.Background(), llm.Request{Model: "m", MaxTokens: 10})
	var e *llm.Error
	if !errors.As(err, &e) || e.Kind != llm.KindUnavailable || e.Code != "" {
		t.Fatalf("got %v", err)
	}
}

func TestCancelledContextIsReturnedAsIs(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	client, _ := llmtest.Client(srv)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(testKey, client).Complete(ctx, llm.Request{Model: "m", MaxTokens: 10})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	var e *llm.Error
	if errors.As(err, &e) {
		t.Fatalf("a cancellation must not look like a provider failure: %v", err)
	}
}

// A picture goes in the user turn as a base64 image block before the text.
func TestUserTurnWithAPictureSendsItInline(t *testing.T) {
	p, _, _, bodies := serve(t, 200, `{"content": [{"type": "text", "text": "ok"}], "stop_reason": "end_turn", "usage": {"input_tokens": 1, "output_tokens": 1}}`)
	_, err := p.Complete(context.Background(), llm.Request{Model: "m", MaxTokens: 10, Messages: []llm.Message{
		{Role: llm.RoleUser, Text: "read this timetable", Images: []llm.Image{{MediaType: "image/jpeg", Data: []byte("JPEGDATA")}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"SlBFR0RBVEE="}},{"type":"text","text":"read this timetable"}]}]`
	if got := string((*bodies)[0]["messages"]); got != want {
		t.Fatalf("messages: %s", got)
	}
}

func TestModelsAreListedWithTheKey(t *testing.T) {
	var header http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Clone()
		if r.Header.Get("X-Api-Key") != testKey {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"type":"model","id":"claude-opus-5-5","display_name":"Claude Opus 5.5"},{"type":"model","id":"claude-sonnet-5-5","display_name":"Claude Sonnet 5.5"}],"has_more":false}`)
	}))
	t.Cleanup(srv.Close)
	client, route := llmtest.Client(srv)
	models, err := New(testKey, client).Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0] != (llm.Model{ID: "claude-opus-5-5", Name: "Claude Opus 5.5"}) {
		t.Errorf("models %+v", models)
	}
	if urls := route.URLs(); urls[0] != "https://api.anthropic.com/v1/models?limit=1000" {
		t.Errorf("requested %v", urls)
	}
	if header.Get("Anthropic-Version") != version {
		t.Errorf("version header %q", header.Get("Anthropic-Version"))
	}
	_, err = New("sk-ant-wrong-0123456789abcdefghij", client).Models(context.Background())
	var e *llm.Error
	if !errors.As(err, &e) || e.Kind != llm.KindAuth || e.Code != "authentication_error" {
		t.Errorf("wrong key: %v", err)
	}
}
