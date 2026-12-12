package lms

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The server reads an LMS at an address a student typed, so every connection
// it opens is checked where it is made, after the name was resolved: only to
// a public address, on the web's ports. A name that resolves to the server's
// own network (or is changed to after the check, DNS rebinding) is refused
// by the dialer, which sees the address actually dialed.

// ErrPrivate is a connection refused because it would reach a non-public
// address or port.
var ErrPrivate = errors.New("lms: not a public web address")

// publicAddr says whether a connection to addr may be opened.
func publicAddr(addr netip.AddrPort) bool {
	if p := addr.Port(); p != 443 && p != 80 {
		return false
	}
	ip := addr.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range nonPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// nonPublic are ranges IsGlobalUnicast lets through that no school serves an
// LMS from: shared address space (carrier NAT, the tailnet), benchmarking,
// documentation and the IPv6 translation and tunnel ranges that embed an
// IPv4 address.
var nonPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2001::/32", "2001:db8::/32", "2002::/16",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func controlPublic(_, address string, _ syscall.RawConn) error {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || !publicAddr(addr) {
		return ErrPrivate
	}
	return nil
}

// PublicTransport is the transport of a client made without one: it connects
// only to public addresses on ports 80 and 443, and through no proxy.
func PublicTransport() http.RoundTripper { return publicTransport }

var publicTransport = func() *http.Transport {
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second, Control: controlPublic}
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
