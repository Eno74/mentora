package study

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"harness/internal/llm"
	"harness/internal/llm/providers"
	"harness/internal/queue"
	"harness/internal/study/store"
)

// keyContext ties a sealed key to its row: opened anywhere else (another
// user's row, another provider), the authentication fails. It is also the
// key's name in a KeyVault.
func keyContext(userID int64, provider string) string {
	return fmt.Sprintf("provider_keys:%d:%s", userID, provider)
}

// KeyVault keeps API keys outside the database. The desktop app (cmd/mentora)
// keeps them in the operating system's credential store; the web service has
// none and seals them into the database with Box.
type KeyVault interface {
	// Put stores secret under name, replacing what was there.
	Put(name, secret string) error
	// Get returns the secret stored under name, or ErrNoSecret.
	Get(name string) (string, error)
	// Delete removes the secret under name. Nothing stored is not an error.
	Delete(name string) error
}

// ErrNoSecret is what a KeyVault answers for a name it holds nothing under.
var ErrNoSecret = errors.New("study: no secret stored under this name")

var (
	errInvalidKey      = problem(http.StatusBadRequest, "invalid_key", "This does not look like an API key.")
	errInvalidModel    = problem(http.StatusBadRequest, "invalid_model", "The model ID has characters a model ID cannot have.")
	errUnknownProvider = problem(http.StatusBadRequest, "unknown_provider", "This provider is not available.")
	errInvalidBaseURL  = problem(http.StatusBadRequest, "invalid_base_url", "The address must be an https address of an OpenAI-compatible service.")
)

// checkKey trims a key typed by the user and refuses one that cannot be an
// API key. Real keys are long printable ASCII; the floor also keeps the four
// characters shown later a small part of the key.
func checkKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if len(key) < 20 || len(key) > 500 || strings.IndexFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return "", errInvalidKey
	}
	return key, nil
}

// baseURL checks the address given with a key: the OpenAI-compatible
// provider needs one, every other provider takes none.
func baseURL(provider, raw string) (string, error) {
	if provider != providers.Custom {
		return "", nil
	}
	base, err := providers.CheckBaseURL(raw)
	if err != nil {
		return "", errInvalidBaseURL
	}
	return base, nil
}

// SaveKey stores or replaces the user's API key for a provider. The key is
// sealed before it reaches the database, or kept in the Vault when there is
// one, and is never returned again: the result carries the provider, the
// model and the key's last four characters. With no key, only the model of
// the stored key changes.
func (s *Service) SaveKey(ctx context.Context, us *store.UserStore, provider, model, key, base string) (store.Key, error) {
	info, ok := s.provider(provider)
	if !ok {
		return store.Key{}, errUnknownProvider
	}
	model = strings.TrimSpace(model)
	if info.Local {
		if model == "" {
			model = info.DefaultModel
		}
		if !llm.ValidModel(model) {
			return store.Key{}, errInvalidModel
		}
		// A CLI on this computer signs in by itself. The row only turns it
		// on for this app, with the model to ask for; key is not used.
		return us.PutKey(ctx, store.Key{Provider: provider, Model: model}, []byte{})
	}
	if strings.TrimSpace(key) == "" {
		if !llm.ValidModel(model) {
			return store.Key{}, errInvalidModel
		}
		k, err := us.SetKeyModel(ctx, provider, model)
		if errors.Is(err, store.ErrNotFound) {
			// Nothing stored to change the model of: a key was needed.
			return store.Key{}, errInvalidKey
		}
		return k, err
	}
	if model == "" {
		model = info.DefaultModel
	}
	if !llm.ValidModel(model) {
		return store.Key{}, errInvalidModel
	}
	key, err := checkKey(key)
	if err != nil {
		return store.Key{}, err
	}
	base, err = baseURL(provider, base)
	if err != nil {
		return store.Key{}, err
	}
	k := store.Key{Provider: provider, Model: model, Last4: key[len(key)-4:], BaseURL: base}
	// The model list was just read with this key (the usual way here): the
	// provider has accepted it.
	if s.models.listed(us.UserID(), provider, base, key) {
		k.CheckedAt = time.Now().UnixMilli()
	}
	if s.Vault == nil {
		sealed := s.Box.Seal([]byte(key), keyContext(us.UserID(), provider))
		return us.PutKey(ctx, k, sealed)
	}
	// The row keeps the model and the last four characters for the list; the
	// key itself is only in the vault.
	if err := s.Vault.Put(keyContext(us.UserID(), provider), key); err != nil {
		return store.Key{}, err
	}
	return us.PutKey(ctx, k, []byte{})
}

