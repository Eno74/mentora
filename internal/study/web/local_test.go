package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/llm/providers"
)

// limitReached is how a local CLI reports its plan's usage limit.
type limitReached struct{}

func (limitReached) Error() string { return "the CLI said: You've hit your limit · resets 5pm" }
func (limitReached) Describe() (code, message string) {
	return "cli_limit", "The AI CLI's plan has reached its usage limit."
}

// A local CLI is turned on without a key and then offered like a stored key.
// A summary job hands it each run whole: the task carries what the tools
// would have returned, and no API provider is built.
func TestSummaryJobRunsOnALocalCLI(t *testing.T) {
	var mu sync.Mutex
	var runs []agent.Input
	var asked []string
	var failing atomic.Bool
	delegate := func(provider, model string) agent.Delegate {
		return func(_ context.Context, in agent.Input) (*agent.Result, error) {
			mu.Lock()
			runs, asked = append(runs, in), append(asked, provider+" "+model)
			mu.Unlock()
			if failing.Load() {
				return &agent.Result{Steps: 1}, limitReached{}
			}
			return &agent.Result{Value: json.RawMessage(`{"title":"CLI notes","notes_md":"# From the CLI"}`), Usage: llm.Usage{InputTokens: 7, OutputTokens: 3}, Steps: 1}, nil
		}
	}
	e := newEnv(t, func(o *options) {
		o.local = []providers.Info{providers.LocalInfo("cli-test", "Test CLI", 200_000)}
		o.delegate = delegate
		o.provider = func(string, string) (llm.Provider, error) {
			t.Error("an API provider was built for a local CLI")
			return nil, errors.New("no")
		}
	})
	alice := e.signIn("alice@example.com")

	type configBody struct {
		Providers []struct {
			Name  string `json:"name"`
			Local bool   `json:"local"`
		} `json:"providers"`
	}
	config := expect[configBody](t, alice.do(http.MethodGet, "/api/config", nil), http.StatusOK)
	if last := config.Providers[len(config.Providers)-1]; last.Name != "cli-test" || !last.Local || config.Providers[0].Local {
		t.Fatalf("providers: %+v", config.Providers)
	}
	on := expect[keyView](t, alice.do(http.MethodPut, "/api/keys/cli-test", map[string]string{"key": ""}), http.StatusOK)
	if on.Provider != "cli-test" || on.Model != providers.LocalDefaultModel || on.Last4 != "" {
		t.Fatalf("turned on: %+v", on)
	}

	course := alice.course("Operating Systems")
	material := alice.material(course, "week1.txt", lecture)
	done := alice.await(alice.job(course, "cli-test", material))
	if done.Status != "done" || done.Result == nil || done.Result.Title != "CLI notes" || done.Result.NotesMD != "# From the CLI" ||
		done.Result.Model != providers.LocalDefaultModel || done.Result.InputTokens != 7 || done.Result.OutputTokens != 3 {
		t.Fatalf("job: %+v %+v", done, done.Result)
	}
	mu.Lock()
	run, who := runs[0], asked[0]
	mu.Unlock()
	if who != "cli-test default" || run.Provider != nil || run.Toolbox != nil || run.Kind.Name != "summary" {
		t.Fatalf("run %s: %+v", who, run)
	}
	for _, want := range []string{"Output of list_materials:", `"name":"week1.txt"`, "Output of read_materials:", "A process is a program in execution."} {
		if !strings.Contains(run.Task, want) {
			t.Errorf("the task lacks %q:\n%s", want, run.Task)
		}
	}

	// The CLI's own reason for a failure reaches the job, and nothing it said.
	failing.Store(true)
	failed := alice.await(alice.job(course, "cli-test", material))
	if failed.Status != "failed" || failed.Error == nil || failed.Error.Code != "cli_limit" || strings.Contains(failed.Error.Message, "resets") {
		t.Fatalf("failed job: %+v %+v", failed, failed.Error)
	}

	// Turned off, it is no longer offered.
	if rec := alice.do(http.MethodDelete, "/api/keys/cli-test", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("turn off: %d %s", rec.Code, rec.Body)
	}
	refused(t, "job on a CLI that is off", alice.do(http.MethodPost, "/api/courses/"+itoa(course)+"/jobs",
		map[string]any{"kind": "summary", "provider": "cli-test", "material_ids": []int64{material}}), http.StatusConflict, "key_missing")
}
