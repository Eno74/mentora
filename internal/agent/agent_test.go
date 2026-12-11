package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"harness/internal/llm"
	"harness/internal/llm/fake"
)

var notesResult = Schema{Type: "object", Required: []string{"title", "notes_md"}, Properties: map[string]Schema{
	"title":    {Type: "string", MaxLength: 20},
	"notes_md": {Type: "string"},
}}

func testKind(tools ...string) Kind {
	return Kind{
		Name:   "summary",
		System: "Summarize what you read.",
		Merge:  "Merge the partial results.",
		Tools:  tools,
		Result: notesResult,
		Limits: Limits{MaxSteps: 6, MaxTokens: 10_000, MaxOutputTokens: 500, MaxToolOutput: 1000},
	}
}

// readTool records its calls and answers with text.
func readTool(name, text string, calls *[]string) Tool {
	return Tool{
		Name:        name,
		Description: "Read one item.",
		Input:       Schema{Type: "object", Required: []string{"id"}, Properties: map[string]Schema{"id": {Type: "integer"}}},
		Run: func(_ context.Context, input json.RawMessage) (string, error) {
			*calls = append(*calls, string(input))
			return text, nil
		},
	}
}

func submit(id string, title, notes string) llm.ToolCall {
	return fake.Call(id, SubmitTool, map[string]string{"title": title, "notes_md": notes})
}

func stopReason(t *testing.T, err error) Reason {
	t.Helper()
	var stop *StopError
	if !errors.As(err, &stop) {
		t.Fatalf("error %v is not a StopError", err)
	}
	return stop.Reason
}

func TestRunReadsThroughToolsAndReturnsTheSubmittedResult(t *testing.T) {
	var calls []string
	p := fake.New(
		fake.Calls(fake.Call("c1", "read", map[string]int{"id": 7})),
		fake.Calls(submit("c2", "Week 1", "# Notes")),
	)
	res, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: testKind("read"), Toolbox: []Tool{readTool("read", "lecture text", &calls)}, Task: "Course: Algorithms"})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Value) != `{"notes_md":"# Notes","title":"Week 1"}` || res.Steps != 2 || res.Usage != (llm.Usage{InputTokens: 200, OutputTokens: 40}) {
		t.Fatalf("result: %s steps=%d usage=%+v", res.Value, res.Steps, res.Usage)
	}
	if len(calls) != 1 || calls[0] != `{"id":7}` {
		t.Fatalf("tool calls: %v", calls)
	}
	reqs := p.Requests()
	if reqs[0].System != "Summarize what you read." || reqs[0].MaxTokens != 500 || reqs[0].Messages[0].Text != "Course: Algorithms" {
		t.Fatalf("first request: %+v", reqs[0])
	}
	var offered []string
	for _, tool := range reqs[0].Tools {
		offered = append(offered, tool.Name)
	}
	if strings.Join(offered, ",") != "read,"+SubmitTool {
		t.Fatalf("offered tools: %v", offered)
	}
	if got := fake.LastResults(reqs[1]); len(got) != 1 || got[0] != (llm.ToolResult{CallID: "c1", Content: "lecture text"}) {
		t.Fatalf("tool result sent back: %+v", got)
	}
}

