package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

const (
	// CallTimeout bounds one model call. Non-streaming calls with long outputs
	// take minutes; past this the provider or the network is treated as down.
	CallTimeout = 10 * time.Minute
	// maxResponseBody is far above any real completion and stops a broken or
	// hostile endpoint from filling memory.
	maxResponseBody = 16 << 20
)

// NewHTTPClient returns the client providers use by default. It never follows
// a redirect: the request carries the API key, and a redirect could carry it to
// another host.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Transport: http.DefaultTransport.(*http.Transport).Clone(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Post sends body as JSON and returns the status and the size-capped response
// body. A transport failure is an *Error of KindNetwork; when ctx itself ended,
// its error is returned unchanged so callers can tell a cancellation apart.
func Post(ctx context.Context, client *http.Client, provider, url string, header http.Header, body any) (int, []byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, nil, &Error{Provider: provider, Kind: KindInvalid, Cause: err}
	}
	callCtx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, &Error{Provider: provider, Kind: KindInvalid, Cause: err}
	}
	for name, values := range header {
		req.Header[name] = values
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, &Error{Provider: provider, Kind: KindNetwork, Cause: err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, &Error{Provider: provider, Kind: KindNetwork, Status: resp.StatusCode, Cause: err}
	}
	if len(data) > maxResponseBody {
		return 0, nil, &Error{Provider: provider, Kind: KindProtocol, Status: resp.StatusCode, Code: "response_too_large"}
	}
	return resp.StatusCode, data, nil
}
