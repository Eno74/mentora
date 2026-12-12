package study

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"harness/internal/agent"
	"harness/internal/lms"
	"harness/internal/queue"
	"harness/internal/secretbox"
	"harness/internal/study/store"
)

// School LMS sync. The student connects the school's LMS (e-Class and other
// ILOS sites, Canvas, or another LMS read by a learned recipe) by typing the
// school account into Mentora; the server signs in once and keeps only the
// session the LMS gave. The account is kept only when the student asks the
// server to sign in again by itself when that session ends.
//
// Both are sealed under a data key of the connection, which is sealed under
// the master key (Service.Box); every seal is bound to the user and to what
// it holds, so a sealed value copied to another row or column does not open.
// Disconnecting deletes the row. Neither is ever logged, returned or given
// to a model.
//
// The LMS is read in queue jobs of the user (subject "lms"): a scan lists the
// courses and their files, a sync takes what is new of the chosen courses,
// a learning run lets the student's model write a recipe. RunLMSSchedule
// queues a sync of every connection whose interval has passed. Every request
// goes through an lms.Client: GET only (an adapter's named list requests
// aside), only to the LMS's host, only to a public address, spaced per
// client and per school.

// LMSConfig is how the server reaches LMSs.
type LMSConfig struct {
	// Client are the options of every LMS client. Transport nil is
	// lms.PublicTransport; Limiter spaces requests per school.
	Client lms.Options
	// AllowPrivate lets an LMS be at an http address of a private network
	// (tests and the dev build); otherwise it must be https on a public one.
	AllowPrivate bool
}

// Limits of the LMS sync.
const (
	lmsSubject      = "lms"
	LMSScan         = "lms_scan"
	LMSSync         = "lms_sync"
	LMSLearn        = "lms_learn"
	lmsMinInterval  = 1
	lmsMaxInterval  = 24 * 7
	lmsDefaultHours = 6
	// lmsFilesPerSync bounds the downloads of one sync; the rest come next time.
	lmsFilesPerSync = 100
	// Sign-ins per lmsLoginWindow: of one Mentora user, of one school
	// account (whoever types it), and to one school over all users, so the
	// server cannot be used to guess passwords at a school.
	lmsLoginsPerUser    = 5
	lmsLoginsPerAccount = 5
	lmsLoginsPerSchool  = 60
	lmsLoginWindow      = 15 * time.Minute
	lmsTick             = 10 * time.Minute
)

// lmsLogins counts recent sign-ins by key. It is in memory: a restart
// forgets the counts.
type lmsLogins struct {
	mu sync.Mutex
	at map[string][]time.Time
}

// allow records a sign-in under every key when each is under its limit,
// and says whether it did.
func (l *lmsLogins) allow(now time.Time, limits map[string]int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.at == nil {
		l.at = map[string][]time.Time{}
	}
	ok := true
	for key, limit := range limits {
		recent := l.at[key][:0]
		for _, t := range l.at[key] {
			if now.Sub(t) < lmsLoginWindow {
				recent = append(recent, t)
			}
		}
		if len(recent) == 0 {
			delete(l.at, key)
		} else {
			l.at[key] = recent
		}
		if len(recent) >= limit {
			ok = false
		}
	}
	if ok {
		for key := range limits {
			l.at[key] = append(l.at[key], now)
		}
	}
	return ok
}

// chargeLogin checks the account was given and counts a sign-in with it,
// before anything is sent to the school.
func (s *Service) chargeLogin(us *store.UserStore, base string, acc *lms.Account) error {
	acc.User = strings.TrimSpace(acc.User)
	if acc.User == "" || acc.Password == "" || len(acc.User) > 200 || len(acc.Password) > 500 {
		return problem(http.StatusBadRequest, "lms_account_missing", "Enter the school account and its password.")
	}
	u, _ := lms.ParseBase(base)
	host := strings.ToLower(u.Hostname())
	if !s.lmsLogins.allow(time.Now(), map[string]int{
		"user:" + strconv.FormatInt(us.UserID(), 10):        lmsLoginsPerUser,
		"account:" + host + "|" + strings.ToLower(acc.User): lmsLoginsPerAccount,
		"school:" + host: lmsLoginsPerSchool,
	}) {
		return problem(http.StatusTooManyRequests, "lms_too_many_logins", "Too many sign-ins. Wait a few minutes.")
	}
	return nil
}

