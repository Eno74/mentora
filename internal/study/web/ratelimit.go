package web

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// rateLimiterMaxKeys bounds memory; when reached, expired windows are dropped first.
const rateLimiterMaxKeys = 10000

// rateLimiter allows at most limit events per key per fixed window. It lives
// in memory, so a restart resets it.
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	now    func() time.Time
	hits   map[string]rateWindow
}

type rateWindow struct {
	start time.Time
	n     int
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, now: time.Now, hits: map[string]rateWindow{}}
}

// allow records one event for key and reports whether it is within the limit
// and, if not, how long until the window resets.
func (l *rateLimiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w, ok := l.hits[key]
	if !ok || now.Sub(w.start) >= l.window {
		if !ok && len(l.hits) >= rateLimiterMaxKeys {
			for k, old := range l.hits {
				if now.Sub(old.start) >= l.window {
					delete(l.hits, k)
				}
			}
			if len(l.hits) >= rateLimiterMaxKeys {
				// Every slot is live: unknown clients share one bucket rather than grow the map.
				key = ""
				if w, ok = l.hits[key]; ok && now.Sub(w.start) < l.window {
					return l.count(key, w, now)
				}
			}
		}
		w = rateWindow{start: now}
	}
	return l.count(key, w, now)
}

func (l *rateLimiter) count(key string, w rateWindow, now time.Time) (bool, time.Duration) {
	if w.n >= l.limit {
		return false, w.start.Add(l.window).Sub(now)
	}
	w.n++
	l.hits[key] = w
	return true, 0
}

func tooMany(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again later.")
}

// limited answers 429 once the client's window is used up.
func limited(l *rateLimiter, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := l.allow(clientIP(r)); !ok {
			tooMany(w, wait)
			return
		}
		h(w, r)
	}
}

// clientIP is the address a request is limited by. The service listens on
// loopback behind a tunnel that runs on the same host, so the tunnel's
// CF-Connecting-IP is trusted only on connections from loopback; any other
// peer is identified by its socket address.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if cf := r.Header.Get("CF-Connecting-IP"); cf != "" && isLoopback(host) {
		if ip := net.ParseIP(cf); ip != nil {
			return ip.String()
		}
	}
	return host
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
