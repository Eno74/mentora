// Package agent is the harness: a bounded loop in which a model reads through
// a fixed set of tools and ends by submitting one structured result.
//
// Everything the model reads (tool output, earlier results) and everything it
// writes is data. The loop executes nothing the model says except calls to the
// tools the job kind lists, and those tools are built per job, already bound to
// what that job may touch.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"harness/internal/llm"
)

// SubmitTool is the tool every run ends with. Its input is the job's result.
const SubmitTool = "submit_result"

// Tool is one capability a job may give the model. Run must be bound to the
// job's own scope by whoever builds the tool; the loop adds no access control.
type Tool struct {
	Name        string
	Description string
	Input       Schema
	// Run executes one call with input already checked against Input. Its
	// error text goes back to the model, which may try again; wrap an error in
	// Fatal to end the run instead.
	Run func(ctx context.Context, input json.RawMessage) (string, error)
}

// Limits bound one run. Every field must be positive.
type Limits struct {
	MaxSteps        int // model calls
	MaxTokens       int // input plus output tokens, summed over the calls
	MaxOutputTokens int // output tokens of one call, reasoning included
	MaxToolOutput   int // bytes of one tool result passed to the model
}

// Kind declares a kind of job: what to do, with which tools, and what the
// result looks like. Adding a job kind is adding one of these.
type Kind struct {
	Name string
	// System is the instruction for a run that reads its input through Tools.
	System string
	// Merge is the instruction for combining several results of this kind into
	// one (see Merge). Empty when the kind's input always fits one run.
	Merge string
	// Tools is the whitelist: names of toolbox tools the model may call. A name
	// that is not listed is never offered and never executed.
	Tools  []string
	Result Schema
	Limits Limits
}

// Input is one run of a kind.
type Input struct {
	Provider llm.Provider
	Model    string
	Kind     Kind
	// Toolbox holds the tools built for this job. Only those named in
	// Kind.Tools are used.
	Toolbox []Tool
	// Task is the first user message: what this particular job is about.
	Task string
	// Images go with Task in the first user message (a picture of a timetable,
	// the pictures of lecture pages).
	Images []llm.Image
	// Check, when set, judges a result that matches Kind.Result. Its error
	// text goes back to the model, which submits again; keep it to words a
	// model can act on.
	Check func(result json.RawMessage) error
	// Delegate, when set, does the whole run instead of the loop, and
	// Provider and Toolbox are not used: the run is handed to a program that
	// works on the task by itself (an AI CLI on the user's computer, see
	// internal/desktop/localcli). The caller puts into Task whatever the
	// kind's tools would have returned.
	Delegate Delegate
}

// Delegate does one whole run of in.Kind on in.Task and returns a result
// that matches in.Kind.Result and passes in.Check. It reports failures of its
// own as errors that implement Describer.
type Delegate func(ctx context.Context, in Input) (*Result, error)

// Result is the outcome of a run. On failure Value is nil and the counters
// still tell what the run consumed.
type Result struct {
	Value json.RawMessage // matches Kind.Result
	Usage llm.Usage
	Steps int
}

// Reason says why a run ended without a result for a cause of its own, as
// opposed to a provider error or a cancelled context.
type Reason string

const (
	ReasonSteps   Reason = "step_limit"       // MaxSteps calls without an accepted result
	ReasonTokens  Reason = "token_limit"      // MaxTokens used up
	ReasonOutput  Reason = "output_limit"     // one call's output was cut at MaxOutputTokens
	ReasonRefused Reason = "refused"          // the model or provider declined
	ReasonContext Reason = "context_overflow" // the conversation or results did not fit the model
)

// StopError is a run that ended for Reason.
type StopError struct{ Reason Reason }

func (e *StopError) Error() string { return "agent: stopped: " + string(e.Reason) }

type fatalError struct{ err error }

func (e *fatalError) Error() string { return e.err.Error() }
func (e *fatalError) Unwrap() error { return e.err }

// Fatal marks a tool error that must end the run (the store is down, not "no
// such item"). The model never sees it.
func Fatal(err error) error { return &fatalError{err: err} }

const (
	noToolNotice    = "No tool was called. Deliver the final result by calling " + SubmitTool + "; text outside that call is discarded."
	lastStepNotice  = "One step is left. Call " + SubmitTool + " now with the best result you can give from what you have read."
	rejectedPattern = "The result was not accepted: %s. Call " + SubmitTool + " again with a corrected result."
)