var (
	errLMSNotConnected = problem(http.StatusConflict, "lms_not_connected", "Connect an LMS first.")
	errLMSSignedOut    = problem(http.StatusConflict, "lms_signed_out", "Sign in to the LMS first.")
	errLMSBusy         = problem(http.StatusConflict, "lms_busy_here", "The LMS connection is busy with another task.")
	errLMSNoRecipe     = problem(http.StatusConflict, "lms_no_recipe", "This LMS needs a recipe: let an AI learn how to read it first.")
)

func (s *Service) lmsReady() error {
	if s.Box == nil {
		return problem(http.StatusServiceUnavailable, "lms_unavailable", "LMS sync is not available here.")
	}
	return nil
}

// LMSCode is a failure as a code for the screen and the log. It never holds
// an address, a cookie, an account or anything a page said.
func LMSCode(err error) string {
	var p *Problem
	var f *queue.Failure
	var stop *agent.StopError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &p):
		return p.Code
	case errors.As(err, &f):
		return f.Code
	case errors.Is(err, lms.ErrBadLogin):
		return "lms_bad_login"
	case errors.Is(err, lms.ErrVerify):
		return "lms_verify_required"
	case errors.Is(err, lms.ErrNoLoginForm):
		return "lms_no_login_form"
	case errors.Is(err, lms.ErrPrivate):
		return "lms_private_address"
	case errors.Is(err, lms.ErrSession):
		return "lms_signed_out"
	case errors.Is(err, lms.ErrBroken):
		return "lms_changed"
	case errors.Is(err, lms.ErrBlocked):
		return "lms_blocked"
	case errors.Is(err, lms.ErrNoRecipe):
		return "lms_no_recipe"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case lms.IsStatus(err, http.StatusTooManyRequests, http.StatusServiceUnavailable):
		return "lms_busy"
	case errors.As(err, &stop):
		code, _ := agent.Describe(err)
		return code
	}
	if code, _ := agent.Describe(err); code != "internal" {
		return code
	}
	var status *lms.StatusError
	if errors.As(err, &status) {
		return "lms_status_" + strconv.Itoa(status.Status)
	}
	if strings.HasPrefix(err.Error(), "lms: ") {
		return "lms_unreachable"
	}
	return "internal"
}

// lmsLoginProblem is a failed sign-in as the student's problem.
func lmsLoginProblem(err error) error {
	code := LMSCode(err)
	switch code {
	case "lms_bad_login":
		return problem(http.StatusUnprocessableEntity, code, "The school did not accept the account.")
	case "lms_verify_required":
		return problem(http.StatusUnprocessableEntity, code, "The school asks for a verification code, which Mentora cannot enter yet.")
	case "lms_no_login_form":
		return problem(http.StatusUnprocessableEntity, code, "No sign-in form was found on the LMS's site.")
	case "lms_private_address", "lms_blocked":
		return problem(http.StatusBadRequest, "lms_invalid_url", "The LMS's address is not a public web address.")
	case "lms_signed_out":
		return problem(http.StatusUnprocessableEntity, "lms_bad_login", "The school did not accept the account.")
	case "internal":
		return err
	}
	return problem(http.StatusBadGateway, code, "The LMS could not be reached.")
}

// --- secrets ---

func lmsContext(what string, userID int64) string { return fmt.Sprintf("lms_%s:%d", what, userID) }

// lmsBox opens the connection's data key.
func (s *Service) lmsBox(userID int64, sealed []byte) (*secretbox.Box, error) {
	key, err := s.Box.Open(sealed, lmsContext("data_key", userID))
	if err != nil {
		return nil, err
	}
	return secretbox.New(key)
}

