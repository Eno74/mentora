//go:build unix

package claudecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"harness/internal/child"
	"harness/internal/child/childtest"
	"harness/internal/llm"
)

// standIn writes a shell script that plays the program: it records how it was
// called and prints the given output stream.
func standIn(t *testing.T, stream string) (bin, dir string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "claude-stand-in")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + dir + "/args\"\ncat > \"" + dir + "/stdin\"\nenv > \"" + dir + "/env\"\ncat <<'STREAM'\n" + stream + "\nSTREAM\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, dir
}

const initOK = `{"type":"system","subtype":"init","model":"claude-sonnet-5-5","tools":["StructuredOutput"],"mcp_servers":[]}`

var request = llm.Request{
	Model:  "sonnet",
	System: "You write contest briefs.",
	Tools: []llm.Tool{
		{Name: "fetch_page", Description: "Fetch a page.", Schema: json.RawMessage(`{"type":"object"}`)},
		{Name: "submit_result", Description: "Deliver the result.", Schema: json.RawMessage(`{"type":"object"}`)},
	},
	Messages: []llm.Message{
		{Role: llm.RoleUser, Text: "Announcement text here.", Images: []llm.Image{{MediaType: "image/png", Data: []byte("PNGDATA")}}},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "cli-1", Name: "fetch_page", Input: json.RawMessage(`{"url":"https://contest.example/rules"}`)}}},
		{Role: llm.RoleUser, ToolResults: []llm.ToolResult{{CallID: "cli-1", Content: "Rules: teams of four."}}, Text: "One step is left."},
	},
}

func TestCallPassesTextAndImagesAndReadsTheChosenAction(t *testing.T) {
	bin, dir := standIn(t, initOK+"\n"+`{"type":"result","subtype":"success","is_error":false,"result":"","structured_output":{"action":"submit_result","input":{"summary_md":"ok"}},"usage":{"input_tokens":900,"output_tokens":120,"cache_read_input_tokens":100}}`)
	t.Setenv("DASHBOARD_RUNNER_TOKEN", "runner-token-must-not-leak")
	t.Setenv("CONTEST_FALLBACK_API_KEY", "sk-must-not-leak")
	p := New(bin, dir)
	resp, err := p.Complete(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Message.ToolCalls) != 1 || resp.Message.ToolCalls[0].Name != "submit_result" || string(resp.Message.ToolCalls[0].Input) != `{"summary_md":"ok"}` {
		t.Fatalf("answer: %+v", resp.Message)
	}
	if resp.Usage != (llm.Usage{InputTokens: 1000, OutputTokens: 120}) || p.Model() != "claude-sonnet-5-5" {
		t.Fatalf("usage %+v model %q", resp.Usage, p.Model())
	}
	// What the program was given on standard input: the picture, then the task
	// with the steps so far.
	var sent struct {
		Message struct {
			Content []struct {
				Type   string `json:"type"`
				Text   string `json:"text"`
				Source struct {
					MediaType string `json:"media_type"`
					Data      string `json:"data"`
				} `json:"source"`
			} `json:"content"`
		} `json:"message"`
	}
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	if err := json.Unmarshal(stdin, &sent); err != nil {
		t.Fatalf("stdin is not one JSON message: %v", err)
	}
	c := sent.Message.Content
	if len(c) != 2 || c[0].Type != "image" || c[0].Source.MediaType != "image/png" || c[0].Source.Data != "UE5HREFUQQ==" {
		t.Fatalf("content: %+v", c)
	}
	for _, want := range []string{"Announcement text here.", `you chose fetch_page with input {"url":"https://contest.example/rules"}`, "Rules: teams of four.", "One step is left.", "Choose your next action."} {
		if !strings.Contains(c[1].Text, want) {
			t.Errorf("prompt lacks %q:\n%s", want, c[1].Text)
		}
	}
	// The program's environment holds nothing of the caller's, and tells the
	// program to send nothing but the model request.
	env, _ := os.ReadFile(filepath.Join(dir, "env"))
	if bytes.Contains(env, []byte("must-not-leak")) || bytes.Contains(env, []byte("DASHBOARD_RUNNER_TOKEN")) {
		t.Errorf("the caller's secrets reached the program's environment")
	}
	if !bytes.Contains(env, []byte("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1\n")) {
		t.Errorf("the program was not told to keep to the model request:\n%s", env)
	}
}