// The whitelist is the security boundary: a tool the kind does not list is not
// shown to the model and does not run even when the model names it.
func TestToolOutsideTheKindsWhitelistIsNeitherOfferedNorExecuted(t *testing.T) {
	var allowed, forbidden []string
	p := fake.New(
		fake.Calls(fake.Call("c1", "delete_everything", map[string]int{"id": 1}), fake.Call("c2", "made_up", map[string]int{})),
		fake.Calls(submit("c3", "t", "n")),
	)
	_, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: testKind("read"),
		Toolbox: []Tool{readTool("read", "x", &allowed), readTool("delete_everything", "x", &forbidden)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(forbidden) != 0 {
		t.Fatalf("a tool outside the whitelist ran: %v", forbidden)
	}
	reqs := p.Requests()
	for _, tool := range reqs[0].Tools {
		if tool.Name == "delete_everything" {
			t.Fatal("a tool outside the whitelist was offered to the model")
		}
	}
	for _, r := range fake.LastResults(reqs[1]) {
		if !r.IsError || !strings.Contains(r.Content, "no tool named") {
			t.Fatalf("result for an unlisted tool: %+v", r)
		}
	}
}

func TestKindListingAToolTheJobWasNotGivenIsAnError(t *testing.T) {
	_, err := Run(context.Background(), Input{Provider: fake.New(), Model: "m", Kind: testKind("read", "fetch")})
	if err == nil || !strings.Contains(err.Error(), `"read"`) {
		t.Fatalf("got %v", err)
	}
}

func TestInvalidToolInputNeverReachesTheTool(t *testing.T) {
	var calls []string
	p := fake.New(
		fake.Calls(fake.Call("c1", "read", map[string]string{"id": "../../etc/passwd"})),
		fake.Calls(fake.Call("c2", "read", map[string]any{"id": 1, "path": "/etc/passwd"})),
		fake.Calls(llm.ToolCall{ID: "c3", Name: "read", Input: json.RawMessage(`null`)}),
		fake.Calls(submit("c4", "t", "n")),
	)
	if _, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: testKind("read"), Toolbox: []Tool{readTool("read", "x", &calls)}}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("tool ran with invalid input: %v", calls)
	}
	wants := []string{"id must be an integer", "path is not a known property", "value must be an object"}
	for i, want := range wants {
		got := fake.LastResults(p.Requests()[i+1])
		if len(got) != 1 || !got[0].IsError || !strings.Contains(got[0].Content, want) {
			t.Errorf("call %d: result %+v, want an error mentioning %q", i+1, got, want)
		}
	}
}

func TestRejectedResultCanBeCorrected(t *testing.T) {
	p := fake.New(
		fake.Calls(fake.Call("c1", SubmitTool, map[string]string{"title": "only a title"})),
		fake.Calls(submit("c2", "a title that is far too long for the schema", "n")),
		fake.Calls(submit("c3", "ok", "n")),
	)
	res, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: testKind()})
	if err != nil {
		t.Fatal(err)
	}
	if res.Steps != 3 || !strings.Contains(string(res.Value), `"title":"ok"`) {
		t.Fatalf("steps=%d value=%s", res.Steps, res.Value)
	}
	reqs := p.Requests()
	if got := fake.LastResults(reqs[1]); !got[0].IsError || !strings.Contains(got[0].Content, "notes_md is required") {
		t.Fatalf("first rejection: %+v", got)
	}
	if got := fake.LastResults(reqs[2]); !strings.Contains(got[0].Content, "title must be at most 20 characters") {
		t.Fatalf("second rejection: %+v", got)
	}
}

func TestTextWithoutAToolCallIsAnsweredWithAReminder(t *testing.T) {
	p := fake.New(fake.Text("Here are your notes: ..."), fake.Calls(submit("c1", "t", "n")))
	if _, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: testKind()}); err != nil {
		t.Fatal(err)
	}
	last := p.Requests()[1].Messages
	if got := last[len(last)-1]; got.Role != llm.RoleUser || !strings.Contains(got.Text, SubmitTool) {
		t.Fatalf("reminder: %+v", got)
	}
}

func TestStepLimitStopsTheRunAfterWarningTheModel(t *testing.T) {
	var calls []string
	read := fake.Calls(fake.Call("c", "read", map[string]int{"id": 1}))
	p := fake.New(read, read, read, read)
	kind := testKind("read")
	kind.Limits.MaxSteps = 3
	res, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: kind, Toolbox: []Tool{readTool("read", "x", &calls)}})
	if stopReason(t, err) != ReasonSteps {
		t.Fatalf("reason: %v", err)
	}
	if res.Steps != 3 || len(p.Requests()) != 3 {
		t.Fatalf("steps=%d model calls=%d", res.Steps, len(p.Requests()))
	}
	// The request for the last step ends with the warning; earlier ones do not.
	for i, req := range p.Requests() {
		warned := strings.Contains(req.Messages[len(req.Messages)-1].Text, "One step is left")
		if warned != (i == 2) {
			t.Errorf("request %d: warned=%v", i+1, warned)
		}
	}
}

