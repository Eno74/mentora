package anthropic

import (
	"context"
	"errors"
	"strings"
	"testing"

	"harness/internal/llm"
)

func TestStreamHandsOutTextAsItArrives(t *testing.T) {
	p, _, _, bodies := serve(t, 200, `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":40,"output_tokens":1,"cache_read_input_tokens":10}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: ping
data: {"type": "ping"}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"표본이 "}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"커지면 [p.5]"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":12}}

event: message_stop
data: {"type":"message_stop"}

`)
	var pieces []string
	resp, err := p.Stream(context.Background(), llm.Request{Model: "claude-sonnet-5-5", System: "tutor", MaxTokens: 100,
		Messages: []llm.Message{{Role: llm.RoleUser, Text: "왜?"}}}, func(s string) { pieces = append(pieces, s) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pieces, "|") != "표본이 |커지면 [p.5]" || resp.Message.Text != "표본이 커지면 [p.5]" {
		t.Fatalf("pieces %q, text %q", pieces, resp.Message.Text)
	}
	if resp.Stop != llm.StopEnd || resp.Usage.InputTokens != 50 || resp.Usage.OutputTokens != 12 {
		t.Fatalf("response %+v", resp)
	}
	if string((*bodies)[0]["stream"]) != "true" {
		t.Errorf("stream not asked for: %s", (*bodies)[0]["stream"])
	}
}

func TestStreamFailures(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		kind   llm.ErrorKind
	}{
		"refused at once":    {429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down sk-ant-SECRET"}}`, llm.KindRateLimit},
		"overloaded midway":  {200, "event: message_start\ndata: {\"message\":{\"usage\":{}}}\n\nevent: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n\n", llm.KindUnavailable},
		"cut before the end": {200, "event: content_block_delta\ndata: {\"delta\":{\"type\":\"text_delta\",\"text\":\"half\"}}\n\n", llm.KindNetwork},
	}
	for name, c := range cases {
		p, _, _, _ := serve(t, c.status, c.body)
		_, err := p.Stream(context.Background(), llm.Request{Model: "m", MaxTokens: 10, Messages: []llm.Message{{Role: llm.RoleUser, Text: "x"}}}, func(string) {})
		var e *llm.Error
		if !errors.As(err, &e) || e.Kind != c.kind || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v, want kind %s", name, err, c.kind)
		}
	}
	p, _, _, _ := serve(t, 200, "")
	_, err := p.Stream(context.Background(), llm.Request{Model: "m", Tools: []llm.Tool{{Name: "x"}}}, func(string) {})
	if err == nil {
		t.Error("a request with tools was streamed")
	}
}