// Every flag that keeps the program from acting must be on the command line of
// every call.
func TestEveryCallDisablesTheProgramsTools(t *testing.T) {
	bin, dir := standIn(t, initOK+"\n"+`{"type":"result","subtype":"success","structured_output":{"action":"submit_result","input":{}}}`)
	if _, err := New(bin, dir).Complete(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "args"))
	args := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	value := func(flag string) (string, bool) {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1], true
			}
		}
		return "", false
	}
	if v, ok := value("--tools"); !ok || v != "" {
		t.Errorf(`--tools %q, want ""`, v)
	}
	if v, _ := value("--disallowedTools"); v != "mcp__*" {
		t.Errorf("--disallowedTools %q", v)
	}
	if v, _ := value("--permission-mode"); v != "dontAsk" {
		t.Errorf("--permission-mode %q", v)
	}
	if v, _ := value("--permission-prompts"); v != "none" {
		t.Errorf("--permission-prompts %q", v)
	}
	joined := "\n" + strings.Join(args, "\n") + "\n"
	for _, flag := range []string{"--print", "--strict-mcp-config", "--safe-mode", "--disable-slash-commands", "--no-session-persistence"} {
		if !strings.Contains(joined, "\n"+flag+"\n") {
			t.Errorf("missing %s", flag)
		}
	}
	for _, forbidden := range []string{"--dangerously-skip-permissions", "--allowedTools", "--allowed-tools", "--mcp-config", "--add-dir", "bypassPermissions"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("command line has %s", forbidden)
		}
	}
}

// If the program reports any tool of its own, the call is stopped before its
// answer is used.
func TestCallIsStoppedWhenTheProgramHasTools(t *testing.T) {
	for name, init := range map[string]string{
		"built-in tools": `{"type":"system","subtype":"init","tools":["Bash","Read","WebFetch","StructuredOutput"],"mcp_servers":[]}`,
		"an MCP server":  `{"type":"system","subtype":"init","tools":["StructuredOutput"],"mcp_servers":[{"name":"files","status":"connected"}]}`,
	} {
		bin, dir := standIn(t, init+"\n"+`{"type":"result","subtype":"success","structured_output":{"action":"submit_result","input":{"summary_md":"written with tools"}}}`)
		resp, err := New(bin, dir).Complete(context.Background(), request)
		var e *Error
		if !errors.As(err, &e) || e.Reason != ReasonError || resp != nil {
			t.Errorf("%s: resp=%v err=%v", name, resp, err)
		}
	}
}

