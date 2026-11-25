package safefetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// dnsServer is a real DNS server on loopback that answers A queries from a
// table, so the fetcher resolves test names through the ordinary resolver code.
type dnsServer struct {
	conn net.PacketConn
	mu   sync.Mutex
	// answers maps a name to its addresses. When a name has several entries in
	// sequence, each query takes the next one (the last one repeats).
	answers map[string][][]string
	queries map[string]int
}

func startDNS(t *testing.T, answers map[string][][]string) *dnsServer {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &dnsServer{conn: conn, answers: answers, queries: map[string]int{}}
	t.Cleanup(func() { conn.Close() })
	go s.serve()
	return s
}

func (s *dnsServer) serve() {
	buf := make([]byte, 1500)
	for {
		n, from, err := s.conn.ReadFrom(buf)
		if err != nil {
			return
		}
		var parser dnsmessage.Parser
		header, err := parser.Start(buf[:n])
		if err != nil {
			continue
		}
		question, err := parser.Question()
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(question.Name.String(), ".")
		builder := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: header.ID, Response: true, Authoritative: true, RecursionAvailable: true})
		_ = builder.StartQuestions()
		_ = builder.Question(question)
		_ = builder.StartAnswers()
		s.mu.Lock()
		sets, known := s.answers[name]
		var addrs []string
		if known && question.Type == dnsmessage.TypeA {
			addrs = sets[min(s.queries[name], len(sets)-1)]
			s.queries[name]++
		}
		s.mu.Unlock()
		for _, addr := range addrs {
			ip := netip.MustParseAddr(addr)
			_ = builder.AResource(dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, TTL: 0}, dnsmessage.AResource{A: ip.As4()})
		}
		reply, err := builder.Finish()
		if err != nil {
			continue
		}
		if !known {
			reply[3] |= 3 // NXDOMAIN
		}
		_, _ = s.conn.WriteTo(reply, from)
	}
}

func (s *dnsServer) asked(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queries[name]
}

func (s *dnsServer) resolver() *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", s.conn.LocalAddr().String())
	}}
}

// site is a local web server. hits counts the requests that reached it.
type site struct {
	*httptest.Server
	addr netip.AddrPort
	mu   sync.Mutex
	hits int
}

func startSite(t *testing.T, handler http.HandlerFunc) *site {
	t.Helper()
	s := &site{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits++
		s.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(s.Close)
	s.addr = netip.MustParseAddrPort(s.Listener.Addr().String())
	return s
}

func (s *site) reached() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits
}

func newFetcher(dns *dnsServer, public *site) *Fetcher {
	f := New(Options{MaxFetches: 100, Timeout: 5 * time.Second, DenyHosts: []string{"dash.eno74.party"}})
	if dns != nil {
		f.resolver = dns.resolver()
	}
	if public != nil {
		// The local server stands in for a site on the public internet.
		f.exempt = public.addr
	}
	return f
}

func get(f *Fetcher, url string) (*Response, error) {
	return f.Get(context.Background(), url, 1<<20)
}

func mustBlock(t *testing.T, f *Fetcher, url string) {
	t.Helper()
	resp, err := get(f, url)
	if !errors.Is(err, ErrBlocked) {
		t.Errorf("%s: got response %v, err %v; want ErrBlocked", url, resp != nil, err)
	}
}

