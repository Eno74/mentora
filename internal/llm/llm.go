// Package llm is the provider-neutral shape of one model call with tool use.
// Providers translate it to their own wire format; nothing here knows a URL.
package llm

import (
	"context"
	"encoding/json"
	"regexp"
)

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// ToolCall is the model asking for a tool. Input is whatever JSON the model
// produced; callers validate it before use.
type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

// ToolResult answers one ToolCall in the next user message.
type ToolResult struct {
	CallID  string
	Content string
	IsError bool
}

// Image is a picture in a user turn, sent inline. MediaType is image/png,
// image/jpeg or image/webp.
type Image struct {
	MediaType string
	Data      []byte
}

// Message is one turn. A user turn carries Text, Images and/or ToolResults;
// an assistant turn carries Text and/or ToolCalls.
type Message struct {
	Role        Role
	Text        string
	Images      []Image
	ToolCalls   []ToolCall
	ToolResults []ToolResult
	// Wire is the producing provider's own encoding of an assistant turn. The
	// same provider replays it so fields it must get back unchanged (signed
	// reasoning blocks) survive the round trip. Other code must not read it.
	Wire json.RawMessage
}

// Tool is a tool definition offered to the model. Schema is a JSON Schema object.
type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

type Request struct {
	Model    string
	System   string
	Messages []Message
	Tools    []Tool
	// MaxTokens caps the output of this one call, reasoning included.
	MaxTokens int
}

type StopReason string

const (
	StopEnd       StopReason = "end"        // the model finished its turn without asking for a tool
	StopToolUse   StopReason = "tool_use"   // the turn holds tool calls
	StopMaxTokens StopReason = "max_tokens" // output was cut at MaxTokens
	StopRefusal   StopReason = "refusal"    // the provider or model declined
	StopContext   StopReason = "context"    // the conversation no longer fits the model
)

type Usage struct {
	InputTokens  int
	OutputTokens int
}

type Response struct {
	Message Message
	Stop    StopReason
	Usage   Usage
}

// Provider runs one model call. Implementations return *Error for anything the
// provider or the network did, and the context's error when ctx ended.
type Provider interface {
	Complete(ctx context.Context, req Request) (*Response, error)
}

var modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,99}$`)

// ValidModel reports whether s is shaped like a model ID. A model ID only ever
// travels in a JSON body, but it is user input, so its alphabet is fixed.
func ValidModel(s string) bool { return modelPattern.MatchString(s) }

// Model is one model a provider offers to a key.
type Model struct {
	ID   string
	Name string // the provider's display name; "" when it has none
}

// ModelLister is a Provider that can list the models its key may use. A
// rejected key fails the call as an *Error of KindAuth.
type ModelLister interface {
	Models(ctx context.Context) ([]Model, error)
}

// Streamer is a Provider that hands out the text of an answer while the model
// writes it. Stream takes a request without tools: text gets each piece of the
// answer's text as it arrives, and the result is the whole response, as
// Complete would return it.
type Streamer interface {
	Stream(ctx context.Context, req Request, text func(string)) (*Response, error)
}

// Answer runs req on p and passes the answer's text to text: piece by piece
// when p is a Streamer, in one piece at the end otherwise.
func Answer(ctx context.Context, p Provider, req Request, text func(string)) (*Response, error) {
	if s, ok := p.(Streamer); ok {
		return s.Stream(ctx, req, text)
	}
	resp, err := p.Complete(ctx, req)
	if err == nil && resp.Message.Text != "" {
		text(resp.Message.Text)
	}
	return resp, err
}
