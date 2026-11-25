package study

import (
	"context"
	"net/http"

	"harness/internal/study/store"
)

// CreateToken makes a widget token for the user. The token is returned once;
// afterwards only its name and last four characters can be listed.
func (s *Service) CreateToken(ctx context.Context, us *store.UserStore, name string) (store.Token, string, error) {
	if name = cleanName(name, 60); name == "" {
		return store.Token{}, "", problem(http.StatusBadRequest, "invalid_name", "A token needs a name.")
	}
	t, secret, err := us.CreateToken(ctx, name)
	return t, secret, storeError(err)
}

// DeleteToken revokes the user's widget token.
func (s *Service) DeleteToken(ctx context.Context, us *store.UserStore, id int64) error {
	return storeError(us.DeleteToken(ctx, id))
}
