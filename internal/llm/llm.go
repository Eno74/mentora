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

// Message is one turn. A user turn carries Text and/or ToolResults; an
// assistant turn carries Text and/or ToolCalls.
type Message struct {
	Role        Role
	Text        string
	ToolCalls   []ToolCall
	ToolResults []ToolResult
	// Images accompany a user turn. Only a provider that reads pictures takes
	// them; the others refuse the request rather than drop them unseen.
	Images []Image
	// Wire is the producing provider's own encoding of an assistant turn. The
	// same provider replays it so fields it must get back unchanged (signed
	// reasoning blocks) survive the round trip. Other code must not read it.
	Wire json.RawMessage
}

// Image is a picture given to a model that can read one.
type Image struct {
	MediaType string // image/png, image/jpeg, image/gif or image/webp
	Data      []byte
}

// RefuseImages returns the error a text-only provider answers with when a
// request carries pictures.
func RefuseImages(provider string, req Request) error {
	for _, m := range req.Messages {
		if len(m.Images) > 0 {
			return &Error{Provider: provider, Kind: KindInvalid, Code: "images_not_supported"}
		}
	}
	return nil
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
