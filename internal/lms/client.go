package lms

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/html/charset"
)

// Limits of the client.
const (
	// DefaultInterval is the least time between two requests to the LMS.
	DefaultInterval = time.Second
	// MaxPage is the largest page or API answer read.
	MaxPage = 4 << 20
	// maxRedirects bounds the redirects of one request.
	maxRedirects = 5
	// requestTimeout bounds one page; a download gets downloadTimeout.
	requestTimeout  = 30 * time.Second
	downloadTimeout = 3 * time.Minute
	userAgent       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36 Mentora"
)

// Cookie is a cookie of the student's sign-in, as the app's login window
// hands it over.
type Cookie struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Secure   bool   `json:"secure"`
	HTTPOnly bool   `json:"http_only"`
	Expires  int64  `json:"expires"` // Unix seconds; 0 for a session cookie
}

// Session is what a client signs in with: cookies of the LMS's host, or a
// Canvas access token.
type Session struct {
	Cookies []Cookie `json:"cookies,omitempty"`
	Token   string   `json:"token,omitempty"`
}

// Options of a client.
type Options struct {
	// Transport sends the requests; nil is http.DefaultTransport.
	Transport http.RoundTripper
	// Interval is the least time between two requests; 0 is DefaultInterval,
	// negative is none (tests).
	Interval time.Duration
}

// Client sends the requests of one session to one LMS. It refuses anything
// that is not a GET to the LMS's host, except the POSTs its adapter names,
// and any address that names an action that changes something.
type Client struct {
	base      *url.URL
	http      *http.Client
	token     string
	interval  time.Duration
	readPosts map[string]bool // paths an adapter POSTs to read a list
	// anyDownloadHost lets a download follow a redirect to another host (a
	// Canvas file is served from a storage host). Cookies never go there:
	// the jar holds the LMS's only, and the token is not forwarded.
	anyDownloadHost bool

	mu   sync.Mutex
	last time.Time
}

// NewClient returns a client of the LMS at base (its scheme and host count;
// the path is the starting page) with the session's cookies of that host.
func NewClient(base string, s Session, o Options) (*Client, error) {
	u, err := ParseBase(base)
	if err != nil {
		return nil, err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	var cookies []*http.Cookie
	for _, c := range s.Cookies {
		if !domainMatch(u.Hostname(), c.Domain) || c.Name == "" {
			continue
		}
		hc := &http.Cookie{Name: c.Name, Value: c.Value, Path: c.Path, Secure: c.Secure, HttpOnly: c.HTTPOnly}
		if c.Domain != "" && !strings.EqualFold(strings.TrimPrefix(c.Domain, "."), u.Hostname()) {
			hc.Domain = c.Domain
		}
		if hc.Path == "" {
			hc.Path = "/"
		}
		if c.Expires > 0 {
			hc.Expires = time.Unix(c.Expires, 0)
		}
		cookies = append(cookies, hc)
	}
	jar.SetCookies(&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"}, cookies)
	interval := o.Interval
	if interval == 0 {
		interval = DefaultInterval
	}
	transport := o.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	c := &Client{base: u, token: s.Token, interval: interval}
	c.http = &http.Client{Transport: transport, Jar: jar, CheckRedirect: c.redirect}
	return c, nil
}

// ParseBase checks the address of an LMS: http or https with a host, no user
// part.
func ParseBase(base string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("%w: not an http(s) address of a host", ErrBlocked)
	}
	u.Fragment = ""
	return u, nil
}

// Base returns the LMS's address the client was made with.
func (c *Client) Base() *url.URL { u := *c.base; return &u }

// Host is the LMS's host name.
func (c *Client) Host() string { return c.base.Hostname() }

// domainMatch says whether a cookie of domain is sent to host.
func domainMatch(host, domain string) bool {
	domain = strings.ToLower(strings.TrimPrefix(domain, "."))
	host = strings.ToLower(host)
	return domain == "" || host == domain || strings.HasSuffix(host, "."+domain)
}

// Page is an answer of the LMS.
type Page struct {
	URL  *url.URL // after redirects
	Type string   // media type, without parameters
	Body []byte   // UTF-8 for HTML and text
	// Header of the answer (Link for paging, Content-Disposition).
	Header http.Header
}

// StatusError is an answer with a status that is not 2xx.
type StatusError struct {
	Status int
	Path   string // without the query, which may hold a student number
}

func (e *StatusError) Error() string { return fmt.Sprintf("lms: %s: status %d", e.Path, e.Status) }

// IsStatus reports whether err is an answer with one of the statuses.
func IsStatus(err error, statuses ...int) bool {
	var s *StatusError
	if !errors.As(err, &s) {
		return false
	}
	for _, status := range statuses {
		if s.Status == status {
			return true
		}
	}
	return false
}

// Resolve makes ref absolute against the LMS's address.
func (c *Client) Resolve(ref string) (*url.URL, error) {
	r, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return nil, fmt.Errorf("%w: not an address", ErrBlocked)
	}
	return c.base.ResolveReference(r), nil
}

