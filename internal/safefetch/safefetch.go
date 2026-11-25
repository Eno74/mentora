// Package safefetch gets pages from the public web for a job whose URLs are
// chosen by a model or found in pages written by strangers.
//
// Such a URL can aim at the machine itself, the local network or the tailnet
// (server-side request forgery). The fetcher therefore:
//   - takes http and https only, on their default ports, with no credentials
//     in the URL;
//   - resolves the host itself and refuses unless every address it resolves to
//     is a public one, then connects to exactly the address it checked, so a
//     name cannot answer "public" to the check and "private" to the connection;
//   - does the same again for every redirect;
//   - bounds the size and time of each response and the number of fetches of
//     a job.
package safefetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	// ErrBlocked: the URL, or something it redirected to, is not a public web address.
	ErrBlocked = errors.New("safefetch: address not allowed")
	// ErrBudget: the job has used all its fetches.
	ErrBudget = errors.New("safefetch: fetch limit of this job reached")
)

const maxRedirects = 5

// Options configure a Fetcher. MaxFetches and Timeout must be positive.
type Options struct {
	// MaxFetches is how many times Get may be called on this Fetcher. A
	// refused URL counts too: probing is bounded like fetching.
	MaxFetches int
	// Timeout covers one Get entirely: lookup, connection, redirects, body.
	Timeout time.Duration
	// DenyHosts are host names never fetched whatever they resolve to, for
	// services of the operator's own that are reachable on a public name.
	DenyHosts []string
}

// Fetcher fetches for one job. Make a new one per job; its fetch count is the
// job's budget.
type Fetcher struct {
	opts     Options
	deny     map[string]bool
	resolver *net.Resolver
	client   *http.Client
	// exempt, when set, names one address that is treated as public although
	// it is not. Tests point it at their local server; a dev build can (see
	// dev.go). Nothing in a normal build sets it.
	exempt netip.AddrPort

	mu    sync.Mutex
	count int
	urls  []string // final URLs of the fetches that returned a response
}

// New returns a fetcher with its own HTTP client: no proxy, no cookies, no
// connection reuse, so every request is a fresh, checked connection.
func New(opts Options) *Fetcher {
	f := &Fetcher{opts: opts, deny: map[string]bool{}, resolver: net.DefaultResolver}
	for _, host := range opts.DenyHosts {
		f.deny[normalizeHost(host)] = true
	}
	f.client = &http.Client{
		Transport: &http.Transport{
			Proxy:                  nil, // an environment proxy would connect on the fetcher's behalf, unchecked
			DialContext:            f.dial,
			DisableKeepAlives:      true,
			TLSHandshakeTimeout:    10 * time.Second,
			ResponseHeaderTimeout:  15 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("%w: more than %d redirects", ErrBlocked, maxRedirects)
			}
			// The connection to the new host goes through dial and is checked
			// there; scheme, port and host name are checked here.
			return f.checkURL(req.URL)
		},
	}
	return f
}

// Response is a fetched resource.
type Response struct {
	URL         string // after redirects
	Status      int
	ContentType string // the Content-Type header as sent
	Body        []byte
	// Truncated is set when the body was longer than the limit given to Get
	// and Body holds only its beginning.
	Truncated bool
}

// Get fetches rawURL and reads at most maxBytes of the body.
func (f *Fetcher) Get(ctx context.Context, rawURL string, maxBytes int64) (*Response, error) {
	f.mu.Lock()
	if f.count >= f.opts.MaxFetches {
		f.mu.Unlock()
		return nil, ErrBudget
	}
	f.count++
	f.mu.Unlock()

	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("%w: not a URL", ErrBlocked)
	}
	if err := f.checkURL(u); err != nil {
		return nil, err
	}
	u.Fragment = ""
	ctx, cancel := context.WithTimeout(ctx, f.opts.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: not a URL", ErrBlocked)
	}
	req.Header.Set("User-Agent", "harness-contest-runner/1 (personal reader; fetches a page once)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/pdf,text/plain,image/*;q=0.8,*/*;q=0.5")
	resp, err := f.client.Do(req)
	if err != nil {
		// url.Error wraps what CheckRedirect and dial returned.
		if errors.Is(err, ErrBlocked) {
			var inner *url.Error
			if errors.As(err, &inner) {
				return nil, inner.Err
			}
		}
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	out := &Response{URL: resp.Request.URL.String(), Status: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), Body: body}
	if int64(len(body)) > maxBytes {
		out.Body, out.Truncated = body[:maxBytes], true
	}
	f.mu.Lock()
	f.urls = append(f.urls, out.URL)
	f.mu.Unlock()
	return out, nil
}

