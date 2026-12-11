package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"harness/internal/llm"
)

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content *string `json:"content"`
			Refusal *string `json:"refusal"`
		} `json:"delta"`
		FinishReason *string    `json:"finish_reason"`
		Error        *wireError `json:"error"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *wireError `json:"error"`
}

// Stream runs a request without tools and hands out the answer's text as the
// service streams it (Chat Completions, "stream": true).
func (p *Provider) Stream(ctx context.Context, req llm.Request, text func(string)) (*llm.Response, error) {
	if len(req.Tools) > 0 {
		return nil, &llm.Error{Provider: p.name, Kind: llm.KindInvalid, Code: "stream_with_tools"}
	}
	var messages []any
	if req.System != "" {
		messages = append(messages, wireMessage{Role: p.ep.systemRole, Content: &req.System})
	}
	for _, m := range req.Messages {
		messages = append(messages, encodeMessage(m)...)
	}
	body := map[string]any{"model": req.Model, "messages": messages, "stream": true}
	if p.ep.streamUsage {
		body["stream_options"] = map[string]bool{"include_usage": true}
	}
	if req.MaxTokens > 0 {
		body[p.ep.outputLimit] = req.MaxTokens
	}
	header := http.Header{"Authorization": {"Bearer " + p.key}}
	events, status, data, err := llm.PostEvents(ctx, p.client, p.name, p.ep.url, header, body)
	if err != nil {
		return nil, err
	}
	if events == nil {
		var out wireResponse
		_ = json.Unmarshal(data, &out)
		return nil, p.failure(status, out.Error)
	}
	defer events.Close()

	msg := llm.Message{Role: llm.RoleAssistant}
	var use llm.Usage
	finish, refused := "", false
	for {
		_, data, err := events.Next()
		if errors.Is(err, io.EOF) {
			// Some services end without [DONE]; an answer that said why it
			// finished is complete.
			if finish == "" {
				return nil, &llm.Error{Provider: p.name, Kind: llm.KindNetwork, Status: status, Code: "stream_cut"}
			}
			break
		}
		if err != nil {
			return nil, err
		}
		if string(data) == "[DONE]" {
			if finish == "" {
				return nil, &llm.Error{Provider: p.name, Kind: llm.KindProtocol, Status: status, Code: "no_finish_reason"}
			}
			break
		}
		var chunk streamChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			return nil, &llm.Error{Provider: p.name, Kind: llm.KindProtocol, Status: status, Code: "undecodable_chunk"}
		}
		// OpenRouter reports a failure during generation inside the stream.
		if chunk.Error != nil {
			return nil, p.failure(0, chunk.Error)
		}
		if chunk.Usage != nil {
			use = llm.Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens}
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if choice.Error != nil {
			return nil, p.failure(0, choice.Error)
		}
		if c := choice.Delta.Content; c != nil && *c != "" {
			msg.Text += *c
			text(*c)
		}
		if r := choice.Delta.Refusal; r != nil && *r != "" {
			refused = true
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			finish = *choice.FinishReason
		}
	}
	switch finish {
	case "insufficient_system_resource", "aborted", "error":
		return nil, &llm.Error{Provider: p.name, Kind: llm.KindUnavailable, Status: status, Code: finish}
	}
	stop := llm.StopEnd
	switch {
	case finish == "length":
		stop = llm.StopMaxTokens
	case finish == "content_filter", refused:
		stop = llm.StopRefusal
	}
	return &llm.Response{Message: msg, Stop: stop, Usage: use}, nil
}
