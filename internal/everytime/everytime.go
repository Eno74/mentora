// Package everytime reads a timetable a student shared from Everytime
// (everytime.kr) by its link.
//
// It asks the endpoint Everytime's own page calls for a shared timetable,
// which needs no sign-in. That endpoint is not a public API and may change or
// go away at any time: every answer this package does not understand is
// ErrUnavailable, and the caller offers the picture upload instead.
//
// A timetable's response also says whose it is; nothing here reads that.
package everytime

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Endpoint is the one address this package sends requests to.
const Endpoint = "https://api.everytime.kr/find/timetable/table/friend"

// Limits of one request.
const (
	Timeout          = 10 * time.Second
	MaxResponseBytes = 1 << 20
	// MaxSubjects and MaxSlots bound what one timetable may give; the rest is
	// left out.
	MaxSubjects = 40
	MaxSlots    = 14
	// maxIdentifier is the longest identifier taken from a link.
	maxIdentifier = 64
)

// userAgent is an ordinary browser's: the endpoint answers browsers.
const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var (
	// ErrNotFound: no timetable has this identifier.
	ErrNotFound = errors.New("everytime: no such timetable")
	// ErrPrivate: the timetable is shown to its owner's friends only.
	ErrPrivate = errors.New("everytime: the timetable is for friends only")
	// ErrUnavailable: the request failed or the answer was not understood.
	ErrUnavailable = errors.New("everytime: timetable unavailable")
)

// Slot is one weekly class time. Weekday 0 is Sunday; Start and End are
// minutes after midnight.
type Slot struct {
	Weekday int
	Start   int
	End     int
	Place   string
}

// Subject is one course of a timetable. Code is the course number with its
// section, as Everytime gives it (such as "CSE2010-01").
type Subject struct {
	Code      string
	Name      string
	Professor string
	Slots     []Slot
}

// Timetable is a shared timetable: its term and its subjects. Year is 0 and
// Semester empty when Everytime did not say.
type Timetable struct {
	Year     int
	Semester string
	Subjects []Subject
}