// Fetched returns the final URLs of the fetches that got a response, in order.
func (f *Fetcher) Fetched() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.urls...)
}

func normalizeHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

// checkURL applies the rules that can be read off a URL.
func (f *Fetcher) checkURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: only http and https", ErrBlocked)
	}
	if u.User != nil {
		return fmt.Errorf("%w: credentials in the URL", ErrBlocked)
	}
	host := normalizeHost(u.Hostname())
	if host == "" {
		return fmt.Errorf("%w: no host", ErrBlocked)
	}
	if f.deny[host] {
		return fmt.Errorf("%w: this host is off limits", ErrBlocked)
	}
	// The exempt address may sit on any port; which host may use that port is
	// decided in dial, by the address the host resolves to.
	exemptPort := ""
	if f.exempt.IsValid() {
		exemptPort = fmt.Sprint(f.exempt.Port())
	}
	if port := u.Port(); port != "" && port != "80" && port != "443" && port != exemptPort {
		return fmt.Errorf("%w: only ports 80 and 443", ErrBlocked)
	}
	return nil
}

// dial resolves the host, refuses unless every address is public, and connects
// to one of the addresses it just checked.
func (f *Fetcher) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("%w: bad address", ErrBlocked)
	}
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		addrs, err = f.resolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: host has no address", ErrBlocked)
	}
	// All of them, not just the one that will be used: a name that mixes public
	// and private answers is hostile or broken either way.
	targets := make([]netip.AddrPort, len(addrs))
	for i, ip := range addrs {
		target, err := netip.ParseAddrPort(net.JoinHostPort(ip.Unmap().WithZone("").String(), port))
		if err != nil {
			return nil, fmt.Errorf("%w: bad address", ErrBlocked)
		}
		if ip.Zone() != "" || !f.allowed(target) {
			return nil, fmt.Errorf("%w: the host resolves to an address that is not public", ErrBlocked)
		}
		targets[i] = target
	}
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		// The last word: whatever address the socket is about to connect to.
		Control: func(_, sockAddr string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(sockAddr)
			if err != nil || !f.allowed(netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())) {
				return fmt.Errorf("%w: connection to an address that is not public", ErrBlocked)
			}
			return nil
		},
	}
	var lastErr error
	for _, target := range targets {
		conn, err := dialer.DialContext(ctx, network, target.String())
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func (f *Fetcher) allowed(target netip.AddrPort) bool {
	if f.exempt.IsValid() && target == f.exempt {
		return true
	}
	return Public(target.Addr())
}

// blocked are the ranges that are not the public internet and that the
// standard library's predicates do not already cover.
var blocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",       // "this network"
		"100.64.0.0/10",   // carrier-grade NAT; Tailscale addresses live here
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // documentation
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // documentation
		"203.0.113.0/24",  // documentation
		"240.0.0.0/4",     // reserved, broadcast
		"64:ff9b::/96",    // NAT64: an IPv4 address in disguise
		"64:ff9b:1::/48",  // local-use NAT64
		"100::/64",        // discard
		"2001::/32",       // Teredo: an IPv4 address in disguise
		"2001:db8::/32",   // documentation
		"2002::/16",       // 6to4: an IPv4 address in disguise
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Public reports whether ip is an address on the public internet: not
// loopback, private, link-local, carrier-grade NAT, multicast, unspecified or
// otherwise reserved.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	for _, prefix := range blocked {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
