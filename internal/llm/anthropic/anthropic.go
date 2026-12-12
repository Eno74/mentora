// Package anthropic calls the Anthropic Messages API.
package anthropic

import (
	"context"
	"encoding/json"
	"net/http"

	"harness/internal/llm"
)

const (
	Name = "anthropic"

	// The endpoints are constants: no configuration or user input reaches them.
	endpoint = "https://api.anthropic.com/v1/messages"
	// modelsEndpoint lists the models; 1000 is the largest page.
	modelsEndpoint = "https://api.anthropic.com/v1/models?limit=1000"
	// version 2026-10-21 rejects temperature, top_p and top_k; none are sent.
	version = "2026-10-21"
)

type Provider struct {
	key    string
	client *http.Client
}

// New returns a provider for one API key. client nil means llm.NewHTTPClient;
// tests pass a client whose transport points at a local server.
func New(apiKey string, client *http.Client) *Provider {
	if client == nil {
		client = llm.NewHTTPClient()
	}
	return &Provider{key: apiKey, client: client}
}

type wireBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
	Source    *wireSource     `json:"source,omitempty"`
}

// wireSource is an image sent inline; Data is base64 (encoding/json encodes []byte so).
type wireSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      []byte `json:"data"`
}

type wireMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"` // []wireBlock, or the provider's own array replayed as json.RawMessage
}

type wireTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type wireRequest struct {
	Model     string        `json:"model"`
	MaxTokens int           `json:"max_tokens"`
	System    string        `json:"system,omitempty"`
	Messages  []wireMessage `json:"messages"`
	Tools     []wireTool    `json:"tools,omitempty"`
	Stream    bool          `json:"stream,omitempty"`
}

type wireResponse struct {
	Content    json.RawMessage `json:"content"`
	StopReason string          `json:"stop_reason"`
	Usage      struct {
		InputTokens         int `json:"input_tokens"`
		OutputTokens        int `json:"output_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

type wireError struct {
	Error struct {
		Type string `json:"type"`
	} `json:"error"`
}

func (p *Provider) Complete(ctx context.Context, req llm.Request) (*llm.Response, error) {
	body := wireRequest{Model: req.Model, MaxTokens: req.MaxTokens, System: req.System}
	for _, m := range req.Messages {
		body.Messages = append(body.Messages, encodeMessage(m))
	}
	for _, t := range req.Tools {
		body.Tools = append(body.Tools, wireTool{Name: t.Name, Description: t.Description, InputSchema: t.Schema})
	}
	header := http.Header{"X-Api-Key": {p.key}, "Anthropic-Version": {version}}
	status, data, err := llm.Post(ctx, p.client, Name, endpoint, header, body)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		var e wireError
		_ = json.Unmarshal(data, &e)
		return nil, &llm.Error{Provider: Name, Kind: llm.KindForStatus(status), Status: status, Code: llm.SafeCode(e.Error.Type)}
	}
	var out wireResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, &llm.Error{Provider: Name, Kind: llm.KindProtocol, Status: status, Code: "undecodable_response"}
	}
	var blocks []wireBlock
	if err := json.Unmarshal(out.Content, &blocks); err != nil {
		return nil, &llm.Error{Provider: Name, Kind: llm.KindProtocol, Status: status, Code: "undecodable_content"}
	}
	msg := llm.Message{Role: llm.RoleAssistant, Wire: out.Content}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			msg.Text += b.Text
		case "tool_use":
			msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{ID: b.ID, Name: b.Name, Input: b.Input})
		}
	}
	return &llm.Response{
		Message: msg,
		Stop:    stopReason(out.StopReason, len(msg.ToolCalls) > 0),
		Usage: llm.Usage{
			// input_tokens excludes cached tokens; the run's budget counts all of them.
			InputTokens:  out.Usage.InputTokens + out.Usage.CacheCreationTokens + out.Usage.CacheReadTokens,
			OutputTokens: out.Usage.OutputTokens,
		},
	}, nil
}

// Models lists the models the key may use, newest first.
func (p *Provider) Models(ctx context.Context) ([]llm.Model, error) {
	header := http.Header{"X-Api-Key": {p.key}, "Anthropic-Version": {version}}
	status, data, err := llm.Get(ctx, p.client, Name, modelsEndpoint, header)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		var e wireError
		_ = json.Unmarshal(data, &e)
		return nil, &llm.Error{Provider: Name, Kind: llm.KindForStatus(status), Status: status, Code: llm.SafeCode(e.Error.Type)}
	}
	var out struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, &llm.Error{Provider: Name, Kind: llm.KindProtocol, Status: status, Code: "undecodable_response"}
	}
	var models []llm.Model
	for _, m := range out.Data {
		if llm.ValidModel(m.ID) {
			models = append(models, llm.Model{ID: m.ID, Name: m.DisplayName})
		}
	}
	return models, nil
}

func stopReason(reason string, hasCalls bool) llm.StopReason {
	switch reason {
	case "max_tokens":
		return llm.StopMaxTokens
	case "refusal":
		return llm.StopRefusal
	case "model_context_window_exceeded":
		return llm.StopContext
	}
	if hasCalls {
		return llm.StopToolUse
	}
	return llm.StopEnd
}

func encodeMessage(m llm.Message) wireMessage {
	if m.Role == llm.RoleAssistant {
		if len(m.Wire) > 0 {
			// Replayed byte for byte: thinking blocks carry a signature the API verifies.
			return wireMessage{Role: "assistant", Content: m.Wire}
		}
		var blocks []wireBlock
		if m.Text != "" {
			blocks = append(blocks, wireBlock{Type: "text", Text: m.Text})
		}
		for _, c := range m.ToolCalls {
			blocks = append(blocks, wireBlock{Type: "tool_use", ID: c.ID, Name: c.Name, Input: c.Input})
		}
		return wireMessage{Role: "assistant", Content: blocks}
	}
	// Tool results must come before any text in the turn that answers tool calls.
	var blocks []wireBlock
	for _, r := range m.ToolResults {
		content := r.Content
		if content == "" {
			content = "(empty)"
		}
		blocks = append(blocks, wireBlock{Type: "tool_result", ToolUseID: r.CallID, Content: content, IsError: r.IsError})
	}
	for _, img := range m.Images {
		blocks = append(blocks, wireBlock{Type: "image", Source: &wireSource{Type: "base64", MediaType: img.MediaType, Data: img.Data}})
	}
	if m.Text != "" {
		blocks = append(blocks, wireBlock{Type: "text", Text: m.Text})
	}
	return wireMessage{Role: "user", Content: blocks}
}