func TestTokenLimitStopsTheRunBeforeTheNextCall(t *testing.T) {
	var calls []string
	read := fake.Calls(fake.Call("c", "read", map[string]int{"id": 1}))
	p := fake.New(read, read, read, read)
	kind := testKind("read")
	kind.Limits.MaxTokens = 240 // each scripted call costs 120
	res, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: kind, Toolbox: []Tool{readTool("read", "x", &calls)}})
	if stopReason(t, err) != ReasonTokens {
		t.Fatalf("reason: %v", err)
	}
	if len(p.Requests()) != 2 || res.Usage.InputTokens+res.Usage.OutputTokens != 240 {
		t.Fatalf("model calls=%d usage=%+v", len(p.Requests()), res.Usage)
	}
}

func TestProviderStopReasonsEndTheRun(t *testing.T) {
	for stop, want := range map[llm.StopReason]Reason{
		llm.StopMaxTokens: ReasonOutput,
		llm.StopRefusal:   ReasonRefused,
		llm.StopContext:   ReasonContext,
	} {
		p := fake.New(func(context.Context, llm.Request) (*llm.Response, error) {
			// A cut-off turn may still hold a (truncated) submit call; it must not be accepted.
			resp := fake.Reply("", submit("c1", "t", "n"))
			resp.Stop = stop
			return resp, nil
		})
		res, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: testKind()})
		if stopReason(t, err) != want || res.Value != nil {
			t.Errorf("%s: err=%v value=%s", stop, err, res.Value)
		}
	}
}

func TestProviderErrorEndsTheRunUnchanged(t *testing.T) {
	cause := &llm.Error{Provider: "deepseek", Kind: llm.KindRateLimit, Status: 429}
	res, err := Run(context.Background(), Input{Provider: fake.New(fake.Fail(cause)), Model: "m", Kind: testKind()})
	if err != cause || res == nil || res.Value != nil {
		t.Fatalf("err=%v res=%+v", err, res)
	}
}

func TestCancellationInterruptsAModelCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := Run(ctx, Input{Provider: fake.New(fake.Hang()), Model: "m", Kind: testKind()})
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context was cancelled")
	}
}

func TestCancellationInterruptsATool(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	slow := Tool{Name: "read", Input: Schema{Type: "object"}, Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
		cancel()
		<-ctx.Done()
		return "", errors.New("fetch aborted")
	}}
	p := fake.New(fake.Calls(fake.Call("c1", "read", map[string]int{})), fake.Calls(submit("c2", "t", "n")))
	_, err := Run(ctx, Input{Provider: p, Model: "m", Kind: testKind("read"), Toolbox: []Tool{slow}})
	if !errors.Is(err, context.Canceled) || len(p.Requests()) != 1 {
		t.Fatalf("err=%v model calls=%d", err, len(p.Requests()))
	}
}

func TestToolErrorGoesToTheModelAndFatalEndsTheRun(t *testing.T) {
	storeDown := errors.New("database is closed")
	failing := func(err error) Tool {
		return Tool{Name: "read", Input: Schema{Type: "object"}, Run: func(context.Context, json.RawMessage) (string, error) { return "", err }}
	}
	read := fake.Calls(fake.Call("c1", "read", map[string]int{}))

	p := fake.New(read, fake.Calls(submit("c2", "t", "n")))
	if _, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: testKind("read"), Toolbox: []Tool{failing(errors.New("no material 9 in this job"))}}); err != nil {
		t.Fatal(err)
	}
	if got := fake.LastResults(p.Requests()[1]); !got[0].IsError || got[0].Content != "no material 9 in this job" {
		t.Fatalf("tool error sent to the model: %+v", got)
	}

	p = fake.New(read, fake.Calls(submit("c2", "t", "n")))
	_, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: testKind("read"), Toolbox: []Tool{failing(Fatal(storeDown))}})
	if !errors.Is(err, storeDown) || len(p.Requests()) != 1 {
		t.Fatalf("err=%v model calls=%d", err, len(p.Requests()))
	}
}

