// Package fake is a scripted llm.Provider for tests and for dev builds. It
// never opens a connection. Production binaries do not import it.
package fake

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"harness/internal/llm"
)

// Step answers one model call.
type Step func(ctx context.Context, req llm.Request) (*llm.Response, error)

// Provider plays its steps in order, one per call, and records every request.
type Provider struct {
	mu       sync.Mutex
	steps    []Step
	requests []llm.Request
}

// New returns a provider that answers successive calls with steps.
func New(steps ...Step) *Provider { return &Provider{steps: steps} }

func (p *Provider) Complete(ctx context.Context, req llm.Request) (*llm.Response, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	n := len(p.requests)
	var step Step
	if n <= len(p.steps) {
		step = p.steps[n-1]
	}
	p.mu.Unlock()
	if step == nil {
		return nil, fmt.Errorf("fake: call %d has no scripted step", n)
	}
	return step(ctx, req)
}

// Requests returns the requests seen so far.
func (p *Provider) Requests() []llm.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]llm.Request(nil), p.requests...)
}

// Func adapts a function that keeps its own state to llm.Provider.
type Func func(ctx context.Context, req llm.Request) (*llm.Response, error)

func (f Func) Complete(ctx context.Context, req llm.Request) (*llm.Response, error) {
	return f(ctx, req)
}

// Call builds a tool call whose input is the JSON encoding of input.
func Call(id, name string, input any) llm.ToolCall {
	raw, err := json.Marshal(input)
	if err != nil {
		panic(err)
	}
	return llm.ToolCall{ID: id, Name: name, Input: raw}
}

// Reply is the response of an assistant turn: tool calls when given, otherwise
// plain text. Each call counts as 100 input and 20 output tokens.
func Reply(text string, calls ...llm.ToolCall) *llm.Response {
	stop := llm.StopEnd
	if len(calls) > 0 {
		stop = llm.StopToolUse
	}
	return &llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Text: text, ToolCalls: calls},
		Stop:    stop,
		Usage:   llm.Usage{InputTokens: 100, OutputTokens: 20},
	}
}

// Calls is a step in which the model asks for tools.
func Calls(calls ...llm.ToolCall) Step {
	return func(context.Context, llm.Request) (*llm.Response, error) { return Reply("", calls...), nil }
}

// Text is a step in which the model only writes text.
func Text(text string) Step {
	return func(context.Context, llm.Request) (*llm.Response, error) { return Reply(text), nil }
}

// Fail is a step in which the call fails with err.
func Fail(err error) Step {
	return func(context.Context, llm.Request) (*llm.Response, error) { return nil, err }
}

// Hang is a step that blocks until the call is cancelled, like a provider that
// never answers.
func Hang() Step {
	return func(ctx context.Context, _ llm.Request) (*llm.Response, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
}

// LastResults returns the tool results in the newest message of req, which is
// what a real model would be reading when it decides its next step.
func LastResults(req llm.Request) []llm.ToolResult {
	if len(req.Messages) == 0 {
		return nil
	}
	return req.Messages[len(req.Messages)-1].ToolResults
}