// ParseLink returns the identifier of a timetable's share link, such as
// https://everytime.kr/@abc123 or https://everytime.kr/app/@abc123 (the
// scheme may be left out). Anything else is not a link to a timetable.
func ParseLink(link string) (string, bool) {
	link = strings.TrimSpace(link)
	if !strings.Contains(link, "://") {
		link = "https://" + link
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Port() != "" {
		return "", false
	}
	if host := strings.ToLower(u.Hostname()); host != "everytime.kr" && host != "www.everytime.kr" {
		return "", false
	}
	path := strings.TrimSuffix(u.Path, "/")
	if rest, ok := strings.CutPrefix(path, "/app/"); ok {
		path = "/" + rest
	}
	id, ok := strings.CutPrefix(path, "/@")
	if !ok || !ValidIdentifier(id) {
		return "", false
	}
	return id, true
}

// ValidIdentifier reports whether id can be a timetable's identifier: a
// short run of letters, digits, '-' and '_'.
func ValidIdentifier(id string) bool {
	if id == "" || len(id) > maxIdentifier {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Client asks Everytime for timetables.
type Client struct {
	// Endpoint is where the request goes: the package's Endpoint, except in
	// tests, which point it at a stand-in.
	Endpoint string
	// HTTP sends the request.
	HTTP *http.Client
}

// New returns a client of the real endpoint that gives up after Timeout and
// follows no redirect, so no request leaves for another host.
func New() *Client {
	return &Client{Endpoint: Endpoint, HTTP: &http.Client{
		Timeout:       Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Fetch returns the shared timetable with this identifier. Its errors are
// ErrNotFound, ErrPrivate or ErrUnavailable (wrapped with what went wrong,
// which never includes the identifier or the response).
func (c *Client) Fetch(ctx context.Context, identifier string) (Timetable, error) {
	if !ValidIdentifier(identifier) {
		return Timetable{}, ErrNotFound
	}
	form := url.Values{"identifier": {identifier}, "friendInfo": {"true"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Timetable{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://everytime.kr")
	req.Header.Set("Referer", "https://everytime.kr/@"+identifier)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "*/*")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// A *url.Error names the endpoint only: the identifier is in the body.
		return Timetable{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Timetable{}, fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return Timetable{}, fmt.Errorf("%w: reading the response: %v", ErrUnavailable, err)
	}
	if len(body) > MaxResponseBytes {
		return Timetable{}, fmt.Errorf("%w: the response is larger than %d bytes", ErrUnavailable, MaxResponseBytes)
	}
	return Parse(body)
}

type xmlValue struct {
	Value string `xml:"value,attr"`
}

// xmlResponse is the part of the answer this package reads. The answer is
// <response>-1</response> for an unknown timetable, -2 for one shown to
// friends only, and otherwise holds a <table>.
type xmlResponse struct {
	XMLName xml.Name
	Code    string `xml:",chardata"`
	Table   *struct {
		Year     string `xml:"year,attr"`
		Semester string `xml:"semester,attr"`
		Subjects []struct {
			Internal  xmlValue `xml:"internal"`
			Name      xmlValue `xml:"name"`
			Professor xmlValue `xml:"professor"`
			Times     []struct {
				Data []struct {
					Day   string `xml:"day,attr"`
					Start string `xml:"starttime,attr"`
					End   string `xml:"endtime,attr"`
					Place string `xml:"place,attr"`
				} `xml:"data"`
			} `xml:"time"`
		} `xml:"subject"`
	} `xml:"table"`
}

// Parse reads an answer of the endpoint.
func Parse(body []byte) (Timetable, error) {
	var r xmlResponse
	if err := xml.Unmarshal(body, &r); err != nil {
		return Timetable{}, fmt.Errorf("%w: not XML", ErrUnavailable)
	}
	if r.XMLName.Local != "response" {
		return Timetable{}, fmt.Errorf("%w: not a response", ErrUnavailable)
	}
	if r.Table == nil {
		switch strings.TrimSpace(r.Code) {
		case "-1":
			return Timetable{}, ErrNotFound
		case "-2":
			return Timetable{}, ErrPrivate
		}
		return Timetable{}, fmt.Errorf("%w: no table", ErrUnavailable)
	}
	t := Timetable{Semester: strings.TrimSpace(r.Table.Semester), Subjects: []Subject{}}
	if year, err := strconv.Atoi(strings.TrimSpace(r.Table.Year)); err == nil && year >= 1900 && year <= 9999 {
		t.Year = year
	}
	for _, s := range r.Table.Subjects {
		if len(t.Subjects) == MaxSubjects {
			break
		}
		subject := Subject{
			Code:      strings.TrimSpace(s.Internal.Value),
			Name:      strings.TrimSpace(s.Name.Value),
			Professor: strings.TrimSpace(s.Professor.Value),
			Slots:     []Slot{},
		}
		for _, tm := range s.Times {
			for _, d := range tm.Data {
				slot, ok := readSlot(d.Day, d.Start, d.End)
				if !ok {
					continue
				}
				slot.Place = strings.TrimSpace(d.Place)
				if len(subject.Slots) < MaxSlots && !slices.Contains(subject.Slots, slot) {
					subject.Slots = append(subject.Slots, slot)
				}
			}
		}
		t.Subjects = append(t.Subjects, subject)
	}
	return t, nil
}

// readSlot reads Everytime's day (0 Monday ... 6 Sunday) and its times,
// which count five minutes each from midnight (108 is 9:00).
func readSlot(day, start, end string) (Slot, bool) {
	d, err1 := strconv.Atoi(strings.TrimSpace(day))
	s, err2 := strconv.Atoi(strings.TrimSpace(start))
	e, err3 := strconv.Atoi(strings.TrimSpace(end))
	if err1 != nil || err2 != nil || err3 != nil || d < 0 || d > 6 || s < 0 || e <= s || e > 24*12 {
		return Slot{}, false
	}
	return Slot{Weekday: (d + 1) % 7, Start: s * 5, End: e * 5}, true
}