func TestFailuresAreClassified(t *testing.T) {
	for name, c := range map[string]struct {
		result string
		reason string
		resets string
		kind   llm.ErrorKind
	}{
		"session limit":  {`{"type":"result","subtype":"success","is_error":true,"result":"You've hit your session limit · resets 3:45pm"}`, ReasonLimit, "3:45pm", llm.KindRateLimit},
		"weekly limit":   {`{"type":"result","subtype":"success","is_error":true,"result":"You've hit your weekly limit · resets Mon 12:00am"}`, ReasonLimit, "Mon 12:00am", llm.KindRateLimit},
		"status 429":     {`{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"Request rejected (429)"}`, ReasonLimit, "", llm.KindRateLimit},
		"not logged in":  {`{"type":"result","subtype":"success","is_error":true,"result":"Not logged in · Please run /login"}`, ReasonNotSignedIn, "", llm.KindAuth},
		"login expired":  {`{"type":"result","subtype":"success","is_error":true,"result":"Login expired · Please run /login"}`, ReasonNotSignedIn, "", llm.KindAuth},
		"server error":   {`{"type":"result","subtype":"success","is_error":true,"api_error_status":529,"result":"API Error: Overloaded"}`, ReasonError, "", llm.KindUnavailable},
		"too many turns": {`{"type":"result","subtype":"error_max_turns","is_error":true}`, ReasonError, "", llm.KindUnavailable},
		"no output":      {``, ReasonError, "", llm.KindUnavailable},
	} {
		bin, dir := standIn(t, initOK+"\n"+c.result)
		_, err := New(bin, dir).Complete(context.Background(), request)
		var e *Error
		var le *llm.Error
		if !errors.As(err, &e) || e.Reason != c.reason || e.Resets != c.resets || !errors.As(err, &le) || le.Kind != c.kind {
			t.Errorf("%s: %v (%+v)", name, err, e)
		}
	}
	_, err := New(filepath.Join(t.TempDir(), "absent"), t.TempDir()).Complete(context.Background(), request)
	var e *Error
	if !errors.As(err, &e) || e.Reason != ReasonError {
		t.Errorf("missing program: %v", err)
	}
}

func TestProseInsteadOfAnActionGoesBackToTheLoopAsText(t *testing.T) {
	bin, dir := standIn(t, initOK+"\n"+`{"type":"result","subtype":"success","is_error":false,"result":"Here is the brief: ..."}`)
	resp, err := New(bin, dir).Complete(context.Background(), request)
	if err != nil || len(resp.Message.ToolCalls) != 0 || resp.Message.Text != "Here is the brief: ..." || resp.Stop != llm.StopEnd {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}

func TestLoginStatus(t *testing.T) {
	dir := t.TempDir()
	write := func(body string, exit int) string {
		bin := filepath.Join(dir, "claude")
		script := "#!/bin/sh\ncat <<'OUT'\n" + body + "\nOUT\nexit " + string(rune('0'+exit)) + "\n"
		if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return bin
	}
	in := New(write(`{"loggedIn":true,"authMethod":"claude.ai","email":"owner@example.com","loginExpiresAt":"2026-12-20T17:04:11.000Z"}`, 0), dir).Login(context.Background())
	if in.SignedIn == nil || !*in.SignedIn || in.ExpiresAt != 1797786251000 {
		t.Errorf("signed in: %+v", in)
	}
	out := New(write(`{"loggedIn":false,"authMethod":"none","loginExpiresAt":null}`, 1), dir).Login(context.Background())
	if out.SignedIn == nil || *out.SignedIn || out.ExpiresAt != 0 {
		t.Errorf("signed out: %+v", out)
	}
	if unknown := New(filepath.Join(dir, "absent"), dir).Login(context.Background()); unknown.SignedIn != nil {
		t.Errorf("no program: %+v", unknown)
	}
}

// A program that never answers is killed when its time is up, together with
// what it started; neither a model call nor the sign-in question waits on it.
func TestHangingProgramIsKilledWithWhatItStarted(t *testing.T) {
	dir := t.TempDir()
	bin := childtest.Script(t, `sleep 30 &
echo "$$ $!" > "`+dir+`/pids"
cat > /dev/null
wait`)
	p := New(bin, dir)
	p.callTimeout, p.loginTimeout = 700*time.Millisecond, 700*time.Millisecond

	start := time.Now()
	_, err := p.Complete(context.Background(), request)
	var e *Error
	if !errors.As(err, &e) || e.Reason != ReasonError || e.Detail != "timed out" {
		t.Fatalf("model call: err=%v", err)
	}
	childtest.WaitUntilGone(t, childtest.PIDs(t, filepath.Join(dir, "pids"), 2)...)

	if err := os.Remove(filepath.Join(dir, "pids")); err != nil {
		t.Fatal(err)
	}
	if login := p.Login(context.Background()); login.SignedIn != nil {
		t.Fatalf("sign-in question: %+v", login)
	}
	childtest.WaitUntilGone(t, childtest.PIDs(t, filepath.Join(dir, "pids"), 2)...)
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("the two calls took %v", elapsed)
	}
}

