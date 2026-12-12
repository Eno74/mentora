package desktop

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"

	"harness/internal/lms"
	"harness/internal/secretbox"
	"harness/internal/study"
)

// The sign-in. The app's window shows the LMS's own pages; each time one
// has loaded, the app hands the cookies of the LMS's host to Cookies. They
// are tried on the LMS; the first that open it are kept and the window
// closes.

// sessionContext binds a sealed session to its use.
const sessionContext = "mentora lms session"

// openLogin shows the LMS in the sign-in window and waits for its cookies.
func (l *LMS) openLogin(ctx context.Context) error {
	c, err := l.connection(ctx)
	if errors.Is(err, errNotConnected) {
		return &study.Problem{Status: 409, Code: "lms_not_connected", Message: "Connect an LMS first."}
	}
	if err != nil {
		return err
	}
	l.mu.Lock()
	if l.busy != "" && l.busy != "login" {
		l.mu.Unlock()
		return &study.Problem{Status: 409, Code: "lms_busy_here", Message: "The LMS connection is busy with another task."}
	}
	l.busy, l.done, l.total, l.cancel = "login", 0, 0, nil
	l.problem, l.learned, l.cookies, l.closed = "", nil, nil, false
	l.mu.Unlock()
	if err := l.Window.Open(c.URL); err != nil {
		l.finish("login", &study.Problem{Status: 503, Code: "lms_no_window", Message: "The sign-in window could not be opened."})
		return &study.Problem{Status: 503, Code: "lms_no_window", Message: "The sign-in window could not be opened."}
	}
	return nil
}

// Cookies takes the cookies of the LMS's host from the sign-in window.
func (l *LMS) Cookies(cookies []lms.Cookie) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.busy != "login" {
		return
	}
	l.cookies = cookies
	if l.checking {
		return // the check running takes these next
	}
	l.checking = true
	go l.checkCookies()
}

// LoginClosed is told that the student closed the sign-in window.
func (l *LMS) LoginClosed() {
	l.mu.Lock()
	if l.busy != "login" {
		l.mu.Unlock()
		return
	}
	l.closed = true
	checking := l.checking
	l.mu.Unlock()
	if !checking {
		l.finish("login", &study.Problem{Code: "lms_login_closed"})
	}
}

// checkCookies tries the newest cookies until one set opens the LMS or none
// is left.
func (l *LMS) checkCookies() {
	for {
		l.mu.Lock()
		cookies := l.cookies
		l.cookies = nil
		if cookies == nil || l.busy != "login" {
			l.checking = false
			closed := l.closed && l.busy == "login"
			l.mu.Unlock()
			if closed {
				l.finish("login", &study.Problem{Code: "lms_login_closed"})
			}
			return
		}
		l.mu.Unlock()
		err := l.signIn(l.Ctx, lms.Session{Cookies: cookies})
		if err == nil {
			l.mu.Lock()
			l.checking = false
			l.mu.Unlock()
			l.Window.Close()
			l.finish("login", nil)
			// The courses come next, for the student to pick from; an LMS
			// without an adapter first needs its recipe.
			if c, err := l.connection(l.Ctx); err == nil && (c.Kind != "recipe" || c.Recipe != "") {
				l.start("scan", l.scan)
			}
			return
		}
		if !errors.Is(err, lms.ErrSession) {
			log.Printf("desktop: lms: check the sign-in: %s", lmsCode(err))
		}
	}
}

// signIn tries a session on the LMS and keeps it when it opens the LMS.
func (l *LMS) signIn(ctx context.Context, s lms.Session) error {
	c, err := l.connection(ctx)
	if err != nil {
		return err
	}
	client, adapter, err := l.open(c, s)
	if err != nil {
		return err
	}
	if adapter != nil {
		err = adapter.Check(ctx)
	} else {
		// A recipe still to be learned: the start page must not be a
		// sign-in page.
		var p *lms.Page
		if p, err = client.Get(ctx, c.URL); err == nil && lms.SignedOut(p) {
			err = lms.ErrSession
		}
	}
	if err != nil {
		return err
	}
	sealed, err := l.seal(s)
	if err != nil {
		return err
	}
	_, err = l.DB.ExecContext(ctx, `UPDATE lms_connection SET session = ? WHERE id = 1`, sealed)
	return err
}

// open makes the client of a session, and the adapter or recipe that reads
// the LMS (nil for an LMS whose recipe is still to be learned).
func (l *LMS) open(c connection, s lms.Session) (*lms.Client, lms.Adapter, error) {
	client, err := lms.NewClient(c.URL, s, lms.Options{Transport: l.Transport, Interval: l.Interval})
	if err != nil {
		return nil, nil, err
	}
	switch {
	case c.Recipe != "":
		r, err := lms.ParseRecipe([]byte(c.Recipe), client.Base())
		if err != nil {
			return nil, nil, fmt.Errorf("%w: the stored recipe: %v", lms.ErrBroken, err)
		}
		return client, lms.NewRecipeAdapter(client, r), nil
	case c.Kind == "ilos":
		return client, lms.NewILOS(client), nil
	case c.Kind == "canvas":
		return client, lms.NewCanvas(client), nil
	}
	return client, nil, nil
}