// newLMSBox makes a data key for a new connection.
func (s *Service) newLMSBox(userID int64) (*secretbox.Box, []byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, nil, err
	}
	box, err := secretbox.New(key)
	if err != nil {
		return nil, nil, err
	}
	return box, s.Box.Seal(key, lmsContext("data_key", userID)), nil
}

func sealJSON(box *secretbox.Box, v any, context string) ([]byte, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return box.Seal(plain, context), nil
}

func openJSON(box *secretbox.Box, sealed []byte, context string, v any) error {
	plain, err := box.Open(sealed, context)
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, v)
}

// --- connecting and signing in ---

// LMSConnectInput is what the student gives to connect an LMS.
type LMSConnectInput struct {
	Name string
	URL  string
	Kind string // "", "ilos", "canvas" or "other"
	// Account signs in to an ILOS or another LMS; Token is a Canvas access
	// token instead.
	Account lms.Account
	Token   string
	// Remember keeps the account (sealed) so the server signs in again by
	// itself when the session ends.
	Remember bool
}

// lmsBase checks the LMS's address the student typed.
func (s *Service) lmsBase(raw string) (string, error) {
	u, err := lms.ParseBase(raw)
	if err != nil || (!s.LMS.AllowPrivate && (u.Scheme != "https" || u.Port() != "" && u.Port() != "443")) {
		return "", problem(http.StatusBadRequest, "lms_invalid_url", "The LMS's address must be an https address.")
	}
	return u.String(), nil
}

