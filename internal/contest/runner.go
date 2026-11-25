package contest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/llm/claudecli"
	"harness/internal/llm/providers"
	"harness/internal/safefetch"
)

// Bounds of one invocation.
const (
	// maxFailures is how often one request of the owner is tried before the
	// runner leaves it alone. Asking again on the dashboard starts over.
	maxFailures    = 3
	contestTimeout = 20 * time.Minute
	// heartbeat is how often the state is reported again while a contest is in
	// work. The dashboard asks for a report at least every 10 minutes.
	heartbeat = 5 * time.Minute
)

// Backend is a model the runner can write a brief with.
type Backend struct {
	Name     string // as reported to the dashboard: "claude-code", "deploy"
	Model    string // the model asked for
	Provider llm.Provider
	// Images: the backend reads pictures.
	Images bool
	// UsedModel, when set, returns the model the provider says it ran on.
	UsedModel func() string
}

// NewBackend builds a backend on the provider called name, from the fixed list
// in internal/llm/providers. model "" is the provider's default. Pictures go
// to the backend when the provider's model reads them. client nil is the
// hardened default; tests pass one that points at a local server.
func NewBackend(name, apiKey, model string, client *http.Client) (*Backend, error) {
	info, ok := providers.Lookup(name)
	if !ok {
		return nil, fmt.Errorf("%q is not an allowed provider", name)
	}
	if model == "" {
		model = info.DefaultModel
	}
	provider, err := providers.New(info.Name, apiKey, client)
	if err != nil {
		return nil, err
	}
	return &Backend{Name: info.Name, Model: model, Provider: provider, Images: info.ReadsImages(model)}, nil
}

// Runner does one pass over the waiting list per call of Run.
type Runner struct {
	Dashboard *Client
	Primary   Backend
	// Fallback is used when Primary fails. Nil when there is none.
	Fallback *Backend
	// Login asks the Claude CLI for its sign-in state. Nil when the primary
	// backend is not the CLI.
	Login func(ctx context.Context) claudecli.Login
	// StatePath is the file that carries the runner's memory between runs.
	StatePath string
	// NewFetcher returns the guarded fetcher for one contest.
	NewFetcher func() *safefetch.Fetcher
	// MaxContests bounds how many contests one call handles.
	MaxContests int
	Now         func() time.Time
	// Heartbeat replaces the interval of repeated reports; zero is the default.
	Heartbeat time.Duration

	// reporting orders the reports: they go out one at a time, so an older one
	// never lands on the dashboard after a newer one. last is the newest.
	reporting sync.Mutex
	last      *Status
}

// FetchOptions are the fetcher settings of one contest; deny lists host names
// of the operator's own services.
func FetchOptions(deny []string) safefetch.Options {
	return safefetch.Options{MaxFetches: maxFetches, Timeout: fetchTimeout, DenyHosts: deny}
}

// Run handles the waiting list once and reports the state before, between and
// after. It returns an error only for what stops the runner as a whole: the
// dashboard refusing it or being unreachable, or its state file.
func (r *Runner) Run(ctx context.Context) error {
	st, err := loadState(r.StatePath)
	if err != nil {
		return err
	}
	var login claudecli.Login
	if r.Login != nil {
		login = r.Login(ctx)
	}
	// What the CLI says about its login is known without a model call.
	switch {
	case login.SignedIn != nil && !*login.SignedIn:
		r.primaryFailed(st, &claudecli.Error{Reason: claudecli.ReasonNotSignedIn})
	case login.SignedIn != nil && st.PrimaryDown == claudecli.ReasonNotSignedIn:
		st.PrimaryDown, st.Broken, st.LastError = "", false, ""
	}

	pending, err := r.Dashboard.Pending(ctx)
	if err != nil {
		return err
	}
	var todo []Contest
	waiting := map[string]bool{}
	for _, c := range pending {
		waiting[c.ID] = true
		if a := st.Attempts[c.ID]; a.RequestedAt == c.RequestedAt && a.Failures >= maxFailures {
			continue
		}
		if len(todo) < r.MaxContests {
			todo = append(todo, c)
		}
	}
	for id := range st.Attempts {
		if !waiting[id] {
			delete(st.Attempts, id)
		}
	}

	for _, c := range todo {
		if err := r.report(ctx, st, login, &c.ID); err != nil {
			return err
		}
		runCtx, cancel := context.WithTimeout(ctx, contestTimeout)
		stopBeat := r.beat(runCtx)
		run, countsAgainstContest, stop := r.one(runCtx, st, login, c)
		stopBeat()
		cancel()
		at := r.Now().UnixMilli()
		if st.LastRun != nil && at <= st.LastRun.At {
			at = st.LastRun.At + 1 // the dashboard tells runs apart by this
		}
		run.At, run.ContestID = at, &c.ID
		st.LastRun = &run
		if run.Result == "failed" && countsAgainstContest {
			a := st.Attempts[c.ID]
			if a.RequestedAt != c.RequestedAt {
				a = attempt{RequestedAt: c.RequestedAt}
			}
			a.Failures++
			st.Attempts[c.ID] = a
			if a.Failures >= maxFailures {
				st.LastError = fmt.Sprintf("%s (%d번 실패해 이 요청은 더 시도하지 않습니다. 대시보드에서 다시 요청하면 처음부터 시도합니다.)", run.Error, maxFailures)
			}
		}
		log.Printf("contest: %s: %s backend=%s model=%s %s", c.ID, run.Result, run.Backend, run.Model, run.Error)
		if err := st.save(r.StatePath); err != nil {
			return err
		}
		if stop != nil {
			_ = r.report(ctx, st, login, nil)
			return stop
		}
		if ctx.Err() != nil {
			break
		}
	}
	if err := st.save(r.StatePath); err != nil {
		return err
	}
	return r.report(context.WithoutCancel(ctx), st, login, nil)
}

