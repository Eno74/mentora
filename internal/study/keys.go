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
// user's row, another provider), the authentication fails.
func keyContext(userID int64, provider string) string {
	return fmt.Sprintf("provider_keys:%d:%s", userID, provider)
}

// SaveKey stores or replaces the user's API key for a provider. The key is
// sealed before it reaches the database and is never returned again: the
// result carries the provider, the model and the key's last four characters.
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
	key = strings.TrimSpace(key)
	// Real keys are long printable ASCII. The floor also keeps the four
	// characters shown later a small part of the key.
	if len(key) < 20 || len(key) > 500 || strings.IndexFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return store.Key{}, problem(http.StatusBadRequest, "invalid_key", "This does not look like an API key.")
	}
	sealed := s.Box.Seal([]byte(key), keyContext(us.UserID(), provider))
	return us.PutKey(ctx, provider, model, sealed, key[len(key)-4:])
}

// DeleteKey removes the user's key for a provider.
func (s *Service) DeleteKey(ctx context.Context, us *store.UserStore, provider string) error {
	return storeError(us.DeleteKey(ctx, provider))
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
	plain, err := s.Box.Open(sealed, keyContext(us.UserID(), provider))
	if err != nil {
		return "", "", err
	}
	return string(plain), model, nil
}
