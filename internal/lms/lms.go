// Package lms reads a school's learning management system (LMS) for the
// study server: the student's courses, the files of each course, deadlines,
// notices and lecture captions.
//
// It only reads. Every request goes through a Client, which sends GET
// requests to the school's own host and nothing else; an adapter may in
// addition POST to the few list endpoints it names in code (an ILOS list is
// only served that way). A request whose address names a state-changing
// action (logout, delete, submit, ...) is refused before it is sent, and the
// client waits between requests so a sync never loads the school's server.
// Without a transport of the caller's, a client connects only to public
// addresses on ports 80 and 443 (the address is typed by a student).
//
// Known systems have an adapter (ILOS, Canvas). Any other LMS is read with a
// Recipe: declarative rules, learned once by a model that browses the signed
// in LMS through the same client (see Learn), then replayed without a model.
//
// The session (cookies of a sign-in, or a Canvas access token) is given to
// the client by the caller. Login signs in with a school account and returns
// that session; the account goes only into the one POST to the sign-in form
// on the LMS's host. Nothing here logs an account, a cookie, a token or a full
// address, and no error holds one.
package lms

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"harness/internal/semester"
)

// Course is a course the student takes. ID is the LMS's own key of it.
type Course struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Code      string `json:"code,omitempty"`
	Professor string `json:"professor,omitempty"`
}

// File is a file of a course. URL is where it downloads; it is empty when
// the LMS only shows the file (view-only), and ViewURL is where a person
// opens it then.
type File struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url,omitempty"`
	ViewURL string `json:"view_url,omitempty"`
	Size    int64  `json:"size,omitempty"` // 0 when unknown
	Week    int    `json:"week,omitempty"` // 0 when unknown
}

// Deadline kinds; they are the kinds of a course event of the planner.
const (
	KindAssignment = "assignment"
	KindExam       = "exam"
	KindQuiz       = "quiz"
	KindOther      = "other"
)

// Deadline is a dated assignment, exam or quiz. State is what the LMS shows
// of the student's submission: StateSubmitted, StateMissing, or "" when it
// shows nothing.
type Deadline struct {
	ID    string    `json:"id"`
	Kind  string    `json:"kind"`
	Title string    `json:"title"`
	Due   time.Time `json:"due"` // in the school's time zone
	URL   string    `json:"url,omitempty"`
	State string    `json:"state,omitempty"`
}

// The states of a deadline's submission.
const (
	StateSubmitted = "submitted"
	StateMissing   = "missing"
)

// Notice is an announcement of a course. Body is its text, read when the
// notice is new or its title changed ("" otherwise, and for an LMS whose
// notices show no text); at most MaxNoticeText runes.
type Notice struct {
	ID     string    `json:"id"`
	Title  string    `json:"title"`
	Posted time.Time `json:"posted"` // zero when unknown
	URL    string    `json:"url,omitempty"`
	Body   string    `json:"body,omitempty"`
}

// MaxNoticeText bounds the text of a notice read from an LMS.
const MaxNoticeText = 4000

// Caption is the caption track (WebVTT or SRT) of a recorded lecture.
type Caption struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Week  int    `json:"week,omitempty"`
}

// Video is an online lecture of a course's week: only its title and week are
// read, never its page (opening it counts as watching).
type Video struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Week  int    `json:"week,omitempty"`
}

// Content is what was read of one course.
type Content struct {
	Files     []File
	Deadlines []Deadline
	Notices   []Notice
	Captions  []Caption
	Videos    []Video
	// Read lists the containers (posts, modules) whose files were all
	// read. Their files are listed once; a later read skips them.
	Read []string
	// Syllabus is the course's syllabus as text, where the LMS has a page
	// of it ("" when not); at most MaxSyllabus runes.
	Syllabus string
	// Term is the course's semester where the LMS says it; the zero Term
	// when not.
	Term semester.Term
	// Steps are what the read did that its result does not show (the
	// classroom entered, posts seen and opened), in order, for the sync's
	// log. Each is a code and a count.
	Steps []Step
}

// Step is a thing a read of a course did: What is a code ("classroom",
// "board_posts", "opened", "open_failed", "week_items", "notices"), N a count.
type Step struct {
	What string `json:"what"`
	N    int    `json:"n"`
}

func (c *Content) step(what string, n int) { c.Steps = append(c.Steps, Step{What: what, N: n}) }

// MaxSyllabus bounds the text of a syllabus read from an LMS.
const MaxSyllabus = 30_000

// Adapter reads one kind of LMS through a session.
type Adapter interface {
	// Check returns nil when the session is signed in and ErrSession when it
	// is not.
	Check(ctx context.Context) error
	Courses(ctx context.Context) ([]Course, error)
	// Content reads a course. read says which containers were read before;
	// their files are not listed again.
	Content(ctx context.Context, course Course, read func(container string) bool) (Content, error)
}

