package contest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboardAnswersBecomeTheRightErrors(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	var elsewhere int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "runner token required", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
			http.Error(w, "cross-origin request rejected", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/api/runner/contests":
			_, _ = w.Write([]byte(`[{"id":"devpost:1","title":"T","url":"https://example.org/c","end":null,"requestedAt":5}]`))
		case "/api/runner/briefs":
			var b Brief
			_ = json.NewDecoder(r.Body).Decode(&b)
			switch b.ID {
			case "ok:1":
				w.WriteHeader(http.StatusNoContent)
			case "gone:1":
				http.Error(w, "unknown contest", http.StatusNotFound)
			case "bad:1":
				http.Error(w, "invalid summaryMd", http.StatusBadRequest)
			case "moved:1":
				http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
			default:
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := NewClient(srv.URL+"/", token)
	list, err := c.Pending(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "devpost:1" || list[0].End != nil || list[0].RequestedAt != 5 {
		t.Fatalf("pending: %+v %v", list, err)
	}
	for id, want := range map[string]error{"ok:1": nil, "gone:1": ErrUnknownContest, "bad:1": ErrRejected, "boom:1": ErrUnavailable, "moved:1": ErrUnavailable} {
		if err := c.PutBrief(ctx, Brief{ID: id}); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", id, err, want)
		}
	}
	if elsewhere != 0 {
		t.Error("a redirect was followed with the token")
	}
	// The runner API switched off answers 404; a wrong token 401. Both stop the runner.
	if err := c.PutStatus(ctx, Status{}); !errors.Is(err, ErrConfig) {
		t.Errorf("API off: %v", err)
	}
	_, err = NewClient(srv.URL, "wrong-token-wrong-token-wrong-token").Pending(ctx)
	if !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), "wrong-token") {
		t.Errorf("wrong token: %v", err)
	}
	srv.Close()
	if _, err := c.Pending(ctx); !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), token) {
		t.Errorf("down: %v", err)
	}
}

func TestBriefStaysInsideTheDashboardsLimits(t *testing.T) {
	long := strings.Repeat("가", 70_000)
	value, _ := json.Marshal(map[string]any{
		"summary_md": long, "eligibility": long, "deadline": long, "judging": long, "draft_md": long,
		"requirements": append([]string{"", "  ", long}, make([]string, 60)...),
	})
	var sources []string
	for i := range 30 {
		sources = append(sources, "https://example.org/"+strings.Repeat("p", i))
	}
	sources = append(sources, "https://example.org/", "ftp://example.org/x", "https://example.org/"+strings.Repeat("x", 2000))
	b, err := brief(Contest{ID: "x:1"}, value, []string{"첨부 문서를 읽지 못했습니다."}, sources, "deepseek", strings.Repeat("m", 300), 7)
	if err != nil {
		t.Fatal(err)
	}
	count := func(s string) int { return len([]rune(s)) }
	if count(b.SummaryMd) != 20_000 || count(b.Eligibility) != 4000 || count(b.Deadline) != 200 || count(b.Judging) != 4000 || count(b.DraftMd) != 60_000 || count(b.Model) != 100 {
		t.Errorf("lengths: %d %d %d %d %d %d", count(b.SummaryMd), count(b.Eligibility), count(b.Deadline), count(b.Judging), count(b.DraftMd), count(b.Model))
	}
	if len(b.Requirements) != 1 || count(b.Requirements[0]) != 1000 {
		t.Errorf("requirements: %d", len(b.Requirements))
	}
	if len(b.SourceURLs) != 20 {
		t.Errorf("sources: %d", len(b.SourceURLs))
	}
	// Nothing is null: the dashboard requires every field.
	empty, _ := brief(Contest{ID: "x:1"}, json.RawMessage(`{"summary_md":"","eligibility":"","deadline":"","requirements":[],"judging":"","draft_md":""}`), nil, nil, "deepseek", "m", 7)
	raw, _ := json.Marshal(empty)
	if strings.Contains(string(raw), "null") || empty.SummaryMd == "" {
		t.Errorf("empty brief: %s", raw)
	}
}