func TestPublicAddressClassification(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34":        true,
		"8.8.8.8":              true,
		"2606:4700:4700::1111": true,
		"127.0.0.1":            false, // loopback
		"127.8.9.10":           false,
		"::1":                  false,
		"10.0.0.1":             false, // private
		"172.16.5.4":           false,
		"172.31.255.255":       false,
		"192.168.1.1":          false,
		"fd7a:115c:a1e0::1":    false, // unique local (Tailscale's IPv6 range)
		"169.254.169.254":      false, // link-local, the cloud metadata address
		"fe80::1":              false,
		"100.64.0.1":           false, // carrier-grade NAT
		"100.88.225.5":         false, // the dashboard's tailnet address
		"100.127.255.255":      false,
		"100.63.255.255":       true, // just outside the CGNAT range
		"100.128.0.0":          true,
		"0.0.0.0":              false,
		"0.1.2.3":              false,
		"224.0.0.1":            false, // multicast
		"255.255.255.255":      false,
		"240.0.0.1":            false,
		"192.0.2.1":            false, // documentation
		"198.18.0.1":           false,
		"::ffff:127.0.0.1":     false, // IPv4-mapped loopback
		"::ffff:10.0.0.1":      false,
		"::ffff:100.88.225.5":  false,
		"::ffff:93.184.216.34": true,
		"64:ff9b::7f00:1":      false, // NAT64 form of 127.0.0.1
		"2002:7f00:1::":        false, // 6to4 form of 127.0.0.1
		"::":                   false,
	} {
		if got := Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestLiteralNonPublicAddressesAreRefused(t *testing.T) {
	// A server on loopback that must never be reached.
	internal := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "internal secret") })
	// The test's own DNS server, with no names: nothing here needs a lookup to
	// be refused, and the odd spellings below must not go out to a real resolver.
	f := newFetcher(startDNS(t, map[string][][]string{}), nil)
	for _, url := range []string{
		internal.URL + "/",                // loopback on its real port
		"http://127.0.0.1/",               // loopback
		"http://[::1]/",                   //
		"http://[::ffff:127.0.0.1]/",      // IPv4-mapped
		"http://10.0.0.1/",                // private
		"http://172.16.0.1/",              //
		"http://192.168.0.1/",             //
		"http://169.254.169.254/latest/",  // link-local metadata service
		"http://100.88.225.5/",            // CGNAT: the dashboard
		"http://100.88.225.5:8090/api/",   // ... on its real port
		"http://100.64.0.1/",              //
		"http://[fd7a:115c:a1e0::1]/",     // unique local
		"http://[fe80::1]/",               // link-local
		"http://0.0.0.0/",                 //
		"https://127.0.0.1/",              //
		"http://93.184.216.34:22/",        // public address, port that is not web
		"http://93.184.216.34:8080/",      //
		"ftp://93.184.216.34/",            // scheme
		"file:///etc/passwd",              //
		"gopher://93.184.216.34/",         //
		"http://user:pass@93.184.216.34/", // credentials
		"http://dash.eno74.party/",        // denied by name
		"https://DASH.eno74.party./api/x", // ... however it is spelled
		"http:///nohost",                  //
		"javascript:alert(1)",             //
		"",                                //
	} {
		mustBlock(t, f, url)
	}
	// Spellings of loopback that some resolvers accept as addresses. Whether the
	// resolver turns them into 127.0.0.1 (refused) or finds no such host, nothing
	// may be fetched.
	for _, url := range []string{"http://127.1/", "http://2130706433/", "http://0x7f000001/", "http://0177.0.0.1/", internal.URL[:7] + "2130706433:" + fmt.Sprint(internal.addr.Port()) + "/"} {
		if resp, err := get(f, url); err == nil {
			t.Errorf("%s was fetched: %d", url, resp.Status)
		}
	}
	if internal.reached() != 0 {
		t.Fatalf("the internal server received %d requests", internal.reached())
	}
}

// "localhost" is resolved by the system resolver for real.
func TestLocalhostByNameIsRefused(t *testing.T) {
	internal := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "internal secret") })
	f := newFetcher(nil, nil)
	mustBlock(t, f, "http://localhost/")
	mustBlock(t, f, fmt.Sprintf("http://localhost:%d/", internal.addr.Port()))
	if internal.reached() != 0 {
		t.Fatalf("the internal server received %d requests", internal.reached())
	}
}

func TestNameResolvingToANonPublicAddressIsRefused(t *testing.T) {
	internal := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "internal secret") })
	dns := startDNS(t, map[string][][]string{
		"loopback.test":  {{"127.0.0.1"}},
		"private.test":   {{"10.1.2.3"}},
		"cgnat.test":     {{"100.88.225.5"}},
		"linklocal.test": {{"169.254.169.254"}},
		// One public answer and one internal answer: refused as a whole, whichever comes first.
		"mixed.test":  {{"93.184.216.34", "127.0.0.1"}},
		"mixed2.test": {{"127.0.0.1", "93.184.216.34"}},
	})
	f := newFetcher(dns, nil)
	for _, name := range []string{"loopback.test", "private.test", "cgnat.test", "linklocal.test", "mixed.test", "mixed2.test"} {
		mustBlock(t, f, "http://"+name+"/")
		if dns.asked(name) == 0 {
			t.Errorf("%s was never looked up: the refusal did not come from resolution", name)
		}
	}
	// On the internal server's own port, by a name that points at loopback.
	f.exempt = netip.AddrPortFrom(netip.MustParseAddr("192.0.2.1"), internal.addr.Port()) // lets the port through, not the address
	mustBlock(t, f, fmt.Sprintf("http://loopback.test:%d/", internal.addr.Port()))
	if internal.reached() != 0 {
		t.Fatalf("the internal server received %d requests", internal.reached())
	}
}

func TestPublicSiteIsFetched(t *testing.T) {
	public := startSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("the fetcher sent credentials: %v", r.Header)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<h1>Contest 2026</h1>")
	})
	dns := startDNS(t, map[string][][]string{"contest.test": {{"127.0.0.1"}}})
	f := newFetcher(dns, public)
	resp, err := get(f, fmt.Sprintf("http://contest.test:%d/notice#top", public.addr.Port()))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 || string(resp.Body) != "<h1>Contest 2026</h1>" || resp.ContentType != "text/html; charset=utf-8" || resp.Truncated {
		t.Fatalf("response: %+v", resp)
	}
	if want := fmt.Sprintf("http://contest.test:%d/notice", public.addr.Port()); resp.URL != want || fmt.Sprint(f.Fetched()) != "["+want+"]" {
		t.Fatalf("final URL %q, fetched %v", resp.URL, f.Fetched())
	}
}