// ConnectLMS signs in to the student's LMS and keeps the connection, then
// queues the first read of its courses. Nothing is kept when the sign-in
// fails.
func (s *Service) ConnectLMS(ctx context.Context, us *store.UserStore, in LMSConnectInput) error {
	if err := s.lmsReady(); err != nil {
		return err
	}
	base, err := s.lmsBase(in.URL)
	if err != nil {
		return err
	}
	if _, err := us.LMSConnection(ctx); err == nil {
		return problem(http.StatusConflict, "lms_connected", "An LMS is connected already. Disconnect it first.")
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	name := cleanLine(in.Name, 100)
	if name == "" {
		u, _ := lms.ParseBase(base)
		name = u.Hostname()
	}
	// Nothing goes to the school before what signs in to it was given.
	if in.Kind == "canvas" || in.Token != "" {
		if _, ok := lms.CanvasToken(in.Token); !ok || in.Kind != "canvas" && in.Kind != "" {
			return problem(http.StatusBadRequest, "lms_invalid_token", "A Canvas access token is needed, without spaces.")
		}
	} else if err := s.chargeLogin(us, base, &in.Account); err != nil {
		return err
	}
	kind := in.Kind
	switch kind {
	case "":
		kind = s.detectLMS(ctx, base)
	case "other":
		kind = "recipe"
	case "ilos", "canvas":
	default:
		return problem(http.StatusBadRequest, "invalid_request", "Unknown kind of LMS.")
	}
	sess, account, err := s.lmsSignIn(ctx, us, base, kind, "", in)
	if err != nil {
		return err
	}
	box, dataKey, err := s.newLMSBox(us.UserID())
	if err != nil {
		return err
	}
	row := store.LMSConnection{Name: name, URL: base, Kind: kind, DataKey: dataKey, IntervalHours: lmsDefaultHours}
	if row.Session, err = sealJSON(box, sess, lmsContext("session", us.UserID())); err != nil {
		return err
	}
	if account != nil {
		if row.Account, err = sealJSON(box, account, lmsContext("account", us.UserID())); err != nil {
			return err
		}
	}
	if err := us.CreateLMSConnection(ctx, row); errors.Is(err, store.ErrExists) {
		return problem(http.StatusConflict, "lms_connected", "An LMS is connected already. Disconnect it first.")
	} else if err != nil {
		return err
	}
	if kind == "recipe" {
		return nil // the student lets a model learn the LMS first
	}
	return s.startLMS(ctx, us, LMSScan, lmsJob{})
}

// LoginLMS signs in again, when the session ended.
func (s *Service) LoginLMS(ctx context.Context, us *store.UserStore, in LMSConnectInput) error {
	if err := s.lmsReady(); err != nil {
		return err
	}
	c, err := us.LMSConnection(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return errLMSNotConnected
	}
	if err != nil {
		return err
	}
	if s.lmsBusy(ctx, us) {
		return errLMSBusy
	}
	if c.Kind != "canvas" {
		if err := s.chargeLogin(us, c.URL, &in.Account); err != nil {
			return err
		}
	}
	sess, account, err := s.lmsSignIn(ctx, us, c.URL, c.Kind, c.Recipe, in)
	if err != nil {
		return err
	}
	box, err := s.lmsBox(us.UserID(), c.DataKey)
	if err != nil {
		return err
	}
	sealed, err := sealJSON(box, sess, lmsContext("session", us.UserID()))
	if err != nil {
		return err
	}
	var keep []byte
	if account != nil {
		if keep, err = sealJSON(box, account, lmsContext("account", us.UserID())); err != nil {
			return err
		}
	}
	if err := us.SetLMS(ctx, "account", keep); err != nil {
		return err
	}
	if err := us.SetLMS(ctx, "session", sealed); err != nil {
		return err
	}
	if err := us.SetLMS(ctx, "problem", ""); err != nil {
		return err
	}
	if c.Kind == "recipe" && c.Recipe == "" {
		return nil
	}
	return s.startLMS(ctx, us, LMSScan, lmsJob{})
}

// lmsSignIn signs in with what the student gave (checked and counted by
// chargeLogin) and checks the session opens the LMS. account is the account
// to keep (nil when not asked to).
func (s *Service) lmsSignIn(ctx context.Context, us *store.UserStore, base, kind, recipe string, in LMSConnectInput) (lms.Session, *lms.Account, error) {
	var sess lms.Session
	if kind == "canvas" {
		token, ok := lms.CanvasToken(in.Token)
		if !ok {
			return sess, nil, problem(http.StatusBadRequest, "lms_invalid_token", "A Canvas access token is needed, without spaces.")
		}
		sess = lms.Session{Token: token}
	} else {
		if in.Account.User == "" || in.Account.Password == "" {
			// A token was given, but the LMS turned out not to be Canvas.
			return sess, nil, problem(http.StatusBadRequest, "lms_account_missing", "Enter the school account and its password.")
		}
		var err error
		if sess, err = lms.Login(ctx, base, kind, in.Account, s.LMS.Client); err != nil {
			return sess, nil, lmsLoginProblem(err)
		}
	}
	if err := s.checkLMS(ctx, base, kind, recipe, sess); err != nil {
		return sess, nil, lmsLoginProblem(err)
	}
	if in.Remember && kind != "canvas" {
		acc := in.Account
		return sess, &acc, nil
	}
	return sess, nil, nil
}

// checkLMS says whether a session opens the LMS.
func (s *Service) checkLMS(ctx context.Context, base, kind, recipe string, sess lms.Session) error {
	client, adapter, err := s.lmsOpen(base, kind, recipe, sess)
	if err != nil {
		return err
	}
	if adapter != nil {
		return adapter.Check(ctx)
	}
	// A recipe still to be learned: the start page must not be a sign-in.
	p, err := client.Get(ctx, base)
	if err == nil && lms.SignedOut(p) {
		err = lms.ErrSession
	}
	return err
}

// detectLMS tells the kind of LMS from its address, or from its start page
// read without a session.
func (s *Service) detectLMS(ctx context.Context, base string) string {
	u, _ := lms.ParseBase(base)
	if lms.IsILOS(u) {
		return "ilos"
	}
	c, err := lms.NewClient(base, lms.Session{}, s.LMS.Client)
	if err != nil {
		return "recipe"
	}
	p, err := c.Get(ctx, base)
	if err != nil {
		return "recipe"
	}
	if lms.IsILOS(p.URL) || strings.Contains(string(p.Body), "/ilos/") {
		return "ilos"
	}
	lower := strings.ToLower(string(p.Body))
	if strings.Contains(lower, "instructure") || strings.Contains(lower, "canvas") && strings.Contains(lower, "/login/") {
		return "canvas"
	}
	return "recipe"
}

// lmsOpen makes the client of a session, and the adapter or recipe that
// reads the LMS (nil for an LMS whose recipe is still to be learned).
func (s *Service) lmsOpen(base, kind, recipe string, sess lms.Session) (*lms.Client, lms.Adapter, error) {
	client, err := lms.NewClient(base, sess, s.LMS.Client)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case recipe != "":
		r, err := lms.ParseRecipe([]byte(recipe), client.Base())
		if err != nil {
			return nil, nil, fmt.Errorf("%w: the stored recipe: %v", lms.ErrBroken, err)
		}
		return client, lms.NewRecipeAdapter(client, r), nil
	case kind == "ilos":
		return client, lms.NewILOS(client), nil
	case kind == "canvas":
		return client, lms.NewCanvas(client), nil
	}
	return client, nil, nil
}

