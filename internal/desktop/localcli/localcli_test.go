//go:build unix

package localcli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"harness/internal/agent"
	"harness/internal/child/childtest"
	"harness/internal/llm"
)

// fakes stands in programs for the CLIs. Each script finds the folder to
// leave its records in in $FAKE_OUT; a name without a script is a CLI that is
// not installed.
func fakes(t *testing.T, scripts map[string]string) (*Runner, string) {
	t.Helper()
	out := t.TempDir()
	t.Setenv("FAKE_OUT", out)
	r := &Runner{Work: filepath.Join(t.TempDir(), "work"), Paths: map[string]string{}}
	for _, c := range clis {
		r.Paths[c.name] = filepath.Join(out, "not-installed", c.program)
		if body, ok := scripts[c.name]; ok {
			r.Paths[c.name] = childtest.Script(t, body)
		}
	}
	return r, out
}

func record(t *testing.T, out, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(out, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The settings screen learns what each CLI says about itself, and nothing of
// the account behind it.
func TestStatusesAskEachCLIItself(t *testing.T) {
	r, _ := fakes(t, map[string]string{
		Claude: `if [ "$1" = "--version" ]; then echo "2.1.400 (Claude Code)"; exit 0; fi
if [ "$1 $2" = "auth status" ]; then echo '{"loggedIn":true,"authMethod":"claude.ai","email":"someone@example.com","orgName":"Someone"}'; exit 0; fi
exit 3`,
		Codex: `if [ "$1" = "--version" ]; then echo "codex-cli 0.200.0"; exit 0; fi
if [ "$1 $2" = "login status" ]; then echo "Not logged in"; exit 1; fi
exit 3`,
	})
	got := r.Statuses(context.Background())
	want := []Status{
		{Name: Claude, Label: claude.label, Installed: true, Version: "2.1.400 (Claude Code)", Login: Login{State: "signed_in", Method: "subscription"}, LoginCommand: "claude auth login"},
		{Name: Codex, Label: codex.label, Installed: true, Version: "codex-cli 0.200.0", Login: Login{State: "signed_out"}, LoginCommand: "codex login"},
		{Name: Antigravity, Label: antigravity.label, Login: Login{State: "unknown"}, LoginCommand: "agy"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("statuses:\n got %+v\nwant %+v", got, want)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "example.com") || strings.Contains(string(raw), "Someone") {
		t.Fatalf("the account behind a CLI reached the screen: %s", raw)
	}
	if err := r.OpenLogin(Antigravity); !IsMissing(err) {
		t.Fatalf("sign-in of a CLI that is not installed: %v", err)
	}
	if err := r.OpenLogin(Claude); !errors.Is(err, ErrNoWindow) {
		t.Fatalf("sign-in window off Windows: %v", err)
	}
}

const claudeAnswer = `printf '%s\n' "$@" > "$FAKE_OUT/args"
cat > "$FAKE_OUT/stdin"
pwd > "$FAKE_OUT/pwd"
ls > "$FAKE_OUT/files"
echo '{"type":"system","subtype":"init"}'
echo '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Writing "}}}'
echo '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"the note"}}}'
echo '{"type":"result","subtype":"success","is_error":false,"result":"{\"title\":\"from text\"}","structured_output":{"title":"T"},"usage":{"input_tokens":10,"cache_read_input_tokens":5,"output_tokens":7}}'`

// A run hands Claude Code the whole task on standard input, in a folder of
// its own with the pictures, with only the read tool, and takes the checked
// answer from its result.
func TestRunGivesTheTaskWholeAndReadsTheAnswer(t *testing.T) {
	r, out := fakes(t, map[string]string{Claude: claudeAnswer})
	var mu sync.Mutex
	var streamed strings.Builder
	schema := json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}},"required":["title"],"additionalProperties":false}`)
	task := Task{
		Prompt: "Write the note of page 1.\nLook at #1.",
		Images: []llm.Image{{MediaType: "image/png", Data: []byte("\x89PNG\r\n\x1a\nfake")}},
		Schema: schema,
		OnText: func(s string) { mu.Lock(); streamed.WriteString(s); mu.Unlock() },
	}
	got, err := r.Run(context.Background(), Claude, "default", task)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Structured) != `{"title":"T"}` || got.Text != `{"title":"from text"}` || got.Usage != (llm.Usage{InputTokens: 15, OutputTokens: 7}) {
		t.Fatalf("output: %+v", got)
	}
	if streamed.String() != "Writing the note" {
		t.Fatalf("streamed %q", streamed.String())
	}
	if stdin := record(t, out, "stdin"); stdin != task.Prompt {
		t.Fatalf("prompt on standard input: %q", stdin)
	}
	args := strings.Split(strings.TrimSpace(record(t, out, "args")), "\n")
	for _, pair := range [][2]string{{"--tools", "Read"}, {"--permission-mode", "dontAsk"}, {"--setting-sources", "project"}, {"--json-schema", string(schema)}, {"--disallowedTools", "mcp__*"}} {
		i := slices.Index(args, pair[0])
		if i < 0 || i+1 >= len(args) || args[i+1] != pair[1] {
			t.Errorf("args %q lack %s %s", args, pair[0], pair[1])
		}
	}
	if slices.Contains(args, "--model") || !slices.Contains(args, "--strict-mcp-config") || !slices.Contains(args, "--no-session-persistence") {
		t.Errorf("args: %q", args)
	}
	if files := record(t, out, "files"); files != "image-01.png\nschema.json\n" {
		t.Fatalf("the work folder held %q", files)
	}
	dir := strings.TrimSpace(record(t, out, "pwd"))
	if !strings.HasPrefix(dir, r.Work) {
		t.Fatalf("ran in %s, not under %s", dir, r.Work)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the work folder is still there: %v", err)
	}
}

// Antigravity reads its one prompt as a stream message, in accept-edits mode
// inside its sandbox.
func TestAntigravityGetsThePromptAsAStreamMessage(t *testing.T) {
	r, out := fakes(t, map[string]string{Antigravity: `printf '%s\n' "$@" > "$FAKE_OUT/args"
cat > "$FAKE_OUT/stdin"
echo '{"event":"init","conversation_id":"c"}'
echo '{"event":"step_update","step_update":{"step_type":"agent_response","state":"ACTIVE","text_delta":"ok"}}'
echo '{"event":"result","result":{"status":"SUCCESS","response":"{\"title\":\"A\"}","usage":{"input_tokens":30,"output_tokens":4,"thinking_tokens":6}}}'`})
	got, err := r.Run(context.Background(), Antigravity, "gemini-4-neon-medium", Task{Prompt: "line one\n\"quoted\""})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != `{"title":"A"}` || got.Structured != nil || got.Usage != (llm.Usage{InputTokens: 30, OutputTokens: 10}) {
		t.Fatalf("output: %+v", got)
	}
	var msg struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(record(t, out, "stdin")), &msg); err != nil || msg.Event != "user" || msg.Message.Content != "line one\n\"quoted\"" {
		t.Fatalf("stdin %q: %v", record(t, out, "stdin"), err)
	}
	args := strings.Fields(record(t, out, "args"))
	if !slices.Contains(args, "accept-edits") || !slices.Contains(args, "--sandbox") || !slices.Contains(args, "gemini-4-neon-medium") || slices.Contains(args, "-p") {
		t.Fatalf("args: %q", args)
	}
}

// codexScript answers through the file named after --output-last-message,
// a bad answer first and a good one, in a code fence, after that.
const codexScript = `while [ $# -gt 0 ]; do
  case "$1" in --output-last-message) answer="$2"; shift;; esac
  shift
done
n=$(cat "$FAKE_OUT/count" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$FAKE_OUT/count"
cat > "$FAKE_OUT/stdin$n"
echo '{"type":"thread.started"}'
echo '{"type":"error","message":"Reconnecting... 1/5"}'
if [ "$n" = 1 ] || [ -n "$ALWAYS_BAD" ]; then
  printf '{"title":"bad"}' > "$answer"
else
  printf 'Here it is:\n` + "```json" + `\n{"title": "ok"}\n` + "```" + `\n' > "$answer"
fi
echo '{"type":"item.completed","item":{"type":"agent_message","text":"see the file"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":100,"output_tokens":20,"reasoning_output_tokens":5}}'`

var titleKind = agent.Kind{
	Name:   "title",
	System: "Call read_page, then call " + agent.SubmitTool + ".",
	Tools:  []string{"read_page"},
	Result: agent.Schema{Type: "object", Required: []string{"title"}, Properties: map[string]agent.Schema{"title": {Type: "string"}}},
	Limits: agent.Limits{MaxSteps: 2, MaxTokens: 1000, MaxOutputTokens: 100, MaxToolOutput: 100},
}

func checkTitle(raw json.RawMessage) error {
	var r struct{ Title string }
	_ = json.Unmarshal(raw, &r)
	if r.Title != "ok" {
		return errors.New("the title must be ok")
	}
	return nil
}

// An answer the kind does not accept is given back once with the reason; the
// second answer is the result.
func TestDelegateRetriesOnceWithTheReason(t *testing.T) {
	r, out := fakes(t, map[string]string{Codex: codexScript})
	res, err := agent.Run(context.Background(), agent.Input{
		Kind: titleKind, Task: "Page text: hello", Check: checkTitle, Delegate: r.Delegate(Codex, "default"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Value) != `{"title":"ok"}` || res.Steps != 2 || res.Usage != (llm.Usage{InputTokens: 200, OutputTokens: 50}) {
		t.Fatalf("result: %s %+v", res.Value, res)
	}
	first, second := record(t, out, "stdin1"), record(t, out, "stdin2")
	for _, want := range []string{"Call read_page, then call submit_result.", "Page text: hello", "where they say to call read_page", `"required":["title"]`} {
		if !strings.Contains(first, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, first)
		}
	}
	if strings.Contains(first, "not accepted") || !strings.Contains(second, "not accepted ===\nthe title must be ok.") {
		t.Fatalf("second prompt:\n%s", second)
	}
}

func TestDelegateGivesUpAfterTwoAnswersThatAreNotAccepted(t *testing.T) {
	r, out := fakes(t, map[string]string{Codex: codexScript})
	t.Setenv("ALWAYS_BAD", "1")
	_, err := agent.Run(context.Background(), agent.Input{Kind: titleKind, Task: "x", Check: checkTitle, Delegate: r.Delegate(Codex, "")})
	if code, _ := agent.Describe(err); code != "cli_no_result" {
		t.Fatalf("err %v, code %s", err, code)
	}
	if n := strings.TrimSpace(record(t, out, "count")); n != "2" {
		t.Fatalf("the CLI ran %s times", n)
	}
}

// Cancelling a job kills the CLI and everything it started.
func TestCancelKillsTheCLIAndWhatItStarted(t *testing.T) {
	r, out := fakes(t, map[string]string{Claude: `sleep 30 &
echo "$$ $!" > "$FAKE_OUT/pids"
wait`})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := r.Run(ctx, Claude, "", Task{Prompt: "x"})
		done <- err
	}()
	pids := childtest.PIDs(t, filepath.Join(out, "pids"), 2)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v, want the cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not end when it was cancelled")
	}
	childtest.WaitUntilGone(t, pids...)
}

func TestRunStopsAtItsTimeLimit(t *testing.T) {
	r, out := fakes(t, map[string]string{Codex: `echo "$$" > "$FAKE_OUT/pids"
exec sleep 30`})
	r.Timeout = 300 * time.Millisecond
	_, err := r.Run(context.Background(), Codex, "", Task{Prompt: "x"})
	if code, _ := agent.Describe(err); !errors.Is(err, context.DeadlineExceeded) || code != "timeout" {
		t.Fatalf("err %v, code %s", err, code)
	}
	childtest.WaitUntilGone(t, childtest.PIDs(t, filepath.Join(out, "pids"), 1)...)
}

// What the CLIs say when they fail becomes a reason a student can act on.
func TestFailuresAreNamed(t *testing.T) {
	for _, tc := range []struct {
		name, cli, script, code string
	}{
		{"claude usage limit", Claude, `echo '{"type":"result","subtype":"success","is_error":true,"result":"You'"'"'ve hit your session limit · resets 5pm"}'; exit 1`, "cli_limit"},
		{"claude not signed in", Claude, `echo '{"type":"result","subtype":"success","is_error":true,"result":"Not logged in · Please run /login"}'; exit 1`, "cli_login"},
		{"claude login expired, said by the SDK", Claude, `echo '{"type":"assistant","error":"authentication_failed","message":{}}'
echo '{"type":"result","subtype":"success","is_error":true,"result":"API Error"}'`, "cli_login"},
		{"claude cut at max turns", Claude, `echo '{"type":"result","subtype":"error_max_turns","is_error":true}'`, "cli_failed"},
		{"claude cut at the output limit", Claude, `echo '{"type":"result","subtype":"success","is_error":true,"result":"API Error: Claude'"'"'s response exceeded the 32000 output token maximum. To configure this behavior, set the CLAUDE_CODE_MAX_OUTPUT_TOKENS environment variable."}'`, "output_limit"},
		{"codex cut at the output limit", Codex, `echo '{"type":"turn.failed","error":{"message":"Incomplete response returned, reason: max_output_tokens"}}'; exit 1`, "output_limit"},
		{"codex usage limit", Codex, `echo '{"type":"turn.failed","error":{"message":"You'"'"'ve hit your usage limit. Upgrade to Pro or try again in 2 hours."}}'; exit 1`, "cli_limit"},
		{"codex signed out", Codex, `echo "Error: 401 Unauthorized: please sign in again" >&2; exit 1`, "cli_login"},
		{"antigravity signed out", Antigravity, `echo '{"event":"result","result":{"status":"ERROR","error":"authentication required"}}'; exit 1`, "cli_login"},
		{"antigravity quota", Antigravity, `echo '{"event":"result","result":{"status":"ERROR","error":"RESOURCE_EXHAUSTED: model quota"}}'; exit 1`, "cli_limit"},
		{"crash", Antigravity, `echo "panic: nil map" >&2; exit 2`, "cli_failed"},
		{"no result at all", Codex, `exit 0`, "cli_failed"},
		{"not installed", "", ``, "cli_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := tc.cli
			scripts := map[string]string{name: tc.script}
			if name == "" {
				name, scripts = Codex, nil
			}
			r, _ := fakes(t, scripts)
			_, err := r.Run(context.Background(), name, "", Task{Prompt: "x"})
			var cliErr *Error
			if !errors.As(err, &cliErr) || cliErr.Code != tc.code {
				t.Fatalf("err %v, want %s", err, tc.code)
			}
			code, message := agent.Describe(err)
			if code != tc.code || strings.Contains(message+err.Error(), "limit · ") || strings.Contains(message+err.Error(), "401") {
				t.Fatalf("described as %s %q (%v)", code, message, err)
			}
			// An answer cut at its limit is asked for again in smaller pieces.
			if agent.TooLong(err) != (tc.code == "output_limit") {
				t.Fatalf("too long: %v", agent.TooLong(err))
			}
		})
	}
}

func TestExtractJSONTakesTheObjectOutOfAReply(t *testing.T) {
	for in, want := range map[string]string{
		`{"a": 1}`:                        `{"a":1}`,
		"```json\n{\"a\": [1, 2]}\n```\n": `{"a":[1,2]}`,
		"Here:\n{\"a\": \"}\"}\nDone.":    `{"a":"}"}`,
	} {
		got, err := extractJSON(in)
		if err != nil || string(got) != want {
			t.Errorf("%q: %s %v", in, got, err)
		}
	}
	for _, in := range []string{"", "no json", "{not json}"} {
		if _, err := extractJSON(in); err == nil {
			t.Errorf("%q gave JSON", in)
		}
	}
}