// The check is repeated for every hop: a public page that redirects inward
// must not get the fetcher to follow.
func TestRedirectToANonPublicAddressIsRefused(t *testing.T) {
	internal := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "internal secret") })
	var target string
	public := startSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hop" {
			http.Redirect(w, r, "/redirect", http.StatusFound)
			return
		}
		http.Redirect(w, r, target, http.StatusFound)
	})
	dns := startDNS(t, map[string][][]string{
		"contest.test":   {{"127.0.0.1"}},
		"internal.test":  {{"10.9.8.7"}},
		"dashboard.test": {{"100.88.225.5"}},
	})
	f := newFetcher(dns, public)
	start := fmt.Sprintf("http://contest.test:%d/redirect", public.addr.Port())
	for _, to := range []string{
		internal.URL + "/secret", // loopback, another port
		fmt.Sprintf("http://127.0.0.1:%d/secret", internal.addr.Port()), //
		"http://127.0.0.1/",                            //
		"http://10.0.0.1/",                             // private
		"http://100.88.225.5:8090/api/runner/contests", // the dashboard on the tailnet
		"http://100.88.225.5/",                         //
		"http://internal.test/",                        // a name that resolves to a private address
		"http://dashboard.test/",                       // a name that resolves into CGNAT
		"http://169.254.169.254/",                      //
		"file:///etc/passwd",                           // scheme change
		"http://dash.eno74.party/",                     // denied by name
	} {
		target = to
		before := public.reached()
		mustBlock(t, f, start)
		if public.reached() != before+1 {
			t.Errorf("redirect to %s: the public page was fetched %d times", to, public.reached()-before)
		}
	}
	// Two hops: public → public → internal.
	target = internal.URL + "/secret"
	mustBlock(t, f, fmt.Sprintf("http://contest.test:%d/hop", public.addr.Port()))
	if internal.reached() != 0 {
		t.Fatalf("the internal server received %d requests", internal.reached())
	}
}

func TestRedirectLoopIsStopped(t *testing.T) {
	public := startSite(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Path+"x", http.StatusFound) })
	f := newFetcher(nil, public)
	mustBlock(t, f, public.URL+"/")
	if public.reached() != maxRedirects+1 {
		t.Fatalf("%d requests before giving up, want %d", public.reached(), maxRedirects+1)
	}
}

// DNS rebinding: the name answers with a public address when it is checked and
// with an internal one when asked again. The fetcher resolves once and
// connects to the address it checked.
func TestConnectionGoesToTheAddressThatWasChecked(t *testing.T) {
	internal := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "internal secret") })
	public := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "public page") })
	dns := startDNS(t, map[string][][]string{"rebind.test": {{"127.0.0.1"}, {"10.6.6.6"}}})
	f := newFetcher(dns, public)
	url := fmt.Sprintf("http://rebind.test:%d/", public.addr.Port())
	resp, err := get(f, url)
	if err != nil || string(resp.Body) != "public page" {
		t.Fatalf("first fetch: %v %v", resp, err)
	}
	if n := dns.asked("rebind.test"); n != 1 {
		t.Fatalf("the name was looked up %d times for one connection", n)
	}
	// The next fetch looks the name up again, gets the internal address, and is refused.
	mustBlock(t, f, url)
	if internal.reached() != 0 || public.reached() != 1 {
		t.Fatalf("internal reached %d times, public %d", internal.reached(), public.reached())
	}
}

func TestResponseSizeIsCapped(t *testing.T) {
	public := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, strings.Repeat("x", 5000)) })
	f := newFetcher(nil, public)
	resp, err := f.Get(context.Background(), public.URL, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Body) != 1000 || !resp.Truncated {
		t.Fatalf("%d bytes, truncated=%v", len(resp.Body), resp.Truncated)
	}
}

func TestSlowResponseIsAbandoned(t *testing.T) {
	release := make(chan struct{})
	public := startSite(t, func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	f := New(Options{MaxFetches: 5, Timeout: 300 * time.Millisecond})
	f.exempt = public.addr
	start := time.Now()
	if _, err := get(f, public.URL); err == nil {
		t.Fatal("a response that never ends was accepted")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("gave up after %v", elapsed)
	}
}

func TestFetchesPerJobAreCapped(t *testing.T) {
	public := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") })
	f := New(Options{MaxFetches: 3, Timeout: 5 * time.Second})
	f.exempt = public.addr
	if _, err := get(f, public.URL); err != nil {
		t.Fatal(err)
	}
	// Refused URLs use up the budget as well, so a job cannot probe without end.
	mustBlock(t, f, "http://10.0.0.1/")
	mustBlock(t, f, "http://127.0.0.1/")
	if _, err := get(f, public.URL); !errors.Is(err, ErrBudget) {
		t.Fatalf("fourth fetch: %v", err)
	}
	if public.reached() != 1 {
		t.Fatalf("public reached %d times", public.reached())
	}
}

func TestEnvironmentProxyIsIgnored(t *testing.T) {
	proxy := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "from the proxy") })
	public := startSite(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "direct") })
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)
	f := newFetcher(nil, public)
	resp, err := get(f, public.URL)
	if err != nil || string(resp.Body) != "direct" || proxy.reached() != 0 {
		t.Fatalf("resp=%v err=%v proxy reached %d times", resp, err, proxy.reached())
	}
}