// DeleteKey removes the user's key for a provider.
func (s *Service) DeleteKey(ctx context.Context, us *store.UserStore, provider string) error {
	if err := us.DeleteKey(ctx, provider); err != nil {
		return storeError(err)
	}
	if s.Vault != nil {
		return s.Vault.Delete(keyContext(us.UserID(), provider))
	}
	return nil
}

var errNoKey = errors.New("study: no key stored for this provider")

// openedKey is a stored key, opened.
type openedKey struct {
	key, model, base string
}

// openKey returns the user's API key for a provider with the model and the
// address to use. It is called only by a running job, and by a model list
// the user asked for; no request handler reads a key back.
func (s *Service) openKey(ctx context.Context, us *store.UserStore, provider string) (openedKey, error) {
	k, sealed, err := us.Key(ctx, provider)
	if errors.Is(err, store.ErrNotFound) {
		return openedKey{}, errNoKey
	}
	if err != nil {
		return openedKey{}, err
	}
	if s.Vault != nil {
		key, err := s.Vault.Get(keyContext(us.UserID(), provider))
		if errors.Is(err, ErrNoSecret) {
			return openedKey{}, errNoKey
		}
		return openedKey{key, k.Model, k.BaseURL}, err
	}
	plain, err := s.Box.Open(sealed, keyContext(us.UserID(), provider))
	if err != nil {
		return openedKey{}, err
	}
	return openedKey{string(plain), k.Model, k.BaseURL}, nil
}

// build makes the provider called name for one key: NewCustom for the
// OpenAI-compatible provider, NewProvider for the others.
func (s *Service) build(name string, k openedKey) (llm.Provider, error) {
	if name == providers.Custom {
		if s.NewCustom == nil {
			return nil, errUnknownProvider
		}
		return s.NewCustom(k.base, k.key), nil
	}
	return s.NewProvider(name, k.key)
}

// keyProblems are the run failures that say something about the key, as
// store.Key.Problem keeps them.
var keyProblems = map[string]string{
	"provider_" + string(llm.KindAuth):       store.KeyAuth,
	"provider_" + string(llm.KindBilling):    store.KeyBilling,
	"provider_" + string(llm.KindPermission): store.KeyPermission,
	"provider_" + string(llm.KindNotFound):   store.KeyNoModel,
}

// noteKey records on the user's key for provider what a run with it showed:
// a refusal (code is the run's failure code), or that it went through (code
// ""). Other failures say nothing about the key.
func (s *Service) noteKey(ctx context.Context, us *store.UserStore, provider, code string) {
	problem, ok := keyProblems[code]
	if code != "" && !ok {
		return
	}
	// The run is over; its context may be too.
	if err := us.SetKeyProblem(context.WithoutCancel(ctx), provider, problem); err != nil {
		log.Printf("study: record key state: %v", err)
	}
}

// watchKey runs a job and records what it showed of the key it ran with.
func (s *Service) watchKey(h queue.Handler) queue.Handler {
	return func(ctx context.Context, job queue.Job) (json.RawMessage, error) {
		out, err := h(ctx, job)
		var in JobInput
		if json.Unmarshal(job.Payload, &in) != nil || in.Provider == "" {
			return out, err
		}
		code := ""
		if err != nil {
			var f *queue.Failure
			if !errors.As(err, &f) {
				return out, err
			}
			code = f.Code
		}
		s.noteKey(ctx, s.Store.ForUser(job.UserID), in.Provider, code)
		return out, err
	}
}
