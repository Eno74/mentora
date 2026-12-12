package lms_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"harness/internal/lms"
	"harness/internal/lms/lmstest"
)

func loopback() lms.Options { return lms.Options{Interval: -1, Transport: http.DefaultTransport} }

func TestILOSLogin(t *testing.T) {
	site := lmstest.NewILOS(nil, nil)
	defer site.Close()
	ctx := context.Background()
	base := site.URL + "/ilos/main/main_form.acl"

	_, err := lms.Login(ctx, base, "ilos", lms.Account{User: site.User, Password: "wrong"}, loopback())
	if !errors.Is(err, lms.ErrBadLogin) {
		t.Fatalf("a wrong password: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "wrong") {
		t.Errorf("the error names the password: %v", err)
	}

	site.Reset()
	s, err := lms.Login(ctx, base, "ilos", lms.Account{User: site.User, Password: site.Password}, loopback())
	if err != nil {
		t.Fatal(err)
	}
	name, value := site.Cookie()
	if !slices.ContainsFunc(s.Cookies, func(c lms.Cookie) bool { return c.Name == name && c.Value == value }) {
		t.Fatalf("the session = %+v", s.Cookies)
	}
	// The account went in one POST, to the sign-in form's address.
	want := []string{"GET /ilos/main/member/login_form.acl", "POST /ilos/lo/login.acl", "GET /ilos/main/main_form.acl"}
	if got := site.Requests(); !slices.Equal(got, want) {
		t.Errorf("requests = %q, want %q", got, want)
	}
	// The session reads the LMS.
	if err := lms.NewILOS(newClient(t, base, s, nil)).Check(ctx); err != nil {
		t.Errorf("the session does not open the LMS: %v", err)
	}

	site.Verify = true
	if _, err := lms.Login(ctx, base, "ilos", lms.Account{User: site.User, Password: site.Password}, loopback()); !errors.Is(err, lms.ErrVerify) {
		t.Errorf("a second step: %v", err)
	}
	if _, err := lms.Login(ctx, base, "canvas", lms.Account{User: "a", Password: "b"}, loopback()); err == nil {
		t.Errorf("Canvas has no sign-in by account here")
	}
}

func TestFormLogin(t *testing.T) {
	site := lmstest.NewSchool(nil)
	defer site.Close()
	ctx := context.Background()
	if _, err := lms.Login(ctx, site.URL+"/my", "recipe", lms.Account{User: "student", Password: "nope"}, loopback()); !errors.Is(err, lms.ErrBadLogin) {
		t.Fatalf("a wrong password: %v", err)
	}
	s, err := lms.Login(ctx, site.URL+"/my", "recipe", lms.Account{User: "student", Password: "pa55word"}, loopback())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Cookies) != 1 || s.Cookies[0].Name != "sid" || s.Cookies[0].Value != site.Session {
		t.Errorf("the session = %+v", s.Cookies)
	}
	for _, r := range site.Requests() {
		if strings.HasPrefix(r, "POST ") && r != "POST /login" {
			t.Errorf("the LMS got %q", r)
		}
	}

	// A sign-in form that posts to another site is not filled in.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the other site got %s %s", r.Method, r.URL.Path)
	}))
	defer other.Close()
	sso := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<form method="post" action="` + other.URL + `/login"><input name="id"><input type="password" name="pw"></form>`))
	}))
	defer sso.Close()
	if _, err := lms.Login(ctx, sso.URL, "recipe", lms.Account{User: "student", Password: "pa55word"}, loopback()); !errors.Is(err, lms.ErrNoLoginForm) {
		t.Errorf("a form of another site: %v", err)
	}

	// Nor one that posts the password over plain http to the same host.
	tlsSite := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("the site got %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<form method="post" action="http://` + r.Host + `/login"><input name="id"><input type="password" name="pw"></form>`))
	}))
	defer tlsSite.Close()
	o := lms.Options{Interval: -1, Transport: tlsSite.Client().Transport}
	if _, err := lms.Login(ctx, tlsSite.URL, "recipe", lms.Account{User: "student", Password: "pa55word"}, o); !errors.Is(err, lms.ErrNoLoginForm) {
		t.Errorf("a form that drops to http: %v", err)
	}
}

// A Canvas token goes only to the LMS: a file whose address is on another
// host is not fetched with it.
func TestTokenStaysOnTheLMS(t *testing.T) {
	var leaked []string
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = append(leaked, r.Header.Get("Authorization"))
	}))
	defer other.Close()
	site := lmstest.NewCanvas(nil)
	defer site.Close()
	c := newClient(t, site.URL, lms.Session{Token: site.Token}, site.Client().Transport)
	lms.NewCanvas(c)
	if _, err := c.Download(context.Background(), other.URL+"/file.pdf", 1<<20); !errors.Is(err, lms.ErrBlocked) {
		t.Errorf("a download from another host: %v", err)
	}
	if len(leaked) != 0 {
		t.Errorf("the other host got %q", leaked)
	}
}

// A client made without a transport reaches only public addresses on the
// web's ports: a name that resolves to loopback or the LAN is refused when
// it is dialed.
func TestDefaultTransportRefusesPrivateAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the private server got %s", r.URL.Path)
	}))
	defer srv.Close()
	ctx := context.Background()
	for _, base := range []string{srv.URL, "http://localhost/", "http://127.0.0.1/", "http://[::1]/", "http://10.1.2.3/", "http://169.254.169.254/", "http://100.88.0.1/"} {
		c, err := lms.NewClient(base, lms.Session{}, lms.Options{Interval: -1})
		if err != nil {
			t.Fatal(err)
		}
		short, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, err = c.Get(short, base)
		cancel()
		if !errors.Is(err, lms.ErrPrivate) {
			t.Errorf("%s: %v", base, err)
		}
	}
	if _, err := lms.Login(ctx, srv.URL, "recipe", lms.Account{User: "u", Password: "p"}, lms.Options{Interval: -1}); !errors.Is(err, lms.ErrPrivate) {
		t.Errorf("a sign-in to a private address: %v", err)
	}
}

func TestHostLimiterSpacesRequestsPerSchool(t *testing.T) {
	h := lms.NewHostLimiter(40 * time.Millisecond)
	ctx := context.Background()
	start := time.Now()
	for range 3 {
		if err := h.Wait(ctx, "eclass.example"); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 80*time.Millisecond {
		t.Errorf("three requests to one school in %v", d)
	}
	start = time.Now()
	if err := h.Wait(ctx, "other.example"); err != nil || time.Since(start) > 20*time.Millisecond {
		t.Errorf("another school waited %v (%v)", time.Since(start), err)
	}
}
