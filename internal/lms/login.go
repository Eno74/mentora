package lms

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Signing in. The student types the school account into Mentora; Login uses
// it for the requests of one sign-in, on a client of its own, and returns the
// session the LMS gave. The account is not kept here, is in no error and no
// log, and goes to one address: the sign-in form's, on the LMS's own host.

// Account is a school account, for one sign-in.
type Account struct {
	User     string
	Password string
}

var (
	// ErrBadLogin: the LMS did not take the account.
	ErrBadLogin = errors.New("lms: the account was not accepted")
	// ErrVerify: the LMS wants a further step (a code sent to the student)
	// that is not supported yet.
	ErrVerify = errors.New("lms: the sign-in needs a verification step")
	// ErrNoLoginForm: no sign-in form on the LMS's host was found (the school
	// may sign in on another site).
	ErrNoLoginForm = errors.New("lms: no sign-in form on the LMS's host")
)

const (
	ilosLoginForm = "/ilos/main/member/login_form.acl"
	ilosLogin     = "/ilos/lo/login.acl"
)

// Login signs in to the LMS at base, of kind "ilos" or "recipe" (any other
// site with a sign-in form), and returns the session once it opens the LMS.
func Login(ctx context.Context, base, kind string, acc Account, o Options) (Session, error) {
	if acc.User == "" || acc.Password == "" {
		return Session{}, ErrBadLogin
	}
	c, err := NewClient(base, Session{}, o)
	if err != nil {
		return Session{}, err
	}
	switch kind {
	case "ilos":
		err = c.ilosLogin(ctx, acc)
	case "recipe":
		err = c.formLogin(ctx, acc)
	default:
		return Session{}, fmt.Errorf("%w: %s has no sign-in by account", ErrBlocked, kind)
	}
	if err != nil {
		return Session{}, err
	}
	return c.Session(), nil
}

// ilosLogin posts the account as ILOS's own sign-in form does, then checks
// the main page.
func (c *Client) ilosLogin(ctx context.Context, acc Account) error {
	// The form's page hands out the session cookie the sign-in binds to.
	if _, err := c.Get(ctx, ilosLoginForm); err != nil {
		return err
	}
	c.loginPath = ilosLogin
	defer func() { c.loginPath = "" }()
	p, err := c.page(ctx, http.MethodPost, ilosLogin, url.Values{
		"returnURL": {""}, "challenge": {""}, "response": {""}, "auto_login": {"N"},
		"usr_id": {acc.User}, "usr_pwd": {acc.Password}, "encoding": {"utf-8"},
	})
	if err != nil {
		return err
	}
	if ilosWantsVerify(p.Body) {
		return ErrVerify
	}
	if err := NewILOS(c).Check(ctx); err != nil {
		if errors.Is(err, ErrSession) {
			return ErrBadLogin
		}
		return err
	}
	return nil
}

// ilosWantsVerify says whether the answer to a sign-in asks for a second
// step: the JSON answer's VERIFY, or a page that asks for a code.
func ilosWantsVerify(body []byte) bool {
	s := string(body)
	if i := strings.Index(s, `"VERIFY"`); i >= 0 {
		rest := strings.TrimLeft(s[i+len(`"VERIFY"`):], " \t\r\n:")
		return !strings.HasPrefix(rest, `""`) && !strings.HasPrefix(rest, "null")
	}
	return strings.Contains(s, "인증번호") || strings.Contains(s, "2차 인증") || strings.Contains(s, "추가 인증")
}

// formLogin finds the sign-in form of the LMS (on its start page, or behind
// a sign-in link there), fills the account in and posts it.
func (c *Client) formLogin(ctx context.Context, acc Account) error {
	p, err := c.Get(ctx, c.base.String())
	if err != nil {
		return err
	}
	form := loginForm(p)
	if form == nil {
		link := loginLink(p)
		if link == "" {
			return ErrNoLoginForm
		}
		if p, err = c.Get(ctx, link); err != nil {
			if errors.Is(err, ErrBlocked) {
				return ErrNoLoginForm
			}
			return err
		}
		if form = loginForm(p); form == nil {
			return ErrNoLoginForm
		}
	}
	action, err := url.Parse(strings.TrimSpace(attr(form, "action")))
	if err != nil {
		return ErrNoLoginForm
	}
	target := p.URL.ResolveReference(action)
	if !c.onLMS(target) || !strings.EqualFold(attr(form, "method"), "post") {
		return ErrNoLoginForm
	}
	values := url.Values{}
	userField, passField := "", ""
	for _, in := range findAll(form, func(n *html.Node) bool { return n.DataAtom == atom.Input }) {
		name := attr(in, "name")
		if name == "" {
			continue
		}
		switch strings.ToLower(attr(in, "type")) {
		case "password":
			if passField == "" {
				passField = name
			}
		case "", "text", "email", "tel":
			if userField == "" {
				userField = name
			}
		case "hidden":
			values.Set(name, attr(in, "value"))
		}
	}
	if userField == "" || passField == "" {
		return ErrNoLoginForm
	}
	values.Set(userField, acc.User)
	values.Set(passField, acc.Password)
	c.loginPath = target.Path
	defer func() { c.loginPath = "" }()
	if _, err := c.page(ctx, http.MethodPost, target.String(), values); err != nil && !IsStatus(err, http.StatusUnauthorized, http.StatusForbidden) {
		return err
	}
	after, err := c.Get(ctx, c.base.String())
	if err != nil {
		return err
	}
	if SignedOut(after) {
		return ErrBadLogin
	}
	return nil
}

// loginForm is the first form of the page with a password field.
func loginForm(p *Page) *html.Node {
	if !strings.Contains(p.Type, "html") {
		return nil
	}
	doc, err := parseHTML(p.Body)
	if err != nil {
		return nil
	}
	return findFirst(doc, func(n *html.Node) bool {
		return n.DataAtom == atom.Form && findFirst(n, func(in *html.Node) bool {
			return in.DataAtom == atom.Input && strings.EqualFold(attr(in, "type"), "password")
		}) != nil
	})
}

// loginLink is the address of the page's sign-in link, or "".
func loginLink(p *Page) string {
	if !strings.Contains(p.Type, "html") {
		return ""
	}
	doc, err := parseHTML(p.Body)
	if err != nil {
		return ""
	}
	a := findFirst(doc, func(n *html.Node) bool {
		if n.DataAtom != atom.A || attr(n, "href") == "" {
			return false
		}
		text := strings.ToLower(textOf(n) + " " + attr(n, "href"))
		return strings.Contains(text, "login") || strings.Contains(text, "log in") || strings.Contains(text, "sign in") ||
			strings.Contains(text, "signin") || strings.Contains(text, "로그인")
	})
	if a == nil {
		return ""
	}
	return absolute(p.URL, attr(a, "href"))
}