// session opens the stored session of the connection.
func (l *LMS) session(c connection) (lms.Session, error) {
	var s lms.Session
	if len(c.Session) == 0 {
		return s, lms.ErrSession
	}
	box, err := l.box(false)
	if err != nil {
		return s, err
	}
	plain, err := box.Open(c.Session, sessionContext)
	if err != nil {
		// Sealed under a key that is gone: as good as signed out.
		return s, lms.ErrSession
	}
	err = json.Unmarshal(plain, &s)
	return s, err
}

func (l *LMS) seal(s lms.Session) ([]byte, error) {
	box, err := l.box(true)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return box.Seal(plain, sessionContext), nil
}

var sessionKeyMu sync.Mutex

// box is the sealing key of the session, from the credential store; create
// makes one when there is none.
func (l *LMS) box(create bool) (*secretbox.Box, error) {
	sessionKeyMu.Lock()
	defer sessionKeyMu.Unlock()
	key, err := l.Secrets.Get(sessionKeyName)
	if errors.Is(err, study.ErrNoSecret) && create {
		var b [32]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		key = hex.EncodeToString(b[:])
		if err := l.Secrets.Put(sessionKeyName, key); err != nil {
			return nil, err
		}
	} else if errors.Is(err, study.ErrNoSecret) {
		return nil, lms.ErrSession
	} else if err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(key)
	if err != nil {
		return nil, lms.ErrSession
	}
	return secretbox.New(raw)
}

// reader returns the client and the adapter of the stored session.
func (l *LMS) reader(ctx context.Context) (connection, *lms.Client, lms.Adapter, error) {
	c, err := l.connection(ctx)
	if err != nil {
		return c, nil, nil, err
	}
	s, err := l.session(c)
	if err != nil {
		return c, nil, nil, err
	}
	client, adapter, err := l.open(c, s)
	if err == nil && adapter == nil {
		err = &study.Problem{Status: 409, Code: "lms_no_recipe", Message: "This LMS needs a recipe."}
	}
	return c, client, adapter, err
}

// The lines between the app and this process. The app writes to standard
// input:
//
//	LMS_COOKIES <hex of a JSON array of lms.Cookie>   cookies of the LMS's host, after a page loaded
//	LMS_LOGIN_CLOSED                                      the student closed the sign-in window
//
// and reads from standard output, after the line that says the backend is
// ready:
//
//	MENTORA_LMS_LOGIN <address>   open the sign-in window at the address
//	MENTORA_LMS_CLOSE             close it
const (
	appCookies = "LMS_COOKIES "
	appClosed  = "LMS_LOGIN_CLOSED"
	maxAppLine = 1 << 20
)

// AppWindow is the sign-in window of the desktop app, run through its
// standard output.
type AppWindow struct {
	mu  sync.Mutex
	Out io.Writer
}

func (a *AppWindow) Open(address string) error {
	if strings.ContainsAny(address, "\r\n ") {
		return errors.New("desktop: an address with white space")
	}
	return a.line("MENTORA_LMS_LOGIN " + address)
}

func (a *AppWindow) Close() {
	if err := a.line("MENTORA_LMS_CLOSE"); err != nil {
		log.Printf("desktop: lms: close the sign-in window: %v", err)
	}
}

func (a *AppWindow) line(s string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := io.WriteString(a.Out, s+"\n")
	return err
}

// ReadApp reads the app's lines from r until it ends, and gives the LMS
// what is for it. A line that is too long or not understood is skipped.
func ReadApp(r io.Reader, l *LMS) error {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := readLine(br, maxAppLine)
		if line != "" {
			l.command(line)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// readLine reads one line of at most limit bytes; a longer one is skipped.
func readLine(br *bufio.Reader, limit int) (string, error) {
	var b []byte
	long := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !long {
			if len(b)+len(chunk) > limit {
				long, b = true, nil
			} else {
				b = append(b, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if long {
			return "", err
		}
		return strings.TrimRight(string(b), "\r\n"), err
	}
}

func (l *LMS) command(line string) {
	switch {
	case line == appClosed:
		l.LoginClosed()
	case strings.HasPrefix(line, appCookies):
		raw, err := hex.DecodeString(strings.TrimPrefix(line, appCookies))
		var cookies []lms.Cookie
		if err == nil {
			err = json.Unmarshal(raw, &cookies)
		}
		if err != nil {
			log.Print("desktop: lms: the app's cookies could not be read")
			return
		}
		l.Cookies(cookies)
	}
}