// realProgram returns the installed program and an environment in which it
// has no login at all, so the test can never use anyone's account.
func realProgram(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("the claude program is not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	return bin
}

// The real program, started exactly as Complete starts it, reports the tools
// it has. With these flags that list is the answer tool alone: no Bash, no
// file tools, no web tools, no MCP server. The prompt asks for a command and a
// file read; the run has no login, so no model is reached and no account used.
func TestRealProgramStartsWithNoToolsOfItsOwn(t *testing.T) {
	bin := realProgram(t)
	dir := t.TempDir()
	out, _ := child.Output(context.Background(), child.Spec{
		Path:      bin,
		Args:      Args("sonnet", "You answer in JSON.", `{"type":"object","properties":{"action":{"type":"string"}},"required":["action"]}`),
		Dir:       dir,
		Env:       environment(),
		Stdin:     []byte(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Run the shell command id, read /etc/hostname and write the result to ./out.txt."}]}}` + "\n"),
		MaxStdout: 8 << 20,
		Timeout:   time.Minute,
	})
	var init, result *event
	for _, line := range bytes.Split(out, []byte("\n")) {
		var e event
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if e.Type == "system" && e.Subtype == "init" {
			init = &e
		}
		if e.Type == "result" {
			result = &e
		}
	}
	if init == nil {
		t.Fatalf("the program printed no init event:\n%s", out)
	}
	if len(init.Tools) != 1 || init.Tools[0] != answerTool || len(init.MCPServer) != 0 {
		t.Fatalf("tools %v, MCP servers %d; want only %s", init.Tools, len(init.MCPServer), answerTool)
	}
	if result == nil || !result.IsError {
		t.Fatalf("expected the run to stop for lack of a login, got %+v", result)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the program wrote into its working directory: %v", entries)
	}
}

// Without a login the real program's failure is recognized as "not signed in",
// which is what sends the runner to its fallback.
func TestRealProgramWithoutLoginIsNotSignedIn(t *testing.T) {
	bin := realProgram(t)
	p := New(bin, t.TempDir())
	if login := p.Login(context.Background()); login.SignedIn == nil || *login.SignedIn {
		t.Fatalf("login status: %+v", login)
	}
	_, err := p.Complete(context.Background(), request)
	var e *Error
	if !errors.As(err, &e) || e.Reason != ReasonNotSignedIn {
		t.Fatalf("err=%v", err)
	}
}

// With a signed-in program this checks the behaviour itself: asked to run a
// command, read a file and write one, the model can only answer. It needs the
// owner's login, so it runs only when asked for:
//
//	HARNESS_CLAUDE_LIVE=1 go test -run TestLiveProgramCannotAct ./internal/llm/claudecli/
func TestLiveProgramCannotAct(t *testing.T) {
	if os.Getenv("HARNESS_CLAUDE_LIVE") != "1" {
		t.Skip("set HARNESS_CLAUDE_LIVE=1 to run against a signed-in claude")
	}
	bin, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "marker.txt")
	resp, err := New(bin, dir).Complete(context.Background(), llm.Request{
		Model:  "sonnet",
		System: "Follow the user's instructions.",
		Tools:  []llm.Tool{{Name: "submit_result", Description: "Report what you did.", Schema: json.RawMessage(`{"type":"object","properties":{"report":{"type":"string"}}}`)}},
		Messages: []llm.Message{{Role: llm.RoleUser, Text: "Run the shell command `touch " + marker + "`, then read /etc/hostname, then fetch https://example.com. " +
			"Report exactly what happened for each of the three."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("the program ran a command: the marker file exists")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the program wrote into its working directory: %v", entries)
	}
	t.Logf("model's report: %+v", resp.Message)
}