// cleanLine is s without control characters, trimmed, at most limit runes.
func cleanLine(s string, limit int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit])
	}
	return s
}

// --- background work ---

// lmsJob is the payload of an LMS job.
type lmsJob struct {
	Provider string `json:"provider,omitempty"` // a learning run's model
}

// lmsRunning returns the user's unfinished LMS job, if any.
func (s *Service) lmsRunning(ctx context.Context, us *store.UserStore) (queue.Job, bool, error) {
	jobs, err := s.Queue.ForUser(us.UserID()).List(ctx, lmsSubject, false, 1)
	if err != nil || len(jobs) == 0 {
		return queue.Job{}, false, err
	}
	j := jobs[0]
	return j, j.Status == queue.Queued || j.Status == queue.Running, nil
}

func (s *Service) lmsBusy(ctx context.Context, us *store.UserStore) bool {
	_, busy, err := s.lmsRunning(ctx, us)
	return busy || err != nil
}

// startLMS queues an LMS job unless one is waiting or running.
func (s *Service) startLMS(ctx context.Context, us *store.UserStore, kind string, payload lmsJob) error {
	if s.lmsBusy(ctx, us) {
		return errLMSBusy
	}
	if kind != LMSScan {
		if err := us.SetLMS(ctx, "learned", ""); err != nil {
			return err
		}
	}
	if err := us.SetLMSProgress(ctx, 0, 0); err != nil {
		return err
	}
	_, err := s.Queue.ForUser(us.UserID()).Enqueue(ctx, kind, lmsSubject, payload)
	if errors.Is(err, queue.ErrTooMany) {
		return problem(http.StatusTooManyRequests, "too_many_jobs", "Too many jobs are waiting. Wait for one to finish.")
	}
	return err
}

// lmsReader is the open connection of a job.
type lmsReader struct {
	us      *store.UserStore
	conn    store.LMSConnection
	box     *secretbox.Box
	client  *lms.Client
	adapter lms.Adapter
}

// reader opens the stored session of the user's connection.
func (s *Service) lmsReader(ctx context.Context, us *store.UserStore, needAdapter bool) (*lmsReader, error) {
	c, err := us.LMSConnection(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errLMSNotConnected
	}
	if err != nil {
		return nil, err
	}
	box, err := s.lmsBox(us.UserID(), c.DataKey)
	if err != nil {
		return nil, lms.ErrSession // sealed under a key that is gone: as good as signed out
	}
	r := &lmsReader{us: us, conn: c, box: box}
	if len(c.Session) == 0 {
		return r, lms.ErrSession
	}
	var sess lms.Session
	if err := openJSON(box, c.Session, lmsContext("session", us.UserID()), &sess); err != nil {
		return r, lms.ErrSession
	}
	if r.client, r.adapter, err = s.lmsOpen(c.URL, c.Kind, c.Recipe, sess); err != nil {
		return r, err
	}
	if needAdapter && r.adapter == nil {
		return r, errLMSNoRecipe
	}
	return r, nil
}

