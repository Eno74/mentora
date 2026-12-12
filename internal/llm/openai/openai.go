// Package openai calls Chat Completions on the OpenAI-compatible services named
// in endpoints, chosen by name. The one exception is NewCustom: a service at
// an address the user typed, which the caller reaches through a client that
// connects only to public addresses.
package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"harness/internal/llm"
)

// endpoint is one allowed service and the places where the compatible APIs
// differ in the request.
type endpoint struct {
	url string
	// models lists the models a key may use (GET, OpenAI's list shape).
	models string
	// keyCheck, when set, is a GET that fails for a wrong key, for a service
	// whose model list answers without one.
	keyCheck string
	// badKeyStatus, when set, is a status the service answers a wrong key
	// with (besides 401).
	badKeyStatus int
	// systemRole is the role of the instruction message.
	systemRole string
	// outputLimit is the name of the field that caps output tokens.
	outputLimit string
	// billingStatus, when set, is an HTTP status the service answers with when
	// the account is out of credit (besides 402).
	billingStatus int
	// streamUsage: the service documents stream_options.include_usage, which
	// adds the token counts to the end of a stream. Without it a streamed
	// answer's usage is unknown (0).
	streamUsage bool
}

var endpoints = map[string]endpoint{
	// DeepSeek thinks by default and returns reasoning_content, which it requires
	// back on every later request that carries tools (HTTP 400 otherwise).
	"deepseek": {url: "https://api.deepseek.com/chat/completions", models: "https://api.deepseek.com/models", systemRole: "system", outputLimit: "max_tokens", streamUsage: true},
	// OpenAI deprecates max_tokens and its reasoning models reject it.
	"openai": {url: "https://api.openai.com/v1/chat/completions", models: "https://api.openai.com/v1/models", systemRole: "developer", outputLimit: "max_completion_tokens", streamUsage: true},
	// OpenRouter lists its models to anyone; the key is checked on its own.
	"openrouter": {url: "https://openrouter.ai/api/v1/chat/completions", models: "https://openrouter.ai/api/v1/models", keyCheck: "https://openrouter.ai/api/v1/key", systemRole: "system", outputLimit: "max_tokens", streamUsage: true},
	// Deploy serves DeepSeek and GLM models. Its docs (2026-11-25) list
	// max_completion_tokens, return
	// DeepSeek's reasoning_content, and answer 405 when the organization's
	// balance is used up. The CDN address is the one Deploy names for callers
	// outside the US.
	"deploy": {url: "https://api-cdn.deploy.com/api/v1/chat/completions", models: "https://api-cdn.deploy.com/api/v1/models", systemRole: "system", outputLimit: "max_completion_tokens", billingStatus: http.StatusMethodNotAllowed},
	// Google's OpenAI compatibility layer of the Gemini API (docs, 2026-12):
	// stream_options.include_usage is documented; a wrong key is a 400
	// (API_KEY_INVALID). Tool calls carry Gemini's thought signatures inside
	// tool_calls, which are replayed unchanged.
	"google": {url: "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", models: "https://generativelanguage.googleapis.com/v1beta/openai/models", badKeyStatus: http.StatusBadRequest, systemRole: "system", outputLimit: "max_tokens", streamUsage: true},
}

// Custom is the name of the provider at an address the user typed.
const Custom = "custom"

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

// NewCustom returns the provider at baseURL, an address such as
// https://llm.example.com/v1 under which /chat/completions and /models are
// served. The caller checks the address and passes a client that reaches
// only public addresses: unlike every other provider, this URL is user input.
func NewCustom(baseURL, apiKey string, client *http.Client) *Provider {
	ep := endpoint{url: baseURL + "/chat/completions", models: baseURL + "/models", systemRole: "system", outputLimit: "max_tokens"}
	return &Provider{name: Custom, ep: ep, key: apiKey, client: client}
}

// maxModels bounds a model list; OpenRouter's has a few hundred.
const maxModels = 1000

// Models lists the models the key may use, without the ones that cannot
// answer a chat (embeddings, speech, pictures).
func (p *Provider) Models(ctx context.Context) ([]llm.Model, error) {
	header := http.Header{"Authorization": {"Bearer " + p.key}}
	if p.ep.keyCheck != "" {
		status, data, err := llm.Get(ctx, p.client, p.name, p.ep.keyCheck, header)
		if err != nil {
			return nil, err
		}
		if status != http.StatusOK {
			return nil, p.listFailure(status, data)
		}
	}
	status, data, err := llm.Get(ctx, p.client, p.name, p.ep.models, header)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, p.listFailure(status, data)
	}
	var out struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"` // OpenRouter
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, &llm.Error{Provider: p.name, Kind: llm.KindProtocol, Status: status, Code: "undecodable_response"}
	}
	var models []llm.Model
	for _, m := range out.Data {
		// Google names its models "models/gemini-...", and takes them without the prefix.
		id := strings.TrimPrefix(m.ID, "models/")
		if !llm.ValidModel(id) || !chatModel(id) || len(models) == maxModels {
			continue
		}
		models = append(models, llm.Model{ID: id, Name: m.Name})
	}
	return models, nil
}

func (p *Provider) listFailure(status int, data []byte) *llm.Error {
	var out wireResponse
	_ = json.Unmarshal(data, &out)
	e := p.failure(status, out.Error)
	switch status {
	case p.ep.badKeyStatus:
		e.Kind = llm.KindAuth
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		// A service (or an address) without a model list, not a missing model.
		e.Kind, e.Code = llm.KindProtocol, "no_model_list"
	}
	return e
}

// notChat are parts of the IDs of models that do not answer a chat.
var notChat = []string{"embed", "tts", "whisper", "dall-e", "moderation", "transcribe", "image", "audio", "realtime", "-live", "sora", "davinci", "babbage", "veo", "imagen", "lyria"}

func chatModel(id string) bool {
	id = strings.ToLower(id)
	return !slices.ContainsFunc(notChat, func(s string) bool { return strings.Contains(id, s) })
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
	if len(m.Images) > 0 {
		// Pictures need the array form of content: the text, then each picture as a data URL.
		parts := []any{}
		if m.Text != "" {
			parts = append(parts, map[string]string{"type": "text", "text": m.Text})
		}
		for _, img := range m.Images {
			url := "data:" + img.MediaType + ";base64," + base64.StdEncoding.EncodeToString(img.Data)
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": url}})
		}
		return append(out, map[string]any{"role": "user", "content": parts})
	}
	if m.Text != "" {
		out = append(out, wireMessage{Role: "user", Content: &m.Text})
	}
	return out
}