func TestOversizedToolOutputIsCutWithANotice(t *testing.T) {
	var calls []string
	p := fake.New(fake.Calls(fake.Call("c1", "read", map[string]int{"id": 1})), fake.Calls(submit("c2", "t", "n")))
	kind := testKind("read")
	kind.Limits.MaxToolOutput = 10
	// 4 three-byte runes: the cut must not split one.
	if _, err := Run(context.Background(), Input{Provider: p, Model: "m", Kind: kind, Toolbox: []Tool{readTool("read", "가나다라", &calls)}}); err != nil {
		t.Fatal(err)
	}
	got := fake.LastResults(p.Requests()[1])[0].Content
	if !strings.HasPrefix(got, "가나다\n[output cut here: 9 of 12 bytes shown]") {
		t.Fatalf("tool output: %q", got)
	}
}

func TestMergeCombinesPartsInOneCallWhenTheyFit(t *testing.T) {
	p := fake.New(fake.Calls(submit("c1", "Merged", "# All")))
	parts := []Part{{Label: "part 1", Value: json.RawMessage(`{"notes_md":"alpha"}`)}, {Label: "part 2", Value: json.RawMessage(`{"notes_md":"beta"}`)}}
	res, err := Merge(context.Background(), Input{Provider: p, Model: "m", Kind: testKind("read"), Task: "Course: Algorithms"}, parts, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Value), `"title":"Merged"`) || res.Steps != 1 {
		t.Fatalf("value=%s steps=%d", res.Value, res.Steps)
	}
	req := p.Requests()[0]
	if req.System != "Merge the partial results." || len(req.Tools) != 1 || req.Tools[0].Name != SubmitTool {
		t.Fatalf("merge call: system=%q tools=%+v", req.System, req.Tools)
	}
	task := req.Messages[0].Text
	for _, want := range []string{"Course: Algorithms", "partial result 1 of 2: part 1", `{"notes_md":"alpha"}`, "partial result 2 of 2: part 2", `{"notes_md":"beta"}`} {
		if !strings.Contains(task, want) {
			t.Errorf("merge task lacks %q:\n%s", want, task)
		}
	}
}

// Nothing may be dropped because the parts do not fit one prompt: they are
// merged in groups and the group results merged again.
func TestMergeGoesInRoundsWhenPartsExceedTheBudget(t *testing.T) {
	part := func(label string) Part {
		return Part{Label: label, Value: json.RawMessage(`{"notes_md":"` + strings.Repeat("x", 240) + `"}`)} // about 100 tokens
	}
	seen := map[string]bool{}
	merged := 0
	p := fake.Func(func(_ context.Context, req llm.Request) (*llm.Response, error) {
		task := req.Messages[0].Text
		for _, label := range []string{"p1", "p2", "p3", "p4"} {
			if strings.Contains(task, ": "+label+" ---") {
				seen[label] = true
			}
		}
		merged++
		return fake.Reply("", submit("c", "m", "short")), nil
	})
	res, err := Merge(context.Background(), Input{Provider: p, Model: "m", Kind: testKind()}, []Part{part("p1"), part("p2"), part("p3"), part("p4")}, 250)
	if err != nil {
		t.Fatal(err)
	}
	if merged != 3 || len(seen) != 4 || res.Steps != 3 {
		t.Fatalf("merge calls=%d parts seen=%v steps=%d", merged, seen, res.Steps)
	}
}

func TestMergeFailsLoudlyWhenNoTwoPartsFit(t *testing.T) {
	big := Part{Label: "p", Value: json.RawMessage(`{"notes_md":"` + strings.Repeat("x", 2400) + `"}`)}
	p := fake.New()
	_, err := Merge(context.Background(), Input{Provider: p, Model: "m", Kind: testKind()}, []Part{big, big}, 250)
	if stopReason(t, err) != ReasonContext || len(p.Requests()) != 0 {
		t.Fatalf("err=%v model calls=%d", err, len(p.Requests()))
	}
}

func TestMergeSharesOneTokenLimitAcrossItsCalls(t *testing.T) {
	part := Part{Label: "p", Value: json.RawMessage(`{"notes_md":"` + strings.Repeat("x", 240) + `"}`)}
	p := fake.Func(func(context.Context, llm.Request) (*llm.Response, error) {
		return fake.Reply("", submit("c", "m", "short")), nil
	})
	kind := testKind()
	kind.Limits.MaxTokens = 240 // two scripted calls
	res, err := Merge(context.Background(), Input{Provider: p, Model: "m", Kind: kind}, []Part{part, part, part, part}, 250)
	if stopReason(t, err) != ReasonTokens || res.Steps != 2 {
		t.Fatalf("err=%v steps=%d", err, res.Steps)
	}
}

