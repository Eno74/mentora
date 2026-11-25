package openai

import (
	"context"
	"encoding/base64"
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

const testKey = "sk-test-0123456789abcdefghij-SECRET"

type captured struct {
	header http.Header
	body   map[string]json.RawMessage
}

// serve answers successive requests with the given bodies (the last one
// repeats) and returns the provider plus what the server received.
func serve(t *testing.T, name string, status int, bodies ...string) (*Provider, *llmtest.Route, *[]captured) {
	t.Helper()
	var got []captured
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]json.RawMessage
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		got = append(got, captured{header: r.Header, body: decoded})
		w.WriteHeader(status)
		_, _ = io.WriteString(w, bodies[min(len(got), len(bodies))-1])
	}))
	t.Cleanup(srv.Close)
	client, route := llmtest.Client(srv)
	p, err := New(name, testKey, client)
	if err != nil {
		t.Fatal(err)
	}
	return p, route, &got
}

func messages(t *testing.T, c captured) []map[string]json.RawMessage {
	t.Helper()
	var out []map[string]json.RawMessage
	if err := json.Unmarshal(c.body["messages"], &out); err != nil {
		t.Fatal(err)
	}
	return out
}

const plainReply = `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`

func TestOnlyNamedProvidersExist(t *testing.T) {
	for _, name := range []string{"", "https://evil.example/v1", "evil.example", "localhost"} {
		if _, err := New(name, testKey, nil); err == nil {
			t.Errorf("New(%q) built a provider", name)
		}
	}
}

func TestEachProviderGetsItsOwnEndpointAndRequestDialect(t *testing.T) {
	cases := []struct {
		name, url, systemRole, limitField, otherField string
	}{
		{"deepseek", "https://api.deepseek.com/chat/completions", "system", "max_tokens", "max_completion_tokens"},
		{"openai", "https://api.openai.com/v1/chat/completions", "developer", "max_completion_tokens", "max_tokens"},
		{"openrouter", "https://openrouter.ai/api/v1/chat/completions", "system", "max_tokens", "max_completion_tokens"},
		{"deploy", "https://api-cdn.deploy.com/api/v1/chat/completions", "system", "max_completion_tokens", "max_tokens"},
	}
	for _, c := range cases {
		p, route, got := serve(t, c.name, 200, plainReply)
		resp, err := p.Complete(context.Background(), llm.Request{
			Model: "m", System: "be brief", MaxTokens: 4096,
			Messages: []llm.Message{{Role: llm.RoleUser, Text: "hi"}},
			Tools:    []llm.Tool{{Name: "read", Description: "read it", Schema: json.RawMessage(`{"type":"object"}`)}},
		})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if urls := route.URLs(); urls[0] != c.url {
			t.Errorf("%s: requested %s, want %s", c.name, urls[0], c.url)
		}
		req := (*got)[0]
		if req.header.Get("Authorization") != "Bearer "+testKey {
			t.Errorf("%s: wrong Authorization header", c.name)
		}
		if string(req.body[c.limitField]) != "4096" {
			t.Errorf("%s: %s=%s, want 4096", c.name, c.limitField, req.body[c.limitField])
		}
		if _, ok := req.body[c.otherField]; ok {
			t.Errorf("%s: must not send %s", c.name, c.otherField)
		}
		msgs := messages(t, req)
		if string(msgs[0]["role"]) != `"`+c.systemRole+`"` || string(msgs[0]["content"]) != `"be brief"` {
			t.Errorf("%s: instruction message is %s %s", c.name, msgs[0]["role"], msgs[0]["content"])
		}
		if want := `[{"type":"function","function":{"name":"read","description":"read it","parameters":{"type":"object"}}}]`; string(req.body["tools"]) != want {
			t.Errorf("%s: tools %s", c.name, req.body["tools"])
		}
		if resp.Message.Text != "ok" || resp.Stop != llm.StopEnd || resp.Usage != (llm.Usage{InputTokens: 7, OutputTokens: 3}) {
			t.Errorf("%s: response %+v", c.name, resp)
		}
	}
}