var (
	// ErrSession: the LMS asks for a sign-in; the session ended or never was.
	ErrSession = errors.New("lms: not signed in")
	// ErrBlocked: the client refused a request (another host, a method or an
	// action it never sends).
	ErrBlocked = errors.New("lms: request refused")
	// ErrBroken: a page is not what the adapter or recipe expects, so the LMS
	// changed or is not the kind assumed.
	ErrBroken = errors.New("lms: unexpected page")
	// ErrTooLarge: a page or file is over its limit.
	ErrTooLarge = errors.New("lms: too large")
	// ErrWrongCourse: the LMS showed another course than the one asked for
	// (the session's current course did not change), so nothing of it is
	// read.
	ErrWrongCourse = errors.New("lms: the classroom shows another course")
)

// Seoul is the time zone dates without one are read in.
var Seoul = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Seoul"); err == nil {
		return loc
	}
	return time.FixedZone("KST", 9*60*60)
}()

var (
	dateTimeRE = regexp.MustCompile(`(\d{4})\s*[-./년]\s*(\d{1,2})\s*[-./월]\s*(\d{1,2})\s*일?(?:\s*\([^)]*\))?(?:\s*(오전|오후|AM|PM|am|pm)?\s*(\d{1,2})\s*[:시]\s*(\d{2})?\s*분?\s*(오전|오후|AM|PM|am|pm)?)?`)
)

// ParseTime reads a date as LMS pages write it: RFC 3339, "2026-04-20
// 23:59", "2026.04.08 오후 11:59", "2026년 4월 20일 (월) 오후 1:36", or a date
// alone (end of that day for a deadline is the caller's call: the time is
// 00:00 then and ok is true). Times without a zone are Seoul's.
func ParseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(Seoul), true
	}
	m := dateTimeRE.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, minute := 0, 0
	if m[5] != "" {
		hour, _ = strconv.Atoi(m[5])
		minute, _ = strconv.Atoi(m[6])
		marker := m[4]
		if marker == "" {
			marker = m[7]
		}
		switch strings.ToLower(marker) {
		case "오후", "pm":
			if hour < 12 {
				hour += 12
			}
		case "오전", "am":
			if hour == 12 {
				hour = 0
			}
		}
		if hour > 24 || minute > 59 {
			return time.Time{}, false
		}
	}
	return time.Date(year, time.Month(month), day, hour, minute, 0, 0, Seoul), true
}

// lastTime reads the last date in s, as ParseTime reads one: of a period
// "2026.04.13 ~ 2026.04.20 23:59", the end.
func lastTime(s string) (time.Time, bool) {
	all := dateTimeRE.FindAllString(s, -1)
	for i := len(all) - 1; i >= 0; i-- {
		if t, ok := ParseTime(all[i]); ok {
			return t, true
		}
	}
	return time.Time{}, false
}

// monthDayRE is a date without a year, as ILOS's lists write a deadline:
// "12월 18일 (금) 23:59", "12월 18일 오후 11:59".
var monthDayRE = regexp.MustCompile(`(\d{1,2})\s*월\s*(\d{1,2})\s*일(?:\s*\([^)]*\))?(?:\s*(오전|오후)?\s*(\d{1,2})\s*[:시]\s*(\d{2})?)?`)

// dueOf reads the last date of s as lastTime does, else the last date
// without a year, in the year that puts it nearest to now (in December, a
// "1월 5일" is next year's).
func dueOf(s string, now time.Time) (time.Time, bool) {
	if t, ok := lastTime(s); ok {
		return t, true
	}
	all := monthDayRE.FindAllStringSubmatch(s, -1)
	if len(all) == 0 {
		return time.Time{}, false
	}
	m := all[len(all)-1]
	month, _ := strconv.Atoi(m[1])
	day, _ := strconv.Atoi(m[2])
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, minute := 0, 0
	if m[4] != "" {
		hour, _ = strconv.Atoi(m[4])
		minute, _ = strconv.Atoi(m[5])
		switch {
		case m[3] == "오후" && hour < 12:
			hour += 12
		case m[3] == "오전" && hour == 12:
			hour = 0
		}
		if hour > 24 || minute > 59 {
			return time.Time{}, false
		}
	}
	now = now.In(Seoul)
	best := time.Time{}
	for _, y := range []int{now.Year() - 1, now.Year(), now.Year() + 1} {
		t := time.Date(y, time.Month(month), day, hour, minute, 0, 0, Seoul)
		if best.IsZero() || t.Sub(now).Abs() < best.Sub(now).Abs() {
			best = t
		}
	}
	return best, true
}

// FirstTime reads the first date in s: one with a year as ParseTime reads
// it, or one without ("10월 23일 (목) 오후 3시") in the year that puts it
// nearest to now. A date alone has the time 00:00.
func FirstTime(s string, now time.Time) (time.Time, bool) {
	full := dateTimeRE.FindStringIndex(s)
	short := monthDayRE.FindStringIndex(s)
	if full != nil && (short == nil || full[0] <= short[0]) {
		return ParseTime(s[full[0]:full[1]])
	}
	if short == nil {
		return time.Time{}, false
	}
	return dueOf(s[short[0]:short[1]], now)
}

// cleanText collapses runs of white space and trims.
func cleanText(s string) string { return strings.Join(strings.Fields(s), " ") }

// clip shortens s to at most n runes.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
