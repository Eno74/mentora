package lms

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"harness/internal/publicnet"
)

// The server reads an LMS at an address a student typed, so every connection
// it opens is checked where it is made (package publicnet).

// ErrPrivate is a connection refused because it would reach a non-public
// address or port.
var ErrPrivate = errors.New("lms: not a public web address")

// PublicTransport is the transport of a client made without one: it connects
// only to public addresses on ports 80 and 443, and through no proxy.
func PublicTransport() http.RoundTripper { return publicTransport }

var publicTransport = func() *http.Transport {
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second, Control: publicnet.Control(ErrPrivate)}
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          50,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}()

// HostLimiter spaces the requests of every client that shares it, per host,
// so many students of one school syncing at once still load its server
// lightly.
type HostLimiter struct {
	gap  time.Duration
	mu   sync.Mutex
	next map[string]time.Time
}

// NewHostLimiter returns a limiter that lets at most one request per gap go
// to a host.
func NewHostLimiter(gap time.Duration) *HostLimiter {
	return &HostLimiter{gap: gap, next: map[string]time.Time{}}
}

// Wait returns when a request to host may go, or when ctx ends.
func (h *HostLimiter) Wait(ctx context.Context, host string) error {
	if h == nil {
		return ctx.Err()
	}
	host = strings.ToLower(host)
	h.mu.Lock()
	now := time.Now()
	at := h.next[host]
	if at.Before(now) {
		at = now
	}
	h.next[host] = at.Add(h.gap)
	// Forget hosts nobody asked for in a while, so the map stays small.
	if len(h.next) > 1000 {
		for k, t := range h.next {
			if t.Before(now) {
				delete(h.next, k)
			}
		}
	}
	h.mu.Unlock()
	return sleep(ctx, time.Until(at))
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
