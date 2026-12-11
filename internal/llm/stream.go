package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
)

// maxEventLine caps one line of a server-sent event stream.
const maxEventLine = 1 << 20

// Events reads a server-sent event stream (text/event-stream) as it arrives.
type Events struct {
	ctx      context.Context
	provider string
	status   int
	body     io.ReadCloser
	lines    *bufio.Scanner
	cancel   context.CancelFunc
}

// PostEvents sends body as JSON and, for a 200 answer, returns its event
// stream to read. Any other status comes back with the size-capped body and
// no stream, for the provider to classify. Errors are as for Post.
func PostEvents(ctx context.Context, client *http.Client, provider, url string, header http.Header, body any) (*Events, int, []byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, 0, nil, &Error{Provider: provider, Kind: KindInvalid, Cause: err}
	}
	callCtx, cancel := context.WithTimeout(ctx, CallTimeout)
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		cancel()
		return nil, 0, nil, &Error{Provider: provider, Kind: KindInvalid, Cause: err}
	}
	for name, values := range header {
		req.Header[name] = values
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, 0, nil, ctx.Err()
		}
		return nil, 0, nil, &Error{Provider: provider, Kind: KindNetwork, Cause: err}
	}
	if resp.StatusCode != http.StatusOK {
		defer cancel()
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, nil, ctx.Err()
			}
			return nil, 0, nil, &Error{Provider: provider, Kind: KindNetwork, Status: resp.StatusCode, Cause: err}
		}
		return nil, resp.StatusCode, data, nil
	}
	lines := bufio.NewScanner(io.LimitReader(resp.Body, maxResponseBody))
	lines.Buffer(make([]byte, 0, 64<<10), maxEventLine)
	return &Events{ctx: ctx, provider: provider, status: resp.StatusCode, body: resp.Body, lines: lines, cancel: cancel}, resp.StatusCode, nil, nil
}

// Next returns the next event: its name ("" when the stream names none) and
// its data. io.EOF ends the stream; whether it ended where it should is for
// the provider to tell from its own last event. A failed read is a network
// error, and ctx's error is returned when the caller ended the call.
func (e *Events) Next() (name string, data []byte, err error) {
	var buf []byte
	started := false
	for e.lines.Scan() {
		line := e.lines.Bytes()
		if len(line) == 0 {
			if started {
				return name, buf, nil
			}
			continue
		}
		if line[0] == ':' {
			continue // a comment, often a keep-alive
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			name, started = string(value), true
		case "data":
			if buf != nil {
				buf = append(buf, '\n')
			}
			buf = append(buf, value...)
			started = true
		}
	}
	if err := e.lines.Err(); err != nil {
		if e.ctx.Err() != nil {
			return "", nil, e.ctx.Err()
		}
		return "", nil, &Error{Provider: e.provider, Kind: KindNetwork, Status: e.status, Cause: err}
	}
	if e.ctx.Err() != nil {
		return "", nil, e.ctx.Err()
	}
	if started {
		// The last event needs no blank line after it.
		return name, buf, nil
	}
	return "", nil, io.EOF
}

// Close ends the stream and its request.
func (e *Events) Close() {
	e.body.Close()
	e.cancel()
}
