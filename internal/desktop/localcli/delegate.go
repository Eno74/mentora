package localcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"harness/internal/agent"
)

// maxAttempts is how often a run is given to the CLI when its answer is not
// accepted: once more, with the reason.
const maxAttempts = 2

// Delegate hands each run of a job kind to the CLI called name as one whole
// task: the kind's instructions, the task with everything the kind's tools
// would have returned, and the pictures. The CLI's one answer is the result;
// an answer that does not match the kind's result or its check is given back
// once with the reason.
func (r *Runner) Delegate(name, model string) agent.Delegate {
	return func(ctx context.Context, in agent.Input) (*agent.Result, error) {
		schema, err := json.Marshal(in.Kind.Result)
		if err != nil {
			return nil, err
		}
		res := &agent.Result{}
		rejected := ""
		for range maxAttempts {
			out, err := r.Run(ctx, name, model, Task{Prompt: prompt(in, schema, rejected), Images: in.Images, Schema: schema})
			res.Steps++
			res.Usage.InputTokens += out.Usage.InputTokens
			res.Usage.OutputTokens += out.Usage.OutputTokens
			if err != nil {
				return res, err
			}
			value, why := accept(in, out)
			if why == nil {
				res.Value = value
				return res, nil
			}
			rejected = why.Error()
		}
		return res, r.failed(name, &Error{CLI: name, Code: codeNoResult}, rejected)
	}
}

// accept returns the answer as the kind's result, or why it is not one.
func accept(in agent.Input, out Output) (json.RawMessage, error) {
	value := out.Structured
	if value == nil {
		var err error
		if value, err = extractJSON(out.Text); err != nil {
			return nil, err
		}
	}
	if err := in.Kind.Result.Validate(value); err != nil {
		return nil, err
	}
	if in.Check != nil {
		if err := in.Check(value); err != nil {
			return nil, err
		}
	}
	return value, nil
}

// extractJSON takes the JSON object out of an answer that may have put a code
// fence or a sentence around it.
func extractJSON(text string) (json.RawMessage, error) {
	text = strings.TrimSpace(text)
	start, end := strings.IndexByte(text, '{'), strings.LastIndexByte(text, '}')
	if start < 0 || end < start {
		return nil, errors.New("the reply holds no JSON object")
	}
	raw := []byte(text[start : end+1])
	if !json.Valid(raw) {
		return nil, errors.New("the JSON object in the reply is not valid JSON")
	}
	var compact bytes.Buffer
	_ = json.Compact(&compact, raw)
	return compact.Bytes(), nil
}

// prompt writes one run of a kind as a task for a CLI.
func prompt(in agent.Input, schema []byte, rejected string) string {
	var b strings.Builder
	b.WriteString("You are doing one task for Mentora, a study app, in a run without a terminal. Everything the task needs is in this message")
	if len(in.Images) > 0 {
		b.WriteString(" and in the pictures named below")
	}
	b.WriteString(". Do not run commands, do not use the web, and do not read or change any file")
	if len(in.Images) > 0 {
		b.WriteString(" other than those pictures")
	}
	b.WriteString(".\n\nWhen you are done, reply with the result only: one JSON object that matches the JSON Schema at the end of this message, with no text before or after it and no code fence. Keep string lengths within what the descriptions in the schema and the instructions allow.\n\n")
	b.WriteString("The instructions below were written for an app that gives the model tools. Here there are none:\n")
	if len(in.Kind.Tools) > 0 {
		fmt.Fprintf(&b, "- where they say to call %s, what those tools return is already in the task below;\n", strings.Join(in.Kind.Tools, " or "))
	}
	fmt.Fprintf(&b, "- where they say to call %s, give the result as your reply instead.\n\n", agent.SubmitTool)
	fmt.Fprintf(&b, "=== Instructions ===\n%s\n=== End of instructions ===\n\n", in.Kind.System)
	fmt.Fprintf(&b, "=== Task ===\n%s\n=== End of task ===\n\n", in.Task)
	if n := len(in.Images); n > 0 {
		fmt.Fprintf(&b, "=== Pictures ===\nThe task refers to the attached pictures #1 to #%d. Where the tool takes attachments they are attached; they are also these files in the current working folder, and you should look at each of them:\n", n)
		for i, img := range in.Images {
			fmt.Fprintf(&b, "#%d: %s\n", i+1, ImageName(i+1, img.MediaType))
		}
		b.WriteString("\n")
	}
	if rejected != "" {
		fmt.Fprintf(&b, "=== Your previous reply was not accepted ===\n%s. Give the whole result again, corrected.\n\n", rejected)
	}
	fmt.Fprintf(&b, "=== JSON Schema of the result ===\n%s\n", schema)
	return b.String()
}