// blockedWords are words of an address that name an action changing
// something on the LMS, or recording the student's activity there. A
// request whose path or query holds one is never sent.
var blockedWords = map[string]bool{
	"logout": true, "logoff": true, "signout": true, "delete": true, "del": true, "remove": true,
	"submit": true, "save": true, "write": true, "insert": true, "update": true, "modify": true,
	"edit": true, "register": true, "enroll": true, "unenroll": true, "enrol": true, "unenrol": true, "cancel": true, "drop": true,
	"apply": true, "upload": true, "attend": true, "attendance": true, "vote": true, "reply": true,
	"comment": true, "create": true, "destroy": true, "send": true, "learning": true,
	"progress": true, "complete": true, "mark": true,
}

// blockedPaths are parts of an ILOS address that record a student's study
// time when opened (watching an online lecture counts towards attendance).
var blockedPaths = []string{"online_view", "online_learning", "view_navi", "navi_"}

// words splits an address part into lower-case words: at every character
// that is not a letter or digit, and where a lower-case letter is followed by
// an upper-case one (deleteArticle → delete, article).
func words(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	var prev rune
	for _, r := range s {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
		case unicode.IsUpper(r) && unicode.IsLower(prev):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
		prev = r
	}
	flush()
	return out
}

// allowed says why u may not be requested, or nil. host is the host the
// request may go to; "" means the LMS's.
func (c *Client) allowed(u *url.URL, download bool) error {
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("%w: only http(s)", ErrBlocked)
	}
	if u.User != nil {
		return fmt.Errorf("%w: an address with a user part", ErrBlocked)
	}
	if !strings.EqualFold(u.Hostname(), c.base.Hostname()) || u.Port() != c.base.Port() {
		if !(download && c.anyDownloadHost && u.Scheme == "https") {
			return fmt.Errorf("%w: %s is not the school's LMS (%s)", ErrBlocked, u.Hostname(), c.base.Hostname())
		}
	}
	lower := strings.ToLower(u.EscapedPath() + "?" + u.RawQuery)
	for _, p := range blockedPaths {
		if strings.Contains(lower, p) {
			return fmt.Errorf("%w: %s records study activity", ErrBlocked, u.Path)
		}
	}
	unescaped, _ := url.QueryUnescape(u.RawQuery)
	for _, w := range append(words(u.Path), words(unescaped)...) {
		if blockedWords[w] {
			return fmt.Errorf("%w: %s names an action (%q) that changes something", ErrBlocked, u.Path, w)
		}
	}
	return nil
}

type downloadKey struct{}

func (c *Client) redirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("%w: too many redirects", ErrBlocked)
	}
	download, _ := req.Context().Value(downloadKey{}).(bool)
	if err := c.allowed(req.URL, download); err != nil {
		return err
	}
	// A redirect is a GET (303, or 301/302 after a POST); a 307/308 would
	// send a POST again, which only an adapter's own list request may be.
	if req.Method != http.MethodGet {
		if req.Method != http.MethodPost || !c.readPosts[req.URL.Path] {
			return fmt.Errorf("%w: a redirect that repeats a %s", ErrBlocked, req.Method)
		}
	}
	if c.token != "" && !strings.EqualFold(req.URL.Host, c.base.Host) {
		req.Header.Del("Authorization")
	}
	return nil
}

// wait keeps the requests at least the interval apart.
func (c *Client) wait(ctx context.Context) error {
	if c.interval < 0 {
		return ctx.Err()
	}
	c.mu.Lock()
	next := c.last.Add(c.interval)
	now := time.Now()
	if next.Before(now) {
		next = now
	}
	c.last = next
	c.mu.Unlock()
	if d := time.Until(next); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return ctx.Err()
}