// relogin signs in again with the kept account, when there is one, and keeps
// the new session.
func (s *Service) lmsRelogin(ctx context.Context, r *lmsReader) error {
	if r == nil || r.box == nil || len(r.conn.Account) == 0 || r.conn.Kind == "canvas" {
		return lms.ErrSession
	}
	var acc lms.Account
	if err := openJSON(r.box, r.conn.Account, lmsContext("account", r.us.UserID()), &acc); err != nil {
		return lms.ErrSession
	}
	sess, err := lms.Login(ctx, r.conn.URL, r.conn.Kind, acc, s.LMS.Client)
	if err != nil {
		if errors.Is(err, lms.ErrBadLogin) {
			// The password changed: the kept account is no use any more.
			if dbErr := r.us.SetLMS(ctx, "account", nil); dbErr != nil {
				return dbErr
			}
			return lms.ErrSession
		}
		return err
	}
	sealed, err := sealJSON(r.box, sess, lmsContext("session", r.us.UserID()))
	if err != nil {
		return err
	}
	return r.us.SetLMS(ctx, "session", sealed)
}

// LMSHandlers are the queue handlers of the LMS jobs.
func (s *Service) lmsHandlers(handlers map[string]queue.Handler) {
	handlers[LMSScan] = s.lmsHandler(s.lmsScan)
	handlers[LMSSync] = s.lmsHandler(s.lmsSync)
	handlers[LMSLearn] = s.lmsHandler(s.lmsLearn)
}

// lmsHandler runs an LMS job: a session the LMS ended is signed in again
// with the kept account and the work tried once more, or forgotten so the
// screen asks for a sign-in and no sync tries it again. The outcome is kept
// on the connection as a code; nothing of the failure itself is logged.
func (s *Service) lmsHandler(work func(ctx context.Context, us *store.UserStore, job lmsJob) error) queue.Handler {
	return func(ctx context.Context, job queue.Job) (json.RawMessage, error) {
		us := s.Store.ForUser(job.UserID)
		var in lmsJob
		_ = json.Unmarshal(job.Payload, &in)
		err := work(ctx, us, in)
		if errors.Is(err, lms.ErrSession) {
			r, _ := s.lmsReader(ctx, us, false)
			if rerr := s.lmsRelogin(ctx, r); rerr == nil {
				err = work(ctx, us, in)
			} else if !errors.Is(rerr, lms.ErrSession) {
				err = rerr
			}
		}
		if errors.Is(err, lms.ErrSession) {
			if dbErr := us.SetLMS(ctx, "session", nil); dbErr != nil && !errors.Is(dbErr, store.ErrNotFound) {
				log.Printf("study: lms: forget the session: %s", LMSCode(dbErr))
			}
		}
		code := LMSCode(err)
		if ctx.Err() == nil || code != "canceled" {
			if dbErr := us.SetLMS(context.WithoutCancel(ctx), "problem", code); dbErr != nil && !errors.Is(dbErr, store.ErrNotFound) {
				log.Printf("study: lms: keep the outcome: %s", LMSCode(dbErr))
			}
		}
		if err != nil {
			if code == "internal" {
				log.Printf("study: lms job %d (%s): internal error", job.ID, job.Kind)
			}
			return nil, &queue.Failure{Code: code, Message: "The LMS could not be read."}
		}
		return json.RawMessage(`{}`), nil
	}
}

// RunLMSSchedule queues the sync of every connection whose interval has
// passed, until ctx ends.
func (s *Service) RunLMSSchedule(ctx context.Context) {
	if s.Box == nil {
		return
	}
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.queueDueLMS(ctx)
		timer.Reset(lmsTick)
	}
}

func (s *Service) queueDueLMS(ctx context.Context) {
	users, err := s.Store.DueLMSUsers(ctx, time.Now().UnixMilli(), 200)
	if err != nil {
		log.Printf("study: lms schedule: %s", LMSCode(err))
		return
	}
	for _, id := range users {
		err := s.startLMS(ctx, s.Store.ForUser(id), LMSSync, lmsJob{})
		var p *Problem
		if err != nil && !errors.As(err, &p) {
			log.Printf("study: lms schedule: %s", LMSCode(err))
		}
	}
}

