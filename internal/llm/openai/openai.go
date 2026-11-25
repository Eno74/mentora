// Package openai calls Chat Completions on the OpenAI-compatible services named
// in endpoints. The list is fixed in code: a provider is chosen by name, and no
// URL ever comes from configuration or user input.
package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"harness/internal/llm"
)

// endpoint is one allowed service and the places where the compatible APIs
// differ in the request.
type endpoint struct {
	url string
	// systemRole is the role of the instruction message.
	systemRole string
	// outputLimit is the name of the field that caps output tokens.
	outputLimit string
	// images: a user turn may carry pictures, sent as image_url parts with a
	// base64 data URI. The other endpoints refuse a request with pictures.
	images bool
	// billingStatus, when set, is an HTTP status the service answers with when
	// the account is out of credit (besides 402).
	billingStatus int
}

var endpoints = map[string]endpoint{
	// DeepSeek thinks by default and returns reasoning_content, which it requires
	// back on every later request that carries tools (HTTP 400 otherwise).
	"deepseek": {url: "https://api.deepseek.com/chat/completions", systemRole: "system", outputLimit: "max_tokens"},
	// OpenAI deprecates max_tokens and its reasoning models reject it.
	"openai":     {url: "https://api.openai.com/v1/chat/completions", systemRole: "developer", outputLimit: "max_completion_tokens"},
	"openrouter": {url: "https://openrouter.ai/api/v1/chat/completions", systemRole: "system", outputLimit: "max_tokens"},
	// Deploy serves DeepSeek and GLM models. Its docs (2026-11-25) list
	// max_completion_tokens, take pictures as image_url data URIs, return
	// DeepSeek's reasoning_content, and answer 405 when the organization's
	// balance is used up. The CDN address is the one Deploy names for callers
	// outside the US.
	"deploy": {url: "https://api-cdn.deploy.com/api/v1/chat/completions", systemRole: "system", outputLimit: "max_completion_tokens", images: true, billingStatus: http.StatusMethodNotAllowed},
}

// replayed are the fields of a response message sent back as the assistant
// turn. reasoning_content (DeepSeek) and reasoning_details (OpenRouter) must
// return unchanged for the provider to continue a tool-calling conversation;
// every other response field (annotations, audio, ...) is output only.
var replayed = []string{"content", "tool_calls", "reasoning_content", "reasoning_details"}

type Provider struct {
	name   string
	ep     endpoint
	key    string
	client *http.Client
}

// New returns the provider called name, or an error when name is not in the
// allowlist. client nil means llm.NewHTTPClient.
func New(name, apiKey string, client *http.Client) (*Provider, error) {
	ep, ok := endpoints[name]
	if !ok {
		return nil, fmt.Errorf("openai: %q is not an allowed provider", name)
	}
	if client == nil {
		client = llm.NewHTTPClient()
	}
	return &Provider{name: name, ep: ep, key: apiKey, client: client}, nil
}

type wireFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireMessage struct {
	Role       string         `json:"role"`
	Content    *string        `json:"content"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

// wireUserParts is a user turn with pictures: its content is a list of parts.
type wireUserParts struct {
	Role    string     `json:"role"`
	Content []wirePart `json:"content"`
}

type wirePart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *wireImageURL `json:"image_url,omitempty"`
}

type wireImageURL struct {
	URL string `json:"url"`
}

type wireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type wireError struct {
	Type string          `json:"type"`
	Code json.RawMessage `json:"code"` // string (OpenAI, DeepSeek), number (OpenRouter) or null
}

type wireResponse struct {
	Choices []struct {
		Message      json.RawMessage `json:"message"`
		FinishReason string          `json:"finish_reason"`
		Error        *wireError      `json:"error"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *wireError `json:"error"`
}

type wireAssistant struct {
	Content   *string        `json:"content"`
	Refusal   *string        `json:"refusal"`
	ToolCalls []wireToolCall `json:"tool_calls"`
}

