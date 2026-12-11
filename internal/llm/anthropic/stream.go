package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"harness/internal/llm"
)

type streamEvent struct {
	Message *struct {
		Usage usage `json:"usage"`
	} `json:"message"`
	Delta *struct {
		Type       string `json:"type"`
		Text       string `json:"text"`
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	Usage *usage `json:"usage"`
	Error *struct {
		Type string `json:"type"`
	} `json:"error"`
}

type usage struct {
	InputTokens         int `json:"input_tokens"`
	OutputTokens        int `json:"output_tokens"`
	CacheCreationTokens int `json:"cache_creation_input_tokens"`
	CacheReadTokens     int `json:"cache_read_input_tokens"`
}

// Stream runs a request without tools and hands out the answer's text as the
// API streams it (Messages API, "stream": true).
func (p *Provider) Stream(ctx context.Context, req llm.Request, text func(string)) (*llm.Response, error) {
	if len(req.Tools) > 0 {
		return nil, &llm.Error{Provider: Name, Kind: llm.KindInvalid, Code: "stream_with_tools"}
	}
	body := wireRequest{Model: req.Model, MaxTokens: req.MaxTokens, System: req.System, Stream: true}
	for _, m := range req.Messages {
		body.Messages = append(body.Messages, encodeMessage(m))
	}
	header := http.Header{"X-Api-Key": {p.key}, "Anthropic-Version": {version}}
	events, status, data, err := llm.PostEvents(ctx, p.client, Name, endpoint, header, body)
	if err != nil {
		return nil, err
	}
	if events == nil {
		var e wireError
		_ = json.Unmarshal(data, &e)
		return nil, &llm.Error{Provider: Name, Kind: llm.KindForStatus(status), Status: status, Code: llm.SafeCode(e.Error.Type)}
	}
	defer events.Close()

	msg := llm.Message{Role: llm.RoleAssistant}
	var use llm.Usage
	reason := ""
	for {
		name, data, err := events.Next()
		if errors.Is(err, io.EOF) {
			// The stream ended before message_stop.
			return nil, &llm.Error{Provider: Name, Kind: llm.KindNetwork, Status: status, Code: "stream_cut"}
		}
		if err != nil {
			return nil, err
		}
		var ev streamEvent
		if name != "ping" && json.Unmarshal(data, &ev) != nil {
			return nil, &llm.Error{Provider: Name, Kind: llm.KindProtocol, Status: status, Code: "undecodable_event"}
		}
		switch name {
		case "message_start":
			if ev.Message != nil {
				u := ev.Message.Usage
				// input_tokens excludes cached tokens; count all of them, as Complete does.
				use.InputTokens = u.InputTokens + u.CacheCreationTokens + u.CacheReadTokens
				use.OutputTokens = u.OutputTokens
			}
		case "content_block_delta":
			if ev.Delta != nil && ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
				msg.Text += ev.Delta.Text
				text(ev.Delta.Text)
			}
		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				reason = ev.Delta.StopReason
			}
			if ev.Usage != nil {
				use.OutputTokens = ev.Usage.OutputTokens
			}
		case "message_stop":
			return &llm.Response{Message: msg, Stop: stopReason(reason, false), Usage: use}, nil
		case "error":
			// An overload or a failure after the stream started.
			code := ""
			if ev.Error != nil {
				code = llm.SafeCode(ev.Error.Type)
			}
			kind := llm.KindUnavailable
			switch code {
			case "rate_limit_error":
				kind = llm.KindRateLimit
			case "invalid_request_error":
				kind = llm.KindInvalid
			}
			return nil, &llm.Error{Provider: Name, Kind: kind, Status: status, Code: code}
		}
	}
}
