package study

import (
	"context"
	"crypto/sha256"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"harness/internal/llm"
	"harness/internal/llm/providers"
	"harness/internal/study/store"
)

// ModelList is what a provider offers to a key.
type ModelList struct {
	Models []llm.Model
	// Recommended is the provider's default model when the list has it, else "".
	Recommended string
}

const (
	// modelListTimeout bounds one model list request to a provider.
	modelListTimeout = 20 * time.Second
	// modelCacheAge is how long a model list is reused: long enough to go
	// back and forth in the settings, short enough to see a new model soon.
	modelCacheAge = 10 * time.Minute
	modelCacheMax = 500
)

// modelCache keeps recent model lists by user, provider, address and key. The
// key is in it only as part of a SHA-256 digest.
type modelCache struct {
	mu      sync.Mutex
	entries map[[32]byte]modelEntry
}

type modelEntry struct {
	models []llm.Model
	at     time.Time
}

func modelCacheKey(userID int64, provider, base, key string) [32]byte {
	return sha256.Sum256([]byte(strconv.FormatInt(userID, 10) + "\x00" + provider + "\x00" + base + "\x00" + key))
}

func (c *modelCache) get(id [32]byte) ([]llm.Model, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok || time.Since(e.at) > modelCacheAge {
		return nil, false
	}
	return e.models, true
}

func (c *modelCache) put(id [32]byte, models []llm.Model) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[[32]byte]modelEntry{}
	}
	if len(c.entries) >= modelCacheMax {
		for k, e := range c.entries {
			if time.Since(e.at) > modelCacheAge {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= modelCacheMax {
			clear(c.entries)
		}
	}
	c.entries[id] = modelEntry{models: models, at: time.Now()}
}

// listed reports whether the provider listed its models to this key a
// moment ago, which means it accepts the key.
func (c *modelCache) listed(userID int64, provider, base, key string) bool {
	_, ok := c.get(modelCacheKey(userID, provider, base, key))
	return ok
}

// ListModels asks the provider which models the key may use. key is the one
// the user is about to save (base its address, for the OpenAI-compatible
// provider), or "" for the stored key. The key goes to the provider and
// nowhere else; a refusal is answered in words the user can act on.
func (s *Service) ListModels(ctx context.Context, us *store.UserStore, provider, key, base string) (ModelList, error) {
	info, ok := s.provider(provider)
	if !ok || info.Local {
		return ModelList{}, errUnknownProvider
	}
	stored := key == ""
	var k openedKey
	if stored {
		var err error
		k, err = s.openKey(ctx, us, provider)
		if errors.Is(err, errNoKey) {
			return ModelList{}, problem(http.StatusConflict, "key_missing", "No API key is stored for this provider.")
		}
		if err != nil {
			log.Printf("study: models: stored key of user %d cannot be opened", us.UserID())
			return ModelList{}, problem(http.StatusConflict, "key_unreadable", "The stored API key cannot be read. Save it again.")
		}
	} else {
		var err error
		if k.key, err = checkKey(key); err != nil {
			return ModelList{}, err
		}
		if k.base, err = baseURL(provider, base); err != nil {
			return ModelList{}, err
		}
	}
	id := modelCacheKey(us.UserID(), provider, k.base, k.key)
	models, cached := s.models.get(id)
	if !cached {
		built, err := s.build(provider, k)
		if err != nil {
			return ModelList{}, errUnknownProvider
		}
		lister, ok := built.(llm.ModelLister)
		if !ok {
			return ModelList{}, problem(http.StatusBadGateway, "models_unavailable", "This provider does not list its models.")
		}
		listCtx, cancel := context.WithTimeout(ctx, modelListTimeout)
		models, err = lister.Models(listCtx)
		cancel()
		if err != nil {
			return ModelList{}, modelListError(ctx, provider, err)
		}
		s.models.put(id, models)
	}
	if stored {
		if err := us.KeyChecked(ctx, provider, time.Now().UnixMilli()); err != nil {
			return ModelList{}, err
		}
	}
	return orderModels(models, info.DefaultModel), nil
}

// orderModels puts the recommended model first and the rest by ID.
func orderModels(models []llm.Model, recommended string) ModelList {
	out := ModelList{Models: slices.Clone(models)}
	slices.SortStableFunc(out.Models, func(a, b llm.Model) int {
		switch {
		case a.ID == b.ID:
			return 0
		case a.ID == recommended:
			return -1
		case b.ID == recommended:
			return 1
		case a.ID < b.ID:
			return -1
		}
		return 1
	})
	if len(out.Models) > 0 && recommended != "" && out.Models[0].ID == recommended {
		out.Recommended = recommended
	}
	return out
}

// modelListError says why a model list failed. The error itself is logged:
// an llm.Error holds no upstream text and no credential.
func modelListError(ctx context.Context, provider string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, providers.ErrPrivate) {
		return problem(http.StatusBadRequest, "base_url_private", "The address is not a public internet address.")
	}
	log.Printf("study: list models of %s: %v", provider, err)
	var perr *llm.Error
	if errors.As(err, &perr) {
		switch perr.Kind {
		case llm.KindAuth, llm.KindPermission:
			return problem(http.StatusBadRequest, "key_rejected", "The provider did not accept this key.")
		case llm.KindBilling:
			return problem(http.StatusBadRequest, "key_billing", "The provider account is out of credit.")
		case llm.KindRateLimit:
			return problem(http.StatusTooManyRequests, "provider_busy", "The provider's rate limit was reached. Try again later.")
		case llm.KindNetwork:
			return problem(http.StatusBadGateway, "models_unreachable", "The provider could not be reached.")
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return problem(http.StatusBadGateway, "models_unreachable", "The provider could not be reached.")
	}
	return problem(http.StatusBadGateway, "models_unavailable", "The provider did not list its models.")
}