func TestDescribeGivesStableCodesAndNoUpstreamText(t *testing.T) {
	for want, err := range map[string]error{
		"provider_auth":       &llm.Error{Provider: "deepseek", Kind: llm.KindAuth, Status: 401, Code: "sk-leaked"},
		"provider_rate_limit": &llm.Error{Provider: "deepseek", Kind: llm.KindRateLimit, Status: 429},
		"provider_network":    &llm.Error{Provider: "deepseek", Kind: llm.KindNetwork, Cause: errors.New("dial tcp 10.0.0.1: refused")},
		"step_limit":          &StopError{Reason: ReasonSteps},
		"context_overflow":    &StopError{Reason: ReasonContext},
		"canceled":            context.Canceled,
		"timeout":             context.DeadlineExceeded,
		"internal":            errors.New("sql: database is closed"),
	} {
		code, message := Describe(err)
		if code != want || message == "" {
			t.Errorf("%v: code=%q message=%q, want code %q", err, code, message, want)
		}
		for _, leak := range []string{"sk-leaked", "10.0.0.1", "sql:"} {
			if strings.Contains(message, leak) {
				t.Errorf("%v: message %q leaks %q", err, message, leak)
			}
		}
	}
}

func TestSchemaSentToTheModelClosesObjectsAndOmitsLocalLimits(t *testing.T) {
	raw, err := json.Marshal(Schema{Type: "object", Required: []string{"tags"}, Properties: map[string]Schema{
		"tags": {Type: "array", MaxItems: 3, Items: &Schema{Type: "object", Properties: map[string]Schema{"name": {Type: "string", MaxLength: 5, Enum: []string{"a", "b"}}}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"object","properties":{"tags":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string","enum":["a","b"]}},"additionalProperties":false}}},"required":["tags"],"additionalProperties":false}`
	if string(raw) != want {
		t.Fatalf("\n got %s\nwant %s", raw, want)
	}
}

// A delegated run is held to the loop's contract: its value matches the
// kind's result and passes Check, and the merge goes to the same delegate.
func TestDelegatedRunsAreHeldToTheResultContract(t *testing.T) {
	answers := []string{`{"title":"Part one","notes_md":"a"}`, `{"title":"Part two","notes_md":"b"}`, `{"title":"Merged","notes_md":"ab"}`, `{"title":"x"}`}
	var tasks []string
	delegate := func(_ context.Context, in Input) (*Result, error) {
		tasks = append(tasks, in.Kind.System)
		answer := answers[0]
		answers = answers[1:]
		return &Result{Value: json.RawMessage(answer), Usage: llm.Usage{InputTokens: 10, OutputTokens: 1}, Steps: 1}, nil
	}
	kind := testKind("read")
	var parts []Part
	for range 2 {
		res, err := Run(context.Background(), Input{Kind: kind, Task: "part", Delegate: delegate})
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, Part{Label: "part", Value: res.Value})
	}
	merged, err := Merge(context.Background(), Input{Kind: kind, Task: "merge", Delegate: delegate}, parts, 10_000)
	if err != nil || string(merged.Value) != `{"title":"Merged","notes_md":"ab"}` || tasks[2] != kind.Merge {
		t.Fatalf("merge: %v %s %q", err, merged.Value, tasks)
	}
	// The last answer lacks notes_md.
	if _, err := Run(context.Background(), Input{Kind: kind, Task: "part", Delegate: delegate}); err == nil || !strings.Contains(err.Error(), "notes_md") {
		t.Fatalf("a result without notes_md: %v", err)
	}
}

type ownReason struct{}

func (ownReason) Error() string                    { return "the CLI said something" }
func (ownReason) Describe() (code, message string) { return "cli_login", "Sign in again." }

func TestDescribeLetsAnErrorNameItself(t *testing.T) {
	if code, message := Describe(fmt.Errorf("run: %w", ownReason{})); code != "cli_login" || message != "Sign in again." {
		t.Fatalf("%s %q", code, message)
	}
}
