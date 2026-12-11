package openai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"harness/internal/llm"
)

func TestStreamHandsOutTextAsItArrives(t *testing.T) {
	p, _, got := serve(t, "openrouter", 200, `: OPENROUTER PROCESSING

data: {"choices":[{"delta":{"role":"assistant","content":""},"finish_reason":null}]}

data: {"choices":[{"delta":{"content":"표본이 "},"finish_reason":null}]}

data: {"choices":[{"delta":{"content":"커지면"},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":7}}

data: [DONE]

`)
	var pieces []string
	resp, err := p.Stream(context.Background(), llm.Request{Model: "m", System: "tutor", MaxTokens: 100,
		Messages: []llm.Message{{Role: llm.RoleUser, Text: "왜?"}}}, func(s string) { pieces = append(pieces, s) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pieces, "|") != "표본이 |커지면" || resp.Message.Text != "표본이 커지면" || resp.Stop != llm.StopEnd {
		t.Fatalf("pieces %q, response %+v", pieces, resp)
	}
	if resp.Usage.InputTokens != 30 || resp.Usage.OutputTokens != 7 {
		t.Fatalf("usage %+v", resp.Usage)
	}
	body := (*got)[0].body
	if string(body["stream"]) != "true" || !strings.Contains(string(body["stream_options"]), "include_usage") {
		t.Errorf("stream options: %s %s", body["stream"], body["stream_options"])
	}
}

func TestStreamFailures(t *testing.T) {
	cases := map[string]struct {
		name, body string
		status     int
		kind       llm.ErrorKind
	}{
		"refused at once":    {"openai", `{"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"sk-SECRET"}}`, 401, llm.KindAuth},
		"failed midway":      {"openrouter", "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: {\"error\":{\"code\":502,\"message\":\"upstream SECRET\"}}\n\n", 200, llm.KindUnavailable},
		"cut before the end": {"deepseek", "data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n", 200, llm.KindNetwork},
	}
	for name, c := range cases {
		p, _, _ := serve(t, c.name, c.status, c.body)
		_, err := p.Stream(context.Background(), llm.Request{Model: "m", Messages: []llm.Message{{Role: llm.RoleUser, Text: "x"}}}, func(string) {})
		var e *llm.Error
		if !errors.As(err, &e) || e.Kind != c.kind || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v, want kind %s", name, err, c.kind)
		}
	}
}

func TestDeployStreamsWithoutUsageOption(t *testing.T) {
	p, _, got := serve(t, "deploy", 200, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n")
	resp, err := p.Stream(context.Background(), llm.Request{Model: "m", Messages: []llm.Message{{Role: llm.RoleUser, Text: "x"}}}, func(string) {})
	if err != nil || resp.Stop != llm.StopMaxTokens {
		t.Fatalf("%+v %v", resp, err)
	}
	if _, ok := (*got)[0].body["stream_options"]; ok {
		t.Error("stream_options sent to a service that does not document it")
	}
}