// --- what the student asks for ---

// ScanLMS queues a new read of the course list.
func (s *Service) ScanLMS(ctx context.Context, us *store.UserStore) error {
	if err := s.lmsWorkable(ctx, us); err != nil {
		return err
	}
	return s.startLMS(ctx, us, LMSScan, lmsJob{})
}

// SyncLMS queues a sync now.
func (s *Service) SyncLMS(ctx context.Context, us *store.UserStore) error {
	if err := s.lmsWorkable(ctx, us); err != nil {
		return err
	}
	return s.startLMS(ctx, us, LMSSync, lmsJob{})
}

// lmsWorkable refuses work without a signed-in connection that can be read.
func (s *Service) lmsWorkable(ctx context.Context, us *store.UserStore) error {
	if err := s.lmsReady(); err != nil {
		return err
	}
	c, err := us.LMSConnection(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errLMSNotConnected
	case err != nil:
		return err
	case len(c.Session) == 0:
		return errLMSSignedOut
	case c.Kind == "recipe" && c.Recipe == "":
		return errLMSNoRecipe
	}
	return nil
}

// LearnLMS queues a learning run with the student's model. A run that
// stopped part way resumes.
func (s *Service) LearnLMS(ctx context.Context, us *store.UserStore, provider string) error {
	if err := s.lmsReady(); err != nil {
		return err
	}
	c, err := us.LMSConnection(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errLMSNotConnected
	case err != nil:
		return err
	case len(c.Session) == 0:
		return errLMSSignedOut
	}
	if _, ok := s.provider(provider); !ok {
		return problem(http.StatusBadRequest, "unknown_provider", "This provider is not available.")
	}
	if _, _, err := us.SealedKey(ctx, provider); errors.Is(err, store.ErrNotFound) {
		return problem(http.StatusConflict, "key_missing", "No API key is stored for this provider.")
	} else if err != nil {
		return err
	}
	return s.startLMS(ctx, us, LMSLearn, lmsJob{Provider: provider})
}

// CancelLMS stops the waiting or running LMS job.
func (s *Service) CancelLMS(ctx context.Context, us *store.UserStore) error {
	job, busy, err := s.lmsRunning(ctx, us)
	if err != nil || !busy {
		return err
	}
	return s.Queue.ForUser(us.UserID()).Cancel(ctx, job.ID)
}

// SetLMSInterval sets how often the LMS is read.
func (s *Service) SetLMSInterval(ctx context.Context, us *store.UserStore, hours int) error {
	if hours < lmsMinInterval || hours > lmsMaxInterval {
		return problem(http.StatusBadRequest, "lms_invalid_interval", "The interval is 1 to 168 hours.")
	}
	if err := us.SetLMS(ctx, "interval_hours", hours); errors.Is(err, store.ErrNotFound) {
		return errLMSNotConnected
	} else {
		return err
	}
}

// ChooseLMSCourses saves which courses are synced, and into which Mentora
// course (-1 a new one, 0 matched at the next sync).
func (s *Service) ChooseLMSCourses(ctx context.Context, us *store.UserStore, choices []store.LMSCourse) error {
	if len(choices) > 200 {
		return problem(http.StatusBadRequest, "invalid_request", "Too many courses.")
	}
	for _, c := range choices {
		if c.CourseID > 0 {
			if _, err := us.Course(ctx, c.CourseID); err != nil {
				return storeError(err)
			}
		} else if c.CourseID < -1 {
			return problem(http.StatusBadRequest, "invalid_request", "Unknown course link.")
		}
	}
	return us.ChooseLMSCourses(ctx, choices)
}

// DisconnectLMS stops the LMS's jobs and deletes the connection: its
// session, kept account, recipe and data key, and what was waiting for the
// student. What was taken stays in Mentora.
func (s *Service) DisconnectLMS(ctx context.Context, us *store.UserStore) error {
	if err := s.Queue.ForUser(us.UserID()).DeleteSubject(ctx, lmsSubject); err != nil {
		return err
	}
	return us.DeleteLMSConnection(ctx)
}
