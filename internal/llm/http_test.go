package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The request carries the API key; following a redirect would hand the key to
// whatever host the response names.
func TestPostDoesNotFollowRedirects(t *testing.T) {
	elsewhere := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	status, _, err := Post(context.Background(), NewHTTPClient(), "test", srv.URL, http.Header{"Authorization": {"Bearer secret"}}, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusTemporaryRedirect || elsewhere != 0 {
		t.Fatalf("status=%d, redirect target reached %d times", status, elsewhere)
	}
}

func TestPostReportsAnUnreachableServerAsNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, _, err := Post(context.Background(), NewHTTPClient(), "test", url, nil, map[string]string{})
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindNetwork {
		t.Fatalf("got %v, want a network error", err)
	}
}
