package gdrive_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"harness/internal/desktop/gdrive"
	"harness/internal/desktop/gdrive/gdrivetest"
)

// browse plays the browser coming back to the loopback address.
func browse(t *testing.T, target string) (int, string) {
	t.Helper()
	resp, err := http.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func withQuery(target string, set map[string]string) string {
	u, _ := url.Parse(target)
	q := u.Query()
	for k, v := range set {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func TestLoginGetsARefreshTokenThroughTheLoopback(t *testing.T) {
	g := gdrivetest.New(t)
	login, err := g.OAuth().StartLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	back := g.Consent(login.URL)
	if !strings.HasPrefix(back, "http://127.0.0.1:") {
		t.Fatalf("redirect to %s, want the loopback address", back)
	}
	// Whatever else on the machine finds the port does not end the sign-in.
	if status, _ := browse(t, withQuery(back, map[string]string{"state": "guessed"})); status != http.StatusNotFound {
		t.Fatalf("a wrong state: %d", status)
	}
	status, page := browse(t, back)
	if status != http.StatusOK || !strings.Contains(page, "연결했습니다") {
		t.Fatalf("the browser saw %d %q", status, page)
	}
	refresh, err := login.Wait()
	if err != nil || !slices.Contains(g.RefreshTokens(), refresh) {
		t.Fatalf("Wait: %q, %v", refresh, err)
	}
	// The listener lives for this one sign-in.
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(back)
		if err != nil {
			break
		}
		resp.Body.Close()
		if time.Now().After(deadline) {
			t.Fatal("the loopback listener still answers after the sign-in")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestLoginEndsWithoutAToken(t *testing.T) {
	t.Run("denied", func(t *testing.T) {
		g := gdrivetest.New(t)
		login, err := g.OAuth().StartLogin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		back := g.Consent(login.URL)
		browse(t, withQuery(back, map[string]string{"error": "access_denied", "code": ""}))
		if _, err := login.Wait(); !errors.Is(err, gdrive.ErrDenied) {
			t.Fatalf("Wait: %v", err)
		}
	})
	t.Run("drive left unticked", func(t *testing.T) {
		g := gdrivetest.New(t)
		g.Grant = "openid"
		login, err := g.OAuth().StartLogin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, page := browse(t, g.Consent(login.URL)); !strings.Contains(page, "허용하지 않아") {
			t.Fatalf("the browser saw %q", page)
		}
		if _, err := login.Wait(); !errors.Is(err, gdrive.ErrScope) {
			t.Fatalf("Wait: %v", err)
		}
		// The useless grant was handed back.
		if len(g.Revoked) != 1 || len(g.RefreshTokens()) != 0 {
			t.Fatalf("revoked %d, still valid %d", len(g.Revoked), len(g.RefreshTokens()))
		}
	})
	t.Run("a replayed code", func(t *testing.T) {
		g := gdrivetest.New(t)
		login, err := g.OAuth().StartLogin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		back := g.Consent(login.URL)
		// A code issued for another sign-in (another verifier) is refused by the token endpoint.
		other, err := g.OAuth().StartLogin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer other.Cancel()
		otherBack, _ := url.Parse(g.Consent(other.URL))
		if status, _ := browse(t, withQuery(back, map[string]string{"code": otherBack.Query().Get("code")})); status != http.StatusBadGateway {
			t.Fatalf("someone else's code: %d", status)
		}
		if _, err := login.Wait(); err == nil {
			t.Fatal("a code bound to another verifier was accepted")
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		g := gdrivetest.New(t)
		ctx, cancel := context.WithCancel(context.Background())
		login, err := g.OAuth().StartLogin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		if _, err := login.Wait(); !errors.Is(err, context.Canceled) {
			t.Fatalf("Wait: %v", err)
		}
	})
}

func TestAccessTokensAndRevocation(t *testing.T) {
	g := gdrivetest.New(t)
	oauth := g.OAuth()
	login, err := oauth.StartLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	browse(t, g.Consent(login.URL))
	refresh, err := login.Wait()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	access, expiry, err := oauth.AccessToken(ctx, refresh)
	if err != nil || access == "" || time.Until(expiry) < 50*time.Minute {
		t.Fatalf("AccessToken: %q %v %v", access, expiry, err)
	}
	if !oauth.Revoke(ctx, refresh) {
		t.Fatal("Revoke failed")
	}
	if _, _, err := oauth.AccessToken(ctx, refresh); !errors.Is(err, gdrive.ErrRevoked) {
		t.Fatalf("AccessToken after revoking: %v", err)
	}
	// Revoking again is no failure: the token is gone either way.
	if !oauth.Revoke(ctx, refresh) {
		t.Fatal("a second Revoke failed")
	}
}