func (c *Client) do(ctx context.Context, method, ref string, form url.Values, download bool) (*http.Response, context.CancelFunc, error) {
	u, err := c.Resolve(ref)
	if err != nil {
		return nil, nil, err
	}
	if err := c.allowed(u, download); err != nil {
		return nil, nil, err
	}
	if method == http.MethodPost && !c.readPosts[u.Path] {
		return nil, nil, fmt.Errorf("%w: POST %s", ErrBlocked, u.Path)
	}
	if method != http.MethodGet && method != http.MethodPost {
		return nil, nil, fmt.Errorf("%w: %s", ErrBlocked, method)
	}
	if err := c.wait(ctx); err != nil {
		return nil, nil, err
	}
	timeout := requestTimeout
	if download {
		timeout = downloadTimeout
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, downloadKey{}, download), timeout)
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "ko-KR,ko;q=0.9,en;q=0.8")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		cancel()
		// The transport's error names the full address; these do not.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		if errors.Is(err, ErrBlocked) {
			return nil, nil, err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, fmt.Errorf("lms: %s: timed out", u.Path)
		}
		return nil, nil, fmt.Errorf("lms: %s: %w", u.Path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		cancel()
		return nil, nil, &StatusError{Status: resp.StatusCode, Path: resp.Request.URL.Path}
	}
	return resp, cancel, nil
}

// Get reads a page of the LMS.
func (c *Client) Get(ctx context.Context, ref string) (*Page, error) {
	return c.page(ctx, http.MethodGet, ref, nil)
}

// post reads a list an adapter of this package can only get by POST. path
// must be one the adapter named in readPosts.
func (c *Client) post(ctx context.Context, path string, form url.Values) (*Page, error) {
	return c.page(ctx, http.MethodPost, path, form)
}

func (c *Client) page(ctx context.Context, method, ref string, form url.Values) (*Page, error) {
	resp, cancel, err := c.do(ctx, method, ref, form, false)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxPage+1))
	if err != nil {
		return nil, fmt.Errorf("lms: %s: %w", resp.Request.URL.Path, err)
	}
	if len(raw) > MaxPage {
		return nil, fmt.Errorf("%w: %s", ErrTooLarge, resp.Request.URL.Path)
	}
	ctype := resp.Header.Get("Content-Type")
	media, _, _ := mime.ParseMediaType(ctype)
	body := raw
	if media == "" || strings.HasPrefix(media, "text/") || strings.Contains(media, "html") {
		// Korean school sites still serve EUC-KR pages; everything after
		// this point reads UTF-8.
		if r, err := charset.NewReader(bytes.NewReader(raw), ctype); err == nil {
			if utf, err := io.ReadAll(r); err == nil {
				body = utf
			}
		}
	}
	return &Page{URL: resp.Request.URL, Type: media, Body: body, Header: resp.Header}, nil
}

// Download is a file read from the LMS.
type Download struct {
	Name string // from Content-Disposition, or the last part of the address
	Type string
	Data []byte
}

// Download reads a file of at most limit bytes; a larger one is ErrTooLarge.
func (c *Client) Download(ctx context.Context, ref string, limit int64) (Download, error) {
	resp, cancel, err := c.do(ctx, http.MethodGet, ref, nil, true)
	if err != nil {
		return Download{}, err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.ContentLength > limit {
		return Download{}, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return Download{}, fmt.Errorf("lms: download: %w", err)
	}
	if int64(len(data)) > limit {
		return Download{}, ErrTooLarge
	}
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	name := dispositionName(resp.Header.Get("Content-Disposition"))
	if name == "" {
		name = path.Base(resp.Request.URL.Path)
	}
	return Download{Name: name, Type: media, Data: data}, nil
}

// dispositionName is the file name of a Content-Disposition header. Korean
// servers often send the name's UTF-8 or EUC-KR bytes raw or percent-encoded
// in filename=; both are decoded.
func dispositionName(header string) string {
	if header == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(header)
	if err == nil && params["filename"] != "" {
		return decodeName(params["filename"])
	}
	// A header Go's parser refuses (raw bytes in it): take filename= by hand.
	lower := strings.ToLower(header)
	i := strings.Index(lower, "filename=")
	if i < 0 {
		return ""
	}
	v := strings.TrimSpace(header[i+len("filename="):])
	if j := strings.IndexByte(v, ';'); j >= 0 {
		v = v[:j]
	}
	return decodeName(strings.Trim(v, `"`))
}

func decodeName(v string) string {
	if u, err := url.PathUnescape(v); err == nil {
		v = u
	}
	if !isUTF8(v) {
		// Bytes Go read as Latin-1, or EUC-KR.
		raw := []byte(v)
		if r, err := charset.NewReaderLabel("euc-kr", bytes.NewReader(raw)); err == nil {
			if b, err := io.ReadAll(r); err == nil {
				v = string(b)
			}
		}
	}
	return path.Base(strings.ReplaceAll(v, `\`, "/"))
}

func isUTF8(s string) bool {
	for _, r := range s {
		if r == unicode.ReplacementChar {
			return false
		}
	}
	return true
}