// Run drives the loop until the model submits a result that matches
// in.Kind.Result, a limit is reached, the provider fails or ctx ends.
func Run(ctx context.Context, in Input) (*Result, error) {
	if in.Delegate != nil {
		return delegated(ctx, in)
	}
	tools, defs, err := offered(in)
	if err != nil {
		return nil, err
	}
	limits := in.Kind.Limits
	if limits.MaxSteps <= 0 || limits.MaxTokens <= 0 || limits.MaxOutputTokens <= 0 || limits.MaxToolOutput <= 0 {
		return nil, fmt.Errorf("agent: kind %q has a limit that is not positive", in.Kind.Name)
	}
	res := &Result{}
	messages := []llm.Message{{Role: llm.RoleUser, Text: in.Task, Images: in.Images}}
	for step := 1; step <= limits.MaxSteps; step++ {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if res.Usage.InputTokens+res.Usage.OutputTokens >= limits.MaxTokens {
			return res, &StopError{Reason: ReasonTokens}
		}
		resp, err := in.Provider.Complete(ctx, llm.Request{
			Model:     in.Model,
			System:    in.Kind.System,
			Messages:  messages,
			Tools:     defs,
			MaxTokens: limits.MaxOutputTokens,
		})
		if err != nil {
			return res, err
		}
		res.Steps = step
		res.Usage.InputTokens += resp.Usage.InputTokens
		res.Usage.OutputTokens += resp.Usage.OutputTokens
		switch resp.Stop {
		case llm.StopMaxTokens:
			return res, &StopError{Reason: ReasonOutput}
		case llm.StopRefusal:
			return res, &StopError{Reason: ReasonRefused}
		case llm.StopContext:
			return res, &StopError{Reason: ReasonContext}
		}
		messages = append(messages, resp.Message)

		next := llm.Message{Role: llm.RoleUser}
		if len(resp.Message.ToolCalls) == 0 {
			next.Text = noToolNotice
		}
		for _, call := range resp.Message.ToolCalls {
			if call.Name == SubmitTool {
				err := in.Kind.Result.Validate(call.Input)
				if err == nil && in.Check != nil {
					err = in.Check(call.Input)
				}
				if err != nil {
					next.ToolResults = append(next.ToolResults, llm.ToolResult{CallID: call.ID, Content: fmt.Sprintf(rejectedPattern, err), IsError: true})
					continue
				}
				res.Value = call.Input
				return res, nil
			}
			result, err := execute(ctx, tools, call, limits.MaxToolOutput)
			if err != nil {
				return res, err
			}
			next.ToolResults = append(next.ToolResults, result)
		}
		if step == limits.MaxSteps-1 {
			if next.Text != "" {
				next.Text += "\n\n"
			}
			next.Text += lastStepNotice
		}
		messages = append(messages, next)
	}
	return res, &StopError{Reason: ReasonSteps}
}

// delegated runs in.Delegate and holds its result to the same contract as the
// loop's: whatever the delegate returns as a value matches the kind's result
// and passes Check.
func delegated(ctx context.Context, in Input) (*Result, error) {
	res, err := in.Delegate(ctx, in)
	if err != nil {
		return res, err
	}
	if res == nil || res.Value == nil {
		return res, fmt.Errorf("agent: the delegate of kind %q returned no result", in.Kind.Name)
	}
	err = in.Kind.Result.Validate(res.Value)
	if err == nil && in.Check != nil {
		err = in.Check(res.Value)
	}
	if err != nil {
		return &Result{Usage: res.Usage, Steps: res.Steps}, fmt.Errorf("agent: the delegate of kind %q returned a result that is not accepted: %w", in.Kind.Name, err)
	}
	return res, nil
}

// offered resolves the kind's whitelist against the toolbox and returns the
// tools by name plus the definitions sent to the model, submit tool included.
func offered(in Input) (map[string]Tool, []llm.Tool, error) {
	box := make(map[string]Tool, len(in.Toolbox))
	for _, t := range in.Toolbox {
		box[t.Name] = t
	}
	tools := make(map[string]Tool, len(in.Kind.Tools))
	var defs []llm.Tool
	add := func(name, description string, schema Schema) error {
		raw, err := json.Marshal(schema)
		if err != nil {
			return fmt.Errorf("agent: schema of %q: %w", name, err)
		}
		defs = append(defs, llm.Tool{Name: name, Description: description, Schema: raw})
		return nil
	}
	for _, name := range in.Kind.Tools {
		t, ok := box[name]
		if !ok || t.Run == nil {
			return nil, nil, fmt.Errorf("agent: kind %q lists tool %q, which this job was not given", in.Kind.Name, name)
		}
		if _, dup := tools[name]; dup || name == SubmitTool {
			return nil, nil, fmt.Errorf("agent: kind %q lists tool %q twice or reuses a reserved name", in.Kind.Name, name)
		}
		tools[name] = t
		if err := add(t.Name, t.Description, t.Input); err != nil {
			return nil, nil, err
		}
	}
	if in.Kind.Result.Type != "object" {
		return nil, nil, fmt.Errorf("agent: kind %q must declare an object result", in.Kind.Name)
	}
	err := add(SubmitTool, "Deliver the final result of this job. Call it exactly once, when the work is complete; the run ends when the result is accepted.", in.Kind.Result)
	return tools, defs, err
}

// execute runs one tool call. A returned error ends the run; anything the
// model can react to comes back as an error result instead.
func execute(ctx context.Context, tools map[string]Tool, call llm.ToolCall, maxOutput int) (llm.ToolResult, error) {
	refuse := func(text string) (llm.ToolResult, error) {
		return llm.ToolResult{CallID: call.ID, Content: text, IsError: true}, nil
	}
	tool, ok := tools[call.Name]
	if !ok {
		return refuse(fmt.Sprintf("There is no tool named %q.", clip(call.Name)))
	}
	if err := tool.Input.Validate(call.Input); err != nil {
		return refuse("Invalid input: " + err.Error() + ".")
	}
	out, err := tool.Run(ctx, call.Input)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.ToolResult{}, ctxErr
		}
		var fatal *fatalError
		if errors.As(err, &fatal) {
			return llm.ToolResult{}, fatal.err
		}
		return refuse(err.Error())
	}
	if len(out) > maxOutput {
		// A backstop, and never a silent one: tools page their output well below
		// this, so the model is told when it is reading a cut result.
		cut := maxOutput
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		out = out[:cut] + fmt.Sprintf("\n[output cut here: %d of %d bytes shown]", cut, len(out))
	}
	return llm.ToolResult{CallID: call.ID, Content: out}, nil
}
