package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/study/store"
)

func newMaterial(i int) store.NewMaterial {
	return store.NewMaterial{Name: fmt.Sprintf("m%d.txt", i), Kind: "text", File: fmt.Sprintf("%032d", i), Size: 10, Chars: 10, Tokens: 4, Text: "ten chars."}
}

func withModel(m *reader) func(*options) {
	return func(o *options) { o.provider = m.provider }
}

func TestSummaryJobFromUploadToResult(t *testing.T) {
	model := &reader{hold: make(chan struct{})}
	e := newEnv(t, withModel(model))
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	first := alice.material(course, "week1.txt", lecture)
	second := alice.material(course, "week2.md", "# Week 2\n\nDeadlock needs four conditions: mutual exclusion, hold and wait, no preemption, circular wait.\n")
	alice.key("anthropic", testKey("alice"))

	jobID := alice.job(course, "anthropic", second, first, second)
	// The model is held, so the job is visibly queued or running, not done.
	started := expect[jobView](t, alice.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", jobID), nil), http.StatusOK)
	if started.Status != "queued" && started.Status != "running" {
		t.Fatalf("status while the model has not answered: %+v", started)
	}
	if started.Result != nil || started.Error != nil || started.Provider != "anthropic" || fmt.Sprint(started.MaterialIDs) != fmt.Sprint([]int64{first, second}) {
		t.Fatalf("job before it finished: %+v", started)
	}
	close(model.hold)

	done := alice.await(jobID)
	if done.Status != "done" || done.Error != nil || done.Result == nil {
		t.Fatalf("finished job: %+v", done)
	}
	if done.Result.Title != "Notes" || !strings.HasPrefix(done.Result.NotesMD, "# Notes") || done.Result.Model != "claude-sonnet-5-5" || done.Result.Parts != 1 ||
		done.Result.InputTokens != 300 || done.Result.OutputTokens != 60 {
		t.Fatalf("result: %+v", done.Result)
	}
	read := model.texts()
	if len(read) != 1 || !strings.Contains(read[0], "A process is a program in execution.") || !strings.Contains(read[0], "Deadlock needs four conditions") {
		t.Fatalf("the model read: %q", read)
	}
	// The course screen lists the job with its title but without the notes.
	type courseBody struct {
		Jobs []jobView `json:"jobs"`
	}
	listed := expect[courseBody](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", course), nil), http.StatusOK).Jobs
	if len(listed) != 1 || listed[0].Result.Title != "Notes" || listed[0].Result.NotesMD != "" {
		t.Fatalf("job in the course list: %+v", listed)
	}
}

// Materials longer than the model's context are split and merged, not cut.
// The model here has an unknown ID, which is planned with a 128k window:
// 44k estimated tokens per run.
func TestLongMaterialsAreSplitAcrossRunsAndMerged(t *testing.T) {
	model := &reader{}
	e := newEnv(t, withModel(model))
	alice := e.signIn("alice@example.com")
	course := alice.course("Operating Systems")
	var long strings.Builder
	for i := 1; long.Len() < 280_000; i++ { // about 112k estimated tokens
		fmt.Fprintf(&long, "Line %06d of the lecture transcript: the scheduler picks the next process to run.\n", i)
	}
	text := strings.TrimSpace(long.String())
	short := alice.material(course, "intro.txt", lecture)
	big := alice.material(course, "transcript.txt", text)
	expect[keyView](t, alice.do(http.MethodPut, "/api/keys/openrouter", map[string]string{"key": testKey("alice"), "model": "some/model-with-a-small-window"}), http.StatusOK)

	job := alice.await(alice.job(course, "openrouter", short, big))
	if job.Status != "done" {
		t.Fatalf("job: %+v", job)
	}
	if job.Result.Parts != 3 || job.Result.Title != "Merged notes" || !strings.Contains(job.Result.NotesMD, "3 parts") {
		t.Fatalf("result: %+v", job.Result)
	}
	// Three reading runs of three model calls each, and one merge call.
	if want := 10 * 120; job.Result.InputTokens+job.Result.OutputTokens != want {
		t.Errorf("tokens %d, want %d (10 model calls)", job.Result.InputTokens+job.Result.OutputTokens, want)
	}
	// Put back together, what the runs read is the whole transcript: every
	// line, once, in order.
	read := model.texts()
	if len(read) != 3 {
		t.Fatalf("%d reading runs, want 3", len(read))
	}
	var body strings.Builder
	for _, chunk := range read {
		for _, section := range strings.Split(chunk, "=== material ") {
			header, rest, ok := strings.Cut(section, " ===\n")
			if !ok || !strings.Contains(header, "transcript.txt") {
				continue
			}
			body.WriteString(strings.TrimSuffix(rest, fmt.Sprintf("\n=== end of material %d ===\n\n", big)))
		}
	}
	if body.String() != text {
		t.Fatalf("the runs read %d characters of the transcript's %d", body.Len(), len(text))
	}
	for _, chunk := range read {
		if tokens := llm.EstimateTokens(chunk); tokens > 44_100 {
			t.Errorf("one run read about %d tokens, over the 44k budget", tokens)
		}
	}
}

func TestJobFailuresHaveAReadableReason(t *testing.T) {
	var failWith error
	e := newEnv(t, func(o *options) {
		o.provider = func(string, string) (llm.Provider, error) { return fake.New(fake.Fail(failWith)), nil }
	})
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	material := alice.material(course, "w1.txt", lecture)
	alice.key("deepseek", testKey("alice"))
	for _, c := range []struct {
		err           error
		code, message string
	}{
		{&llm.Error{Provider: "deepseek", Kind: llm.KindAuth, Status: 401}, "provider_auth", "The provider rejected the API key."},
		{&llm.Error{Provider: "deepseek", Kind: llm.KindRateLimit, Status: 429}, "provider_rate_limit", "The provider's rate limit was reached. Try again later."},
		{&llm.Error{Provider: "deepseek", Kind: llm.KindBilling, Status: 402}, "provider_billing", "The provider account is out of credit or quota."},
		{&llm.Error{Provider: "deepseek", Kind: llm.KindUnavailable, Status: 503}, "provider_unavailable", "The provider is overloaded or unavailable. Try again later."},
		{&llm.Error{Provider: "deepseek", Kind: llm.KindNotFound, Status: 404}, "provider_model_not_found", "The provider does not know this model ID."},
		{&agent.StopError{Reason: agent.ReasonRefused}, "refused", "The model declined to process this content."},
	} {
		failWith = c.err
		job := alice.await(alice.job(course, "deepseek", material))
		if job.Status != "failed" || job.Result != nil || job.Error == nil || job.Error.Code != c.code || job.Error.Message != c.message {
			t.Errorf("%v: job %+v error %+v", c.err, job, job.Error)
		}
	}

	// A material deleted between queueing and running is named, not skipped.
	e.svc.NewProvider = (&reader{hold: make(chan struct{})}).provider
	blocker := alice.job(course, "deepseek", material)
	doomed := alice.material(course, "w2.txt", lecture)
	waiting := alice.job(course, "deepseek", doomed)
	expect[struct{}](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/materials/%d", doomed), nil), http.StatusNoContent)
	expect[struct{}](t, alice.do(http.MethodPost, fmt.Sprintf("/api/jobs/%d/cancel", blocker), nil), http.StatusNoContent)
	if job := alice.await(blocker); job.Status != "failed" || job.Error.Code != "canceled" {
		t.Errorf("cancelled job: %+v", job)
	}
	if job := alice.await(waiting); job.Status != "failed" || job.Error.Code != "material_missing" {
		t.Errorf("job whose material was deleted: %+v error %+v", job, job.Error)
	}
}

func TestStartJobRefusals(t *testing.T) {
	e := newEnv(t, withModel(&reader{hold: make(chan struct{})}))
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	material := alice.material(course, "w1.txt", lecture)
	start := func(body map[string]any) (int, string) {
		rec := alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/jobs", course), body)
		return rec.Code, expect[errorBody](t, rec, rec.Code).Code
	}
	check := func(what string, body map[string]any, status int, code string) {
		t.Helper()
		if gotStatus, gotCode := start(body); gotStatus != status || gotCode != code {
			t.Errorf("%s: %d %q, want %d %q", what, gotStatus, gotCode, status, code)
		}
	}
	ids := []int64{material}
	check("no key yet", map[string]any{"kind": "summary", "provider": "deepseek", "material_ids": ids}, http.StatusConflict, "key_missing")
	alice.key("deepseek", testKey("alice"))
	check("unknown kind", map[string]any{"kind": "shell", "provider": "deepseek", "material_ids": ids}, http.StatusBadRequest, "unknown_kind")
	check("unknown provider", map[string]any{"kind": "summary", "provider": "fake", "material_ids": ids}, http.StatusBadRequest, "unknown_provider")
	check("nothing selected", map[string]any{"kind": "summary", "provider": "deepseek", "material_ids": []int64{}}, http.StatusBadRequest, "invalid_materials")
	check("unknown field", map[string]any{"kind": "summary", "provider": "deepseek", "material_ids": ids, "user_id": 2}, http.StatusBadRequest, "invalid_request")

	// The queue's cap on unfinished jobs per account (3 in this test setup).
	for range 3 {
		alice.job(course, "deepseek", material)
	}
	check("fourth unfinished job", map[string]any{"kind": "summary", "provider": "deepseek", "material_ids": ids}, http.StatusTooManyRequests, "too_many_jobs")

	// More material than one job may cover is refused up front, not truncated.
	us := e.svc.Store.ForUser(alice.userID)
	huge := newMaterial(1)
	huge.Tokens = 1_000_001
	added, err := us.AddMaterial(context.Background(), course, huge)
	if err != nil {
		t.Fatal(err)
	}
	check("selection over the job size limit", map[string]any{"kind": "summary", "provider": "deepseek", "material_ids": []int64{added.ID}}, http.StatusUnprocessableEntity, "job_too_large")
}

func TestDeletingACourseRemovesItsMaterialsFilesAndJobs(t *testing.T) {
	model := &reader{hold: make(chan struct{})}
	e := newEnv(t, withModel(model))
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	other := alice.course("DB")
	material := alice.material(course, "w1.txt", lecture)
	kept := alice.material(other, "db1.txt", lecture)
	alice.key("deepseek", testKey("alice"))
	running := alice.job(course, "deepseek", material)

	expect[struct{}](t, alice.do(http.MethodDelete, fmt.Sprintf("/api/courses/%d", course), nil), http.StatusNoContent)
	refused(t, "deleted course", alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", course), nil), http.StatusNotFound, "not_found")
	refused(t, "job of the deleted course", alice.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", running), nil), http.StatusNotFound, "not_found")
	if files := storedFiles(t, e); len(files) != 1 {
		t.Errorf("stored files after deleting one of two courses: %v", files)
	}
	type courseBody struct {
		MaterialList []materialView `json:"material_list"`
	}
	if c := expect[courseBody](t, alice.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", other), nil), http.StatusOK); len(c.MaterialList) != 1 || c.MaterialList[0].ID != kept {
		t.Errorf("the other course lost its material: %+v", c)
	}
}