func TestPicturesGoOnlyToAnEndpointThatTakesThem(t *testing.T) {
	jpeg, png := []byte("\xff\xd8\xff jpeg bytes"), []byte("\x89PNG png bytes")
	req := llm.Request{Model: "deepseek-ai/deepseek-v4.1-flash-1017", Messages: []llm.Message{{Role: llm.RoleUser, Text: "describe the poster", Images: []llm.Image{
		{MediaType: "image/jpeg", Data: jpeg},
		{MediaType: "image/png", Data: png},
	}}}}
	p, _, got := serve(t, "deploy", 200, plainReply)
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	want := `[{"type":"text","text":"describe the poster"},` +
		`{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,` + base64.StdEncoding.EncodeToString(jpeg) + `"}},` +
		`{"type":"image_url","image_url":{"url":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(png) + `"}}]`
	if msgs := messages(t, (*got)[0]); len(msgs) != 1 || string(msgs[0]["role"]) != `"user"` || string(msgs[0]["content"]) != want {
		t.Errorf("user turn: %v", msgs)
	}
	// The others refuse the request rather than drop the pictures unseen.
	for _, name := range []string{"deepseek", "openai", "openrouter"} {
		p, _, got := serve(t, name, 200, plainReply)
		_, err := p.Complete(context.Background(), req)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != "images_not_supported" || len(*got) != 0 {
			t.Errorf("%s: err=%v, %d requests sent", name, err, len(*got))
		}
	}
}

// DeepSeek thinks by default and answers HTTP 400 when a request with tools
// does not carry back the reasoning_content of every earlier assistant turn.
func TestDeepSeekToolLoopCarriesReasoningBack(t *testing.T) {
	first := `{"choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_content":"I need the date first.","tool_calls":[{"index":0,"id":"call_00_a","type":"function","function":{"name":"get_date","arguments":"{}"}}],"annotations":[]},"logprobs":null,"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":50,"completion_tokens":20,"total_tokens":70}}`
	second := `{"choices":[{"index":0,"message":{"role":"assistant","content":"It is the 19th.","reasoning_content":"Done."},"finish_reason":"stop"}],"usage":{"prompt_tokens":90,"completion_tokens":10}}`
	// The keep-alive DeepSeek sends while a request waits is blank lines before the JSON.
	p, _, got := serve(t, "deepseek", 200, "\n\n\n"+first, second)
	ctx := context.Background()
	tools := []llm.Tool{{Name: "get_date", Schema: json.RawMessage(`{"type":"object"}`)}}
	history := []llm.Message{{Role: llm.RoleUser, Text: "what day is it"}}

	resp, err := p.Complete(ctx, llm.Request{Model: "deepseek-flash", Messages: history, Tools: tools, MaxTokens: 100})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Stop != llm.StopToolUse || len(resp.Message.ToolCalls) != 1 {
		t.Fatalf("first response: %+v", resp)
	}
	call := resp.Message.ToolCalls[0]
	if call.ID != "call_00_a" || call.Name != "get_date" || string(call.Input) != "{}" {
		t.Fatalf("tool call: %+v", call)
	}
	history = append(history, resp.Message, llm.Message{Role: llm.RoleUser, ToolResults: []llm.ToolResult{{CallID: call.ID, Content: "2026-04-19"}}})
	if _, err := p.Complete(ctx, llm.Request{Model: "deepseek-flash", Messages: history, Tools: tools, MaxTokens: 100}); err != nil {
		t.Fatal(err)
	}

	msgs := messages(t, (*got)[1])
	if len(msgs) != 3 {
		t.Fatalf("second request has %d messages, want user, assistant, tool", len(msgs))
	}
	assistant := msgs[1]
	if string(assistant["role"]) != `"assistant"` || string(assistant["reasoning_content"]) != `"I need the date first."` {
		t.Fatalf("assistant turn lost its reasoning: %v", assistant)
	}
	if string(assistant["content"]) != `""` || !strings.Contains(string(assistant["tool_calls"]), `"id":"call_00_a"`) {
		t.Fatalf("assistant turn: content=%s tool_calls=%s", assistant["content"], assistant["tool_calls"])
	}
	if _, ok := assistant["annotations"]; ok {
		t.Fatal("output-only field annotations was sent back")
	}
	tool := msgs[2]
	if string(tool["role"]) != `"tool"` || string(tool["tool_call_id"]) != `"call_00_a"` || string(tool["content"]) != `"2026-04-19"` {
		t.Fatalf("tool message: %v", tool)
	}
}