func (p *Provider) Complete(ctx context.Context, req llm.Request) (*llm.Response, error) {
	if !p.ep.images {
		if err := llm.RefuseImages(p.name, req); err != nil {
			return nil, err
		}
	}
	var messages []any
	if req.System != "" {
		messages = append(messages, wireMessage{Role: p.ep.systemRole, Content: &req.System})
	}
	for _, m := range req.Messages {
		messages = append(messages, encodeMessage(m)...)
	}
	body := map[string]any{"model": req.Model, "messages": messages}
	if req.MaxTokens > 0 {
		body[p.ep.outputLimit] = req.MaxTokens
	}
	if len(req.Tools) > 0 {
		tools := make([]wireTool, len(req.Tools))
		for i, t := range req.Tools {
			tools[i].Type = "function"
			tools[i].Function.Name = t.Name
			tools[i].Function.Description = t.Description
			tools[i].Function.Parameters = t.Schema
		}
		body["tools"] = tools
	}
	header := http.Header{"Authorization": {"Bearer " + p.key}}
	status, data, err := llm.Post(ctx, p.client, p.name, p.ep.url, header, body)
	if err != nil {
		return nil, err
	}
	var out wireResponse
	decodeErr := json.Unmarshal(data, &out)
	if status != http.StatusOK {
		// The body is read for its machine code only; an undecodable one leaves the status.
		return nil, p.failure(status, out.Error)
	}
	if decodeErr != nil {
		return nil, &llm.Error{Provider: p.name, Kind: llm.KindProtocol, Status: status, Code: "undecodable_response"}
	}
	// OpenRouter reports a failure during generation inside a 200 response.
	if out.Error != nil {
		return nil, p.failure(0, out.Error)
	}
	if len(out.Choices) == 0 {
		return nil, &llm.Error{Provider: p.name, Kind: llm.KindProtocol, Status: status, Code: "no_choices"}
	}
	choice := out.Choices[0]
	if choice.Error != nil {
		return nil, p.failure(0, choice.Error)
	}
	switch choice.FinishReason {
	case "insufficient_system_resource", "aborted", "error":
		// DeepSeek and OpenRouter end a generation they could not finish this way.
		return nil, &llm.Error{Provider: p.name, Kind: llm.KindUnavailable, Status: status, Code: choice.FinishReason}
	}
	var assistant wireAssistant
	if err := json.Unmarshal(choice.Message, &assistant); err != nil {
		return nil, &llm.Error{Provider: p.name, Kind: llm.KindProtocol, Status: status, Code: "undecodable_message"}
	}
	msg := llm.Message{Role: llm.RoleAssistant, Wire: choice.Message}
	if assistant.Content != nil {
		msg.Text = *assistant.Content
	}
	for _, c := range assistant.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{ID: c.ID, Name: c.Function.Name, Input: arguments(c.Function.Arguments)})
	}
	stop := llm.StopEnd
	switch {
	case choice.FinishReason == "length":
		stop = llm.StopMaxTokens
	case choice.FinishReason == "content_filter", assistant.Refusal != nil && *assistant.Refusal != "":
		stop = llm.StopRefusal
	case len(msg.ToolCalls) > 0:
		stop = llm.StopToolUse
	}
	return &llm.Response{
		Message: msg,
		Stop:    stop,
		Usage:   llm.Usage{InputTokens: out.Usage.PromptTokens, OutputTokens: out.Usage.CompletionTokens},
	}, nil
}

// arguments turns the function-arguments string into JSON. A model that calls
// a tool without parameters may send "", and one that sends broken JSON gets
// null so the caller's schema check answers it instead of this call failing.
func arguments(s string) json.RawMessage {
	if s == "" {
		return json.RawMessage(`{}`)
	}
	if !json.Valid([]byte(s)) {
		return json.RawMessage(`null`)
	}
	return json.RawMessage(s)
}

// failure classifies an error. status is the HTTP status, or 0 when the error
// arrived inside a 200 response and its numeric code stands in for the status.
func (p *Provider) failure(status int, e *wireError) *llm.Error {
	code := ""
	if e != nil {
		var s string
		var n int
		switch {
		case json.Unmarshal(e.Code, &s) == nil:
			code = llm.SafeCode(s)
		case json.Unmarshal(e.Code, &n) == nil:
			code = strconv.Itoa(n)
			if status == 0 {
				status = n
			}
		}
		if code == "" {
			code = llm.SafeCode(e.Type)
		}
	}
	kind := llm.KindForStatus(status)
	switch {
	case status == 0:
		kind = llm.KindUnavailable
	case status == p.ep.billingStatus:
		kind = llm.KindBilling
	}
	switch code {
	case "insufficient_quota":
		kind = llm.KindBilling
	case "context_length_exceeded":
		kind = llm.KindTooLarge
	case "model_not_found":
		kind = llm.KindNotFound
	case "invalid_api_key":
		kind = llm.KindAuth
	}
	return &llm.Error{Provider: p.name, Kind: kind, Status: status, Code: code}
}

func encodeMessage(m llm.Message) []any {
	if m.Role == llm.RoleAssistant {
		if len(m.Wire) > 0 {
			var fields map[string]json.RawMessage
			if json.Unmarshal(m.Wire, &fields) == nil {
				out := map[string]json.RawMessage{"role": json.RawMessage(`"assistant"`), "content": json.RawMessage(`null`)}
				for _, name := range replayed {
					if v, ok := fields[name]; ok {
						out[name] = v
					}
				}
				return []any{out}
			}
		}
		msg := wireMessage{Role: "assistant"}
		if m.Text != "" {
			msg.Content = &m.Text
		}
		for _, c := range m.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, wireToolCall{ID: c.ID, Type: "function", Function: wireFunction{Name: c.Name, Arguments: string(c.Input)}})
		}
		return []any{msg}
	}
	var out []any
	for _, r := range m.ToolResults {
		content := r.Content
		if content == "" {
			content = "(empty)"
		}
		if r.IsError {
			// The tool role has no error flag.
			content = "ERROR: " + content
		}
		out = append(out, wireMessage{Role: "tool", ToolCallID: r.CallID, Content: &content})
	}
	switch {
	case len(m.Images) > 0:
		parts := make([]wirePart, 0, 1+len(m.Images))
		if m.Text != "" {
			parts = append(parts, wirePart{Type: "text", Text: m.Text})
		}
		for _, img := range m.Images {
			uri := "data:" + img.MediaType + ";base64," + base64.StdEncoding.EncodeToString(img.Data)
			parts = append(parts, wirePart{Type: "image_url", ImageURL: &wireImageURL{URL: uri}})
		}
		out = append(out, wireUserParts{Role: "user", Content: parts})
	case m.Text != "":
		out = append(out, wireMessage{Role: "user", Content: &m.Text})
	}
	return out
}