// fallbackActive: the fallback stands in for a primary backend that is down.
func (r *Runner) fallbackActive(st *state) bool {
	return st.PrimaryDown != "" && r.Fallback != nil
}

// current is the backend the next run is expected to write with.
func (r *Runner) current(st *state) Backend {
	if r.fallbackActive(st) {
		return *r.Fallback
	}
	return r.Primary
}

// usedModel is the model name to report for a backend.
func (r *Runner) usedModel(st *state, b Backend) string {
	model := b.Model
	if b.UsedModel != nil {
		if m := b.UsedModel(); m != "" {
			model = m
		} else if b.Name == r.Primary.Name && st.PrimaryModel != "" {
			model = st.PrimaryModel
		}
	}
	return clipRunes(model, 100)
}

// report sends the state to the dashboard. running is the contest in work.
func (r *Runner) report(ctx context.Context, st *state, login claudecli.Login, running *string) error {
	b := r.current(st)
	s := Status{
		Backend:        b.Name,
		Model:          r.usedModel(st, b),
		State:          "idle",
		ContestID:      running,
		FallbackActive: r.fallbackActive(st),
		CLISignedIn:    login.SignedIn,
		LastError:      clipRunes(st.LastError, 2000),
		LastRun:        st.LastRun,
	}
	switch {
	case running != nil:
		s.State = "running"
	case st.Broken:
		s.State = "error"
	}
	if s.FallbackActive {
		reason := st.PrimaryDown
		s.FallbackReason = &reason
	}
	if login.ExpiresAt > 0 {
		s.CLISignInExpiresAt = &login.ExpiresAt
	}
	r.reporting.Lock()
	defer r.reporting.Unlock()
	r.last = &s
	return r.put(ctx, s)
}

func (r *Runner) put(ctx context.Context, s Status) error {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	err := r.Dashboard.PutStatus(ctx, s)
	if errors.Is(err, ErrRejected) {
		// A status the dashboard does not take must not stop the work.
		log.Printf("contest: status report rejected: %v", err)
		return nil
	}
	return err
}