func TestOpenRouterReasoningDetailsAreCarriedBack(t *testing.T) {
	details := `[{"type":"reasoning.encrypted","data":"abc","id":"r1"}]`
	p, _, got := serve(t, "openrouter", 200, plainReply)
	wire := `{"role":"assistant","content":null,"reasoning_details":` + details + `,"tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{\"id\":1}"}}]}`
	_, err := p.Complete(context.Background(), llm.Request{Model: "m", Messages: []llm.Message{
		{Role: llm.RoleUser, Text: "go"},
		{Role: llm.RoleAssistant, Wire: json.RawMessage(wire)},
		{Role: llm.RoleUser, Text: "last step", ToolResults: []llm.ToolResult{{CallID: "c1", Content: "no such id", IsError: true}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	msgs := messages(t, (*got)[0])
	if string(msgs[1]["reasoning_details"]) != details || string(msgs[1]["content"]) != "null" {
		t.Fatalf("assistant turn: %v", msgs[1])
	}
	// The tool role has no error flag, and text after tool results is its own user message.
	if string(msgs[2]["content"]) != `"ERROR: no such id"` || string(msgs[3]["role"]) != `"user"` || string(msgs[3]["content"]) != `"last step"` {
		t.Fatalf("tool result and trailing text: %v %v", msgs[2], msgs[3])
	}
}

func TestAssistantTurnWithoutWireIsBuiltFromItsParts(t *testing.T) {
	p, _, got := serve(t, "deepseek", 200, plainReply)
	_, err := p.Complete(context.Background(), llm.Request{Model: "m", Messages: []llm.Message{
		{Role: llm.RoleUser, Text: "go"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read", Input: json.RawMessage(`{"id":1}`)}}},
		{Role: llm.RoleUser, ToolResults: []llm.ToolResult{{CallID: "c1", Content: ""}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	msgs := messages(t, (*got)[0])
	want := `[{"id":"c1","type":"function","function":{"name":"read","arguments":"{\"id\":1}"}}]`
	if string(msgs[1]["tool_calls"]) != want || string(msgs[1]["content"]) != "null" {
		t.Fatalf("assistant turn: %v", msgs[1])
	}
	if string(msgs[2]["content"]) != `"(empty)"` {
		t.Fatalf("empty tool result was sent as %s", msgs[2]["content"])
	}
}

func TestToolArgumentsThatAreNotJSON(t *testing.T) {
	reply := `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[
		{"id":"a","type":"function","function":{"name":"x","arguments":""}},
		{"id":"b","type":"function","function":{"name":"y","arguments":"{\"id\": 1"}}
	]},"finish_reason":"tool_calls"}],"usage":{}}`
	p, _, _ := serve(t, "deepseek", 200, reply)
	resp, err := p.Complete(context.Background(), llm.Request{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.Message.ToolCalls[0].Input) != "{}" || string(resp.Message.ToolCalls[1].Input) != "null" {
		t.Fatalf("inputs: %s and %s", resp.Message.ToolCalls[0].Input, resp.Message.ToolCalls[1].Input)
	}
}

func TestFinishReasons(t *testing.T) {
	reply := func(reason, extra string) string {
		return `{"choices":[{"message":{"role":"assistant","content":"x"` + extra + `},"finish_reason":"` + reason + `"}],"usage":{}}`
	}
	for _, c := range []struct {
		body string
		want llm.StopReason
	}{
		{reply("stop", ""), llm.StopEnd},
		{reply("length", ""), llm.StopMaxTokens},
		{reply("content_filter", ""), llm.StopRefusal},
		{reply("stop", `,"refusal":"I cannot help with that."`), llm.StopRefusal},
		{reply("stop", `,"refusal":null`), llm.StopEnd},
	} {
		p, _, _ := serve(t, "openai", 200, c.body)
		resp, err := p.Complete(context.Background(), llm.Request{Model: "m"})
		if err != nil {
			t.Errorf("%s: %v", c.body, err)
		} else if resp.Stop != c.want {
			t.Errorf("%s: stop=%q, want %q", c.body, resp.Stop, c.want)
		}
	}
	// DeepSeek ends a generation it could not finish with a finish_reason, not an HTTP error.
	for _, reason := range []string{"insufficient_system_resource", "aborted"} {
		p, _, _ := serve(t, "deepseek", 200, reply(reason, ""))
		_, err := p.Complete(context.Background(), llm.Request{Model: "m"})
		var e *llm.Error
		if !errors.As(err, &e) || e.Kind != llm.KindUnavailable || e.Code != reason {
			t.Errorf("%s: got %v", reason, err)
		}
	}
}

func TestErrorsAreClassifiedAndCarryNoUpstreamText(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   llm.ErrorKind
		code   string
	}{
		// OpenAI quotes part of the key in this message.
		{"openai", 401, `{"error":{"message":"Incorrect API key provided: ` + testKey + `","type":"invalid_request_error","code":"invalid_api_key"}}`, llm.KindAuth, "invalid_api_key"},
		{"openai", 429, `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`, llm.KindRateLimit, "rate_limit_exceeded"},
		{"openai", 429, `{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`, llm.KindBilling, "insufficient_quota"},
		{"openai", 400, `{"error":{"message":"maximum context length is ...","type":"invalid_request_error","code":"context_length_exceeded"}}`, llm.KindTooLarge, "context_length_exceeded"},
		{"openai", 404, `{"error":{"message":"The model does not exist","type":"invalid_request_error","code":"model_not_found"}}`, llm.KindNotFound, "model_not_found"},
		{"deepseek", 401, `{"error":{"message":"Authentication Fails, Your api key: ****CRET is invalid","type":"authentication_error","param":null,"code":"invalid_request_error"}}`, llm.KindAuth, "invalid_request_error"},
		{"deepseek", 402, `{"error":{"message":"Insufficient Balance","type":"unknown_error","code":"invalid_request_error"}}`, llm.KindBilling, "invalid_request_error"},
		{"deepseek", 422, `{"error":{"message":"Invalid Parameters","type":"invalid_request_error","code":null}}`, llm.KindInvalid, "invalid_request_error"},
		{"deepseek", 429, `{"error":{"message":"Rate Limit Reached"}}`, llm.KindRateLimit, ""},
		{"deepseek", 503, `Service Unavailable`, llm.KindUnavailable, ""},
		{"openrouter", 402, `{"error":{"code":402,"message":"Insufficient credits"}}`, llm.KindBilling, "402"},
		// OpenRouter reports a failure during generation inside a 200 response.
		{"openrouter", 200, `{"error":{"code":429,"message":"rate limited upstream"}}`, llm.KindRateLimit, "429"},
		{"openrouter", 200, `{"choices":[{"error":{"code":502,"message":"provider returned error"},"message":{"role":"assistant","content":""},"finish_reason":"error"}]}`, llm.KindUnavailable, "502"},
		{"openrouter", 200, `{"choices":[]}`, llm.KindProtocol, "no_choices"},
		// Deploy's documented errors: a body without the error object, and 405 for a paused (unpaid) organization.
		{"deploy", 401, `Invalid or expired token`, llm.KindAuth, ""},
		{"deploy", 405, `{"status_code":405,"message":"Your Organization is currently paused. Please check your account balance"}`, llm.KindBilling, ""},
		{"deploy", 429, `{"status_code":429,"message":"Too Many Requests"}`, llm.KindRateLimit, ""},
		{"openai", 405, `{"error":{"message":"Method Not Allowed"}}`, llm.KindInvalid, ""},
	}
	for _, c := range cases {
		p, _, _ := serve(t, c.name, c.status, c.body)
		_, err := p.Complete(context.Background(), llm.Request{Model: "m"})
		var e *llm.Error
		if !errors.As(err, &e) {
			t.Fatalf("%s %d: error %v is not *llm.Error", c.name, c.status, err)
		}
		if e.Kind != c.want || e.Code != c.code || e.Provider != c.name {
			t.Errorf("%s %d %s: got kind=%s code=%q", c.name, c.status, c.body, e.Kind, e.Code)
		}
		for _, leak := range []string{testKey, "CRET", "Incorrect API key", "Insufficient Balance", "exceeded your current"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s %d: error text %q leaks upstream text %q", c.name, c.status, err, leak)
			}
		}
	}
}
