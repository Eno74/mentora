// Package llmtest lets tests run the real providers against a local server.
// Providers take no URL, so the test client reroutes their fixed endpoints.
package llmtest

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"

	"harness/internal/llm"
)

// Route sends every request to a test server and remembers where each one was
// originally going.
type Route struct {
	target *url.URL
	mu     sync.Mutex
	urls   []string
}

func (r *Route) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.urls = append(r.urls, req.URL.String())
	r.mu.Unlock()
	clone := req.Clone(req.Context())
	clone.URL.Scheme, clone.URL.Host = r.target.Scheme, r.target.Host
	clone.Host = ""
	return http.DefaultTransport.RoundTrip(clone)
}

// URLs returns the URLs the provider asked for, in order.
func (r *Route) URLs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.urls...)
}

// Client returns the production HTTP client (same redirect policy) with its
// transport rerouted to srv.
func Client(srv *httptest.Server) (*http.Client, *Route) {
	target, err := url.Parse(srv.URL)
	if err != nil {
		panic(err)
	}
	route := &Route{target: target}
	client := llm.NewHTTPClient()
	client.Transport = route
	return client, route
}
