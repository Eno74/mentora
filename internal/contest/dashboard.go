// Package contest is the contest runner: it asks the dashboard which contests
// the owner wants a brief for, reads each announcement, has a model write the
// brief and a first draft, stores it on the dashboard and reports its own
// state there. It submits nothing anywhere else.
package contest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Errors of a dashboard call, by what the runner does about them.
var (
	// ErrConfig: the token is wrong or the runner API is off. The runner stops.
	ErrConfig = errors.New("contest: the dashboard refused the runner token or its runner API is off")
	// ErrRejected: the dashboard refused this body. Sending it again is useless.
	ErrRejected = errors.New("contest: the dashboard rejected the request")
	// ErrUnknownContest: the owner never asked for a brief of this contest.
	ErrUnknownContest = errors.New("contest: the dashboard does not know this contest")
	// ErrUnavailable: no answer or a server error. Try again at the next run.
	ErrUnavailable = errors.New("contest: the dashboard is unavailable")
)

// Contest is one entry of the dashboard's waiting list.
type Contest struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	URL         string  `json:"url"`
	End         *string `json:"end"`
	RequestedAt int64   `json:"requestedAt"`
}

// Brief is the body of PUT /api/runner/briefs. Every field is required.
type Brief struct {
	ID           string   `json:"id"`
	SummaryMd    string   `json:"summaryMd"`
	Eligibility  string   `json:"eligibility"`
	Deadline     string   `json:"deadline"`
	Requirements []string `json:"requirements"`
	Judging      string   `json:"judging"`
	DraftMd      string   `json:"draftMd"`
	SourceURLs   []string `json:"sourceUrls"`
	Backend      string   `json:"backend"`
	Model        string   `json:"model"`
	GeneratedAt  int64    `json:"generatedAt"`
}

// Status is the body of PUT /api/runner/status. Every field is required;
// pointers are the ones that may be null.
type Status struct {
	Backend            string   `json:"backend"`
	Model              string   `json:"model"`
	State              string   `json:"state"` // idle, running, error
	ContestID          *string  `json:"contestId"`
	FallbackActive     bool     `json:"fallbackActive"`
	FallbackReason     *string  `json:"fallbackReason"`
	CLISignedIn        *bool    `json:"cliSignedIn"`
	CLISignInExpiresAt *int64   `json:"cliSignInExpiresAt"`
	LastError          string   `json:"lastError"`
	LastRun            *LastRun `json:"lastRun"`
}

// LastRun is the last finished run. At identifies it on the dashboard.
type LastRun struct {
	At        int64   `json:"at"`
	ContestID *string `json:"contestId"`
	Result    string  `json:"result"` // ok, failed, skipped
	Backend   string  `json:"backend"`
	Model     string  `json:"model"`
	Error     string  `json:"error"`
}

// Client calls the three runner endpoints of the dashboard.
type Client struct {
	base  string
	token string
	http  *http.Client
}

// NewClient returns a client for the dashboard at base, e.g.
// "https://dash.example". The token is sent to that address only: redirects
// are not followed and no proxy is used.
func NewClient(base, token string) *Client {
	return &Client{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http: &http.Client{
			Timeout:       30 * time.Second,
			Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *Client) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("contest: encode request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return nil, fmt.Errorf("%w: bad dashboard address", ErrConfig)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The transport's error can quote the URL but never a header.
		return nil, fmt.Errorf("%w: no response", ErrUnavailable)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: response cut short", ErrUnavailable)
	}
	// The error line is the dashboard's own fixed text ("invalid summaryMd").
	line := strings.TrimSpace(string(data[:min(len(data), 200)]))
	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent:
		return data, nil
	case resp.StatusCode == http.StatusNotFound && line == "unknown contest":
		return nil, ErrUnknownContest
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%w (HTTP %d)", ErrConfig, resp.StatusCode)
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusMethodNotAllowed:
		return nil, fmt.Errorf("%w: %q", ErrRejected, line)
	}
	return nil, fmt.Errorf("%w (HTTP %d)", ErrUnavailable, resp.StatusCode)
}

// Pending returns the contests waiting for a brief, oldest request first.
func (c *Client) Pending(ctx context.Context) ([]Contest, error) {
	data, err := c.do(ctx, http.MethodGet, "/api/runner/contests?status=pending", nil)
	if err != nil {
		return nil, err
	}
	var list []Contest
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("%w: waiting list not understood", ErrUnavailable)
	}
	return list, nil
}

// PutBrief stores a brief.
func (c *Client) PutBrief(ctx context.Context, b Brief) error {
	_, err := c.do(ctx, http.MethodPut, "/api/runner/briefs", b)
	return err
}

// PutStatus reports the runner's state.
func (c *Client) PutStatus(ctx context.Context, s Status) error {
	_, err := c.do(ctx, http.MethodPut, "/api/runner/status", s)
	return err
}