// beat sends the newest report again at every heartbeat, so the dashboard
// keeps hearing from a runner that is busy with one contest for a long time.
// The returned function ends it and returns when nothing is being sent.
func (r *Runner) beat(ctx context.Context) (stop func()) {
	every := r.Heartbeat
	if every <= 0 {
		every = heartbeat
	}
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			r.reporting.Lock()
			if err := r.put(ctx, *r.last); err != nil && ctx.Err() == nil {
				log.Printf("contest: repeated status report failed: %v", err)
			}
			r.reporting.Unlock()
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// primaryFailed records that the primary backend cannot be used and why.
func (r *Runner) primaryFailed(st *state, err error) {
	st.PrimaryDown = claudecli.ReasonError
	var cli *claudecli.Error
	if errors.As(err, &cli) {
		st.PrimaryDown = cli.Reason
	}
	st.LastError = explain(r.Primary.Name, err)
	// Without a fallback nothing can write a brief now.
	st.Broken = r.Fallback == nil
	if r.Fallback != nil {
		st.LastError += " " + r.Fallback.Name + "(으)로 대신 실행합니다."
	}
}

// one writes the brief of one contest. counts says whether a failure is the
// contest's (and counts toward giving it up) rather than a backend's; stop is
// an error that ends the whole run.
func (r *Runner) one(ctx context.Context, st *state, login claudecli.Login, c Contest) (run LastRun, counts bool, stop error) {
	fetcher := r.NewFetcher()
	// The primary backend is tried for every contest, so a lifted limit or a
	// renewed login is noticed without anyone resetting anything.
	used := r.Primary
	run = LastRun{Result: "failed", Backend: used.Name, Model: r.usedModel(st, used)}
	material, err := read(ctx, fetcher, c)
	if err != nil {
		run.Error = fmt.Sprintf("공고 페이지를 읽지 못했습니다(%s).", why(err))
		st.LastError = run.Error
		return run, true, nil
	}
	attempt := func(b Backend) (*agent.Result, error) {
		in := agent.Input{Provider: b.Provider, Model: b.Model, Kind: BriefKind, Toolbox: []agent.Tool{fetchTool(fetcher)}, Task: task(material, b.Images)}
		if b.Images {
			in.Images = material.images
		}
		return agent.Run(ctx, in)
	}

	notes := material.notes
	res, err := attempt(used)
	if used.UsedModel != nil {
		if m := used.UsedModel(); m != "" {
			st.PrimaryModel = clipRunes(m, 100)
		}
	}
	run.Model = r.usedModel(st, used)
	switch {
	case err == nil:
		st.PrimaryDown, st.Broken, st.LastError = "", false, ""
	case ctx.Err() != nil:
		run.Error = explain(used.Name, err)
		st.LastError = run.Error
		return run, true, nil
	default:
		log.Printf("contest: %s: primary backend failed: %v", c.ID, err)
		r.primaryFailed(st, err)
		if r.Fallback == nil {
			run.Error = st.LastError
			return run, false, nil
		}
		used = *r.Fallback
		run.Backend, run.Model = used.Name, r.usedModel(st, used)
		// The backend changed: the dashboard is told now, not at the end.
		if err := r.report(ctx, st, login, &c.ID); err != nil {
			log.Printf("contest: %s: status report failed: %v", c.ID, err)
		}
		if !used.Images && len(material.images) > 0 {
			notes = append(append([]string(nil), notes...), fmt.Sprintf("이 요약은 %s(으)로 만들었습니다. 이 백엔드는 그림을 읽지 못해 공고의 그림 %d개(포스터 등)는 반영되지 않았습니다.", used.Name, len(material.images)))
		}
		res, err = attempt(used)
		if err != nil {
			log.Printf("contest: %s: fallback backend failed: %v", c.ID, err)
			run.Error = st.LastError + " " + explain(used.Name, err)
			st.LastError = run.Error
			// A provider's refusal (key, balance, limit) is not the contest's fault.
			var provider *llm.Error
			st.Broken = errors.As(err, &provider)
			return run, !st.Broken, nil
		}
	}

	b, err := brief(c, res.Value, notes, fetcher.Fetched(), used.Name, run.Model, r.Now().UnixMilli())
	if err == nil {
		err = r.Dashboard.PutBrief(ctx, b)
	}
	switch {
	case err == nil:
		run.Result = "ok"
		return run, false, nil
	case errors.Is(err, ErrUnknownContest):
		run.Error = "대시보드가 이 공모전을 알지 못합니다(요청이 취소되었을 수 있습니다)."
	case errors.Is(err, ErrConfig), errors.Is(err, ErrUnavailable):
		run.Error = "brief를 만들었지만 대시보드에 저장하지 못했습니다."
		st.LastError = run.Error
		return run, false, err
	default:
		log.Printf("contest: %s: brief not stored: %v", c.ID, err)
		run.Error = "대시보드가 brief를 받아들이지 않았습니다."
	}
	st.LastError = run.Error
	return run, true, nil
}

// explain says in Korean why a backend's run failed. The sentences are fixed
// text chosen here; nothing a backend printed is passed on except the time a
// usage limit resets.
func explain(backend string, err error) string {
	var cli *claudecli.Error
	var provider *llm.Error
	var stopped *agent.StopError
	switch {
	case errors.As(err, &cli):
		switch cli.Reason {
		case claudecli.ReasonLimit:
			if cli.Resets != "" {
				return fmt.Sprintf("Claude 사용량 한도에 도달했습니다(재설정: %s).", cli.Resets)
			}
			return "Claude 사용량 한도에 도달했습니다."
		case claudecli.ReasonNotSignedIn:
			return "Claude Code CLI가 로그인되어 있지 않거나 로그인이 만료되었습니다. 러너 사용자로 claude에 로그인해야 합니다."
		}
		return fmt.Sprintf("Claude Code CLI 실행에 실패했습니다(%s).", cli.Detail)
	case errors.Is(err, context.DeadlineExceeded):
		return backend + ": 시간이 너무 오래 걸려 중단했습니다."
	case errors.Is(err, context.Canceled):
		return backend + ": 실행이 중단되었습니다."
	case errors.As(err, &stopped):
		return fmt.Sprintf("%s: 모델이 결과를 내지 못했습니다(%s).", backend, stopped.Reason)
	case errors.As(err, &provider):
		switch provider.Kind {
		case llm.KindAuth, llm.KindPermission:
			return backend + ": API 키가 거부되었습니다."
		case llm.KindBilling:
			return backend + ": 계정의 잔액 또는 할당량이 없습니다."
		case llm.KindRateLimit:
			return backend + ": 사용량 제한에 걸렸습니다."
		}
		return fmt.Sprintf("%s: 제공자 오류(%s).", backend, provider.Kind)
	}
	return backend + ": 내부 오류."
}
