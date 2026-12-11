package study

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"harness/internal/llm"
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

// SaveKey stores or replaces the user's API key for a provider. The key is
// sealed before it reaches the database, or kept in the Vault when there is
// one, and is never returned again: the result carries the provider, the
// model and the key's last four characters.
func (s *Service) SaveKey(ctx context.Context, us *store.UserStore, provider, model, key string) (store.Key, error) {
	info, ok := s.provider(provider)
	if !ok {
		return store.Key{}, problem(http.StatusBadRequest, "unknown_provider", "This provider is not available.")
	}
	if model = strings.TrimSpace(model); model == "" {
		model = info.DefaultModel
	}
	if !llm.ValidModel(model) {
		return store.Key{}, problem(http.StatusBadRequest, "invalid_model", "The model ID has characters a model ID cannot have.")
	}
	if info.Local {
		// A CLI on this computer signs in by itself. The row only turns it
		// on for this app, with the model to ask for; key is not used.
		return us.PutKey(ctx, provider, model, []byte{}, "")
	}
	key = strings.TrimSpace(key)
	// Real keys are long printable ASCII. The floor also keeps the four
	// characters shown later a small part of the key.
	if len(key) < 20 || len(key) > 500 || strings.IndexFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return store.Key{}, problem(http.StatusBadRequest, "invalid_key", "This does not look like an API key.")
	}
	last4 := key[len(key)-4:]
	if s.Vault == nil {
		sealed := s.Box.Seal([]byte(key), keyContext(us.UserID(), provider))
		return us.PutKey(ctx, provider, model, sealed, last4)
	}
	// The row keeps the model and the last four characters for the list; the
	// key itself is only in the vault.
	if err := s.Vault.Put(keyContext(us.UserID(), provider), key); err != nil {
		return store.Key{}, err
	}
	return us.PutKey(ctx, provider, model, []byte{}, last4)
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

// openKey returns the user's API key for a provider and the model to use. It
// is called only by a running job; no request handler reads a key back.
func (s *Service) openKey(ctx context.Context, us *store.UserStore, provider string) (key, model string, err error) {
	model, sealed, err := us.SealedKey(ctx, provider)
	if errors.Is(err, store.ErrNotFound) {
		return "", "", errNoKey
	}
	if err != nil {
		return "", "", err
	}
	if s.Vault != nil {
		key, err := s.Vault.Get(keyContext(us.UserID(), provider))
		if errors.Is(err, ErrNoSecret) {
			return "", "", errNoKey
		}
		return key, model, err
	}
	plain, err := s.Box.Open(sealed, keyContext(us.UserID(), provider))
	if err != nil {
		return "", "", err
	}
	return string(plain), model, nil
}
