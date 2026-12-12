package localcli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// job is one headless run as the CLI's arguments need it.
type job struct {
	model      string // "" for the CLI's own choice
	dir        string // the work folder, the CLI's working directory
	schema     []byte // JSON Schema of the answer; nil for free text
	schemaFile string // the same in a file of the work folder
	images     []string
	batch      bool // the program is a .cmd or .bat file
}

// installDirs names folders as an environment variable (HOME is the user's
// home folder) and a path under it.
func installDirs(vars ...string) func(string) []string {
	return func(home string) []string {
		var dirs []string
		for _, v := range vars {
			base, rest, _ := strings.Cut(v, "/")
			root := os.Getenv(base)
			if base == "HOME" {
				root = home
			}
			if root != "" {
				dirs = append(dirs, filepath.Join(root, filepath.FromSlash(rest)))
			}
		}
		return dirs
	}
}

// Claude Code (code.claude.com/docs/en/cli-reference, headless).
//   - Status: `claude auth status` prints JSON and exits 0 when signed in, 1 when not.
//   - Sign-in: `claude auth login`, Anthropic's own flow in the browser.
//   - Run: print mode with the prompt on standard input. Only the Read tool
//     exists (--tools); dontAsk denies every call that would need approval,
//     which leaves reads inside the working directory; no MCP servers
//     (--strict-mcp-config, mcp__*); no user or local settings, so no hooks
//     or allow rules of the user's widen it; nothing is saved as a session.
//   - Output: CLAUDE_CODE_MAX_OUTPUT_TOKENS (env-vars reference) raises the
//     limit of one answer from Claude Code's default; it lowers a value above
//     the model's own limit to that limit. Codex and Antigravity have no such
//     setting: they ask for the model's own limit.
var claude = &cli{
	name: Claude, label: "Claude Code (이 PC)", program: "claude",
	dirs:   installDirs("HOME/.local/bin", "APPDATA/npm"),
	window: 200_000,

	statusArgs: []string{"auth", "status"},
	readStatus: func(exit int, out []byte) Login {
		if exit == 1 {
			return Login{State: "signed_out"}
		}
		if exit != 0 {
			return Login{State: "unknown"}
		}
		switch jsonField(out, "authMethod") {
		case "claude.ai", "oauth_token":
			return Login{State: "signed_in", Method: "subscription"}
		case "api_key", "api_key_helper":
			return Login{State: "signed_in", Method: "api_key"}
		case "none":
			return Login{State: "signed_out"}
		case "":
			return Login{State: "signed_in"}
		}
		return Login{State: "signed_in", Method: "other"}
	},
	loginArgs: []string{"auth", "login"},

	args: func(j job) []string {
		args := []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
			"--tools", "Read", "--permission-mode", "dontAsk", "--strict-mcp-config", "--setting-sources", "project",
			"--no-session-persistence", "--disable-slash-commands", "--max-turns", "60"}
		if j.model != "" {
			args = append(args, "--model", j.model)
		}
		// cmd.exe would read the JSON's quotes again: through an npm launcher
		// the schema is only in the prompt.
		if j.schema != nil && !j.batch {
			args = append(args, "--json-schema", string(j.schema))
		}
		return append(args, "--disallowedTools", "mcp__*")
	},
	env:   []string{"CLAUDE_CODE_MAX_OUTPUT_TOKENS=128000"},
	stdin: func(prompt string) []byte { return []byte(prompt) },
	event: func(line []byte, o *outcome) {
		var e struct {
			Type  string `json:"type"`
			Error string `json:"error"`
			Event struct {
				Type  string `json:"type"`
				Delta struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"delta"`
			} `json:"event"`
			Subtype    string          `json:"subtype"`
			IsError    bool            `json:"is_error"`
			Result     string          `json:"result"`
			Errors     []string        `json:"errors"`
			Structured json.RawMessage `json:"structured_output"`
			Usage      struct {
				Input       int `json:"input_tokens"`
				CacheRead   int `json:"cache_read_input_tokens"`
				CacheCreate int `json:"cache_creation_input_tokens"`
				Output      int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(line, &e) != nil {
			return
		}
		switch e.Type {
		case "stream_event":
			if e.Event.Type == "content_block_delta" && e.Event.Delta.Type == "text_delta" {
				o.text(e.Event.Delta.Text)
			}
		case "assistant":
			// The SDK's own reason for a failed turn.
			switch e.Error {
			case "authentication_failed":
				o.hint = codeLogin
			case "billing_error", "rate_limit":
				o.hint = codeLimit
			case "max_output_tokens":
				o.hint = codeOutput
			}
		case "result":
			o.finished = true
			o.answer = e.Result
			o.structured = present(e.Structured)
			o.usage.InputTokens += e.Usage.Input + e.Usage.CacheRead + e.Usage.CacheCreate
			o.usage.OutputTokens += e.Usage.Output
			if e.IsError || e.Subtype != "success" {
				o.fail(e.Result + " " + strings.Join(e.Errors, " "))
			}
		}
	},
}

// Codex CLI (developers.openai.com/codex/noninteractive, cli/reference,
// config-reference).
//   - Status: `codex login status` exits 0 when credentials are present.
//   - Sign-in: `codex login`, OpenAI's own ChatGPT flow in the browser.
//   - Run: `codex exec` with the prompt on standard input and the pictures
//     attached with --image. Command execution (features.shell_tool), the
//     picture viewer for local files, web search and the user's config file
//     (with its MCP servers) are off, in a read-only sandbox; nothing is
//     saved as a session (--ephemeral). The final message goes to a file.
var codex = &cli{
	name: Codex, label: "Codex CLI (이 PC)", program: "codex",
	dirs:   installDirs("APPDATA/npm", "HOME/.local/bin"),
	window: 400_000,

	statusArgs: []string{"login", "status"},
	readStatus: func(exit int, out []byte) Login {
		switch exit {
		case 0:
			text := strings.ToLower(string(out))
			switch {
			case strings.Contains(text, "chatgpt"):
				return Login{State: "signed_in", Method: "subscription"}
			case strings.Contains(text, "api key"):
				return Login{State: "signed_in", Method: "api_key"}
			}
			return Login{State: "signed_in"}
		case 1:
			return Login{State: "signed_out"}
		}
		return Login{State: "unknown"}
	},
	loginArgs: []string{"login"},

	args: func(j job) []string {
		args := []string{"exec", "--json", "--skip-git-repo-check", "--ephemeral", "--ignore-user-config",
			"--sandbox", "read-only",
			"-c", "approval_policy=never", "-c", "features.shell_tool=false", "-c", "features.view_image=false",
			"-c", "web_search=disabled",
			"--output-last-message", filepath.Join(j.dir, "answer.txt")}
		if j.schemaFile != "" {
			args = append(args, "--output-schema", j.schemaFile)
		}
		if j.model != "" {
			args = append(args, "--model", j.model)
		}
		for _, img := range j.images {
			args = append(args, "--image", img)
		}
		// -C ends the list of pictures; "-" reads the prompt from standard input.
		return append(args, "--cd", j.dir, "-")
	},
	answerFile: "answer.txt",
	stdin:      func(prompt string) []byte { return []byte(prompt) },
	event: func(line []byte, o *outcome) {
		var e struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Usage struct {
				Input     int `json:"input_tokens"`
				Output    int `json:"output_tokens"`
				Reasoning int `json:"reasoning_output_tokens"`
			} `json:"usage"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(line, &e) != nil {
			return
		}
		switch e.Type {
		case "item.completed":
			if e.Item.Type == "agent_message" {
				o.answer = e.Item.Text
				o.text(e.Item.Text)
			}
		case "turn.completed":
			o.finished = true
			o.usage.InputTokens += e.Usage.Input
			o.usage.OutputTokens += e.Usage.Output + e.Usage.Reasoning
		case "turn.failed":
			o.fail(e.Error.Message)
		case "error":
			// Also sent for a retry that may still succeed; it counts only if
			// the turn does not complete.
			o.notes = append(o.notes, e.Message)
		}
	},
}

// Antigravity CLI (antigravity.google/docs/cli/headless, cli/reference,
// permissions; terms section 6 allows running the unmodified CLI headless).
//   - Status: `agy usage --json` (v1.5.22+) needs a signed-in account; a run
//     that is not signed in ends with "authentication required".
//   - Sign-in: `agy`, whose first screen is Google's own sign-in.
//   - Run: one prompt as a stream-json message on standard input. In
//     accept-edits mode commands, web pages and MCP tools ask for approval,
//     which headless mode turns into a refusal; files outside the working
//     directory ask too. --sandbox contains any command a user rule allows.
var antigravity = &cli{
	name: Antigravity, label: "Antigravity CLI (이 PC)", program: "agy",
	dirs:   installDirs("LOCALAPPDATA/agy/bin", "HOME/.local/bin"),
	window: 1_000_000,

	statusArgs: []string{"usage", "--json"},
	readStatus: func(exit int, out []byte) Login {
		if exit == 0 {
			return Login{State: "signed_in"}
		}
		if strings.Contains(strings.ToLower(string(out)), "auth") {
			return Login{State: "signed_out"}
		}
		return Login{State: "unknown"}
	},
	loginArgs: nil,

	args: func(j job) []string {
		args := []string{"--input-format", "stream-json", "--output-format", "stream-json",
			"--mode", "accept-edits", "--sandbox", "--disable-slash-commands"}
		if j.schemaFile != "" {
			args = append(args, "--json-schema", j.schemaFile)
		}
		if j.model != "" {
			args = append(args, "--model", j.model)
		}
		return args
	},
	stdin: func(prompt string) []byte {
		line, _ := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": prompt}})
		return append(line, '\n')
	},
	event: func(line []byte, o *outcome) {
		var e struct {
			Event string `json:"event"`
			Step  struct {
				Type  string `json:"step_type"`
				Delta string `json:"text_delta"`
			} `json:"step_update"`
			Result struct {
				Status     string          `json:"status"`
				Response   string          `json:"response"`
				Error      string          `json:"error"`
				Structured json.RawMessage `json:"structured_output"`
				Usage      struct {
					Input    int `json:"input_tokens"`
					Output   int `json:"output_tokens"`
					Thinking int `json:"thinking_tokens"`
				} `json:"usage"`
			} `json:"result"`
		}
		if json.Unmarshal(line, &e) != nil {
			return
		}
		switch e.Event {
		case "step_update":
			if e.Step.Type == "agent_response" {
				o.text(e.Step.Delta)
			}
		case "result":
			r := e.Result
			o.finished = true
			o.answer = r.Response
			o.structured = present(r.Structured)
			// The counters of a result cover the whole session, which is this
			// one turn.
			o.usage.InputTokens = r.Usage.Input
			o.usage.OutputTokens = r.Usage.Output + r.Usage.Thinking
			if r.Status != "SUCCESS" {
				o.fail(r.Status + " " + r.Error)
			}
		}
	},
}

// present returns raw unless it is absent or JSON null.
func present(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	return raw
}
