package lms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Canvas reads Canvas LMS (Instructure; LearningX of Korean universities)
// through its REST API (/api/v1), with the session of the student's sign-in
// or an access token the student made in Canvas (Account → Settings).
type Canvas struct {
	c *Client
}

// canvasPages bounds the pages of one paged list.
const canvasPages = 20

// NewCanvas returns the Canvas adapter on c. A Canvas file is served from a
// storage host after a redirect; c may follow that one for downloads.
func NewCanvas(c *Client) *Canvas {
	c.anyDownloadHost = true
	return &Canvas{c: c}
}

// getJSON reads one answer of the API into v and returns the next page's
// address, if any.
func (a *Canvas) getJSON(ctx context.Context, ref string, v any) (string, error) {
	p, err := a.c.Get(ctx, ref)
	if IsStatus(err, http.StatusUnauthorized) {
		return "", ErrSession
	}
	if err != nil {
		return "", err
	}
	if strings.Contains(p.Type, "html") {
		// The API answers a session that ended with the sign-in page.
		if SignedOut(p) {
			return "", ErrSession
		}
		return "", fmt.Errorf("%w: %s is not the Canvas API", ErrBroken, p.URL.Path)
	}
	if err := json.Unmarshal(trimJSONPrefix(p.Body), v); err != nil {
		return "", fmt.Errorf("%w: %s: %v", ErrBroken, p.URL.Path, err)
	}
	return nextLink(p.Header.Get("Link")), nil
}

var linkNext = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?next"?`)

func nextLink(header string) string {
	for _, part := range strings.Split(header, ",") {
		if m := linkNext.FindStringSubmatch(part); m != nil {
			return m[1]
		}
	}
	return ""
}

// list reads every page of a list, up to canvasPages pages.
func list[T any](ctx context.Context, a *Canvas, ref string) ([]T, error) {
	var out []T
	for range canvasPages {
		var page []T
		next, err := a.getJSON(ctx, ref, &page)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == "" {
			break
		}
		ref = next
	}
	return out, nil
}

func (a *Canvas) Check(ctx context.Context) error {
	var self struct {
		ID json.Number `json:"id"`
	}
	if _, err := a.getJSON(ctx, "/api/v1/users/self", &self); err != nil {
		return err
	}
	if self.ID == "" {
		return ErrSession
	}
	return nil
}

func (a *Canvas) Courses(ctx context.Context) ([]Course, error) {
	type course struct {
		ID               json.Number `json:"id"`
		Name             string      `json:"name"`
		Code             string      `json:"course_code"`
		AccessRestricted bool        `json:"access_restricted_by_date"`
	}
	all, err := list[course](ctx, a, "/api/v1/courses?enrollment_state=active&per_page=50")
	if err != nil {
		return nil, err
	}
	var out []Course
	for _, c := range all {
		if c.ID == "" || c.AccessRestricted || c.Name == "" {
			continue
		}
		out = append(out, Course{ID: c.ID.String(), Name: clip(cleanText(c.Name), 200), Code: clip(cleanText(c.Code), 60)})
	}
	return out, nil
}

type canvasFile struct {
	ID           json.Number `json:"id"`
	DisplayName  string      `json:"display_name"`
	URL          string      `json:"url"`
	Size         int64       `json:"size"`
	Locked       bool        `json:"locked_for_user"`
	Hidden       bool        `json:"hidden_for_user"`
	HiddenFromUI bool        `json:"hidden"`
}

func (a *Canvas) Content(ctx context.Context, course Course, read func(string) bool) (Content, error) {
	var out Content
	id := url.PathEscape(course.ID)
	files, err := list[canvasFile](ctx, a, "/api/v1/courses/"+id+"/files?per_page=100&sort=created_at")
	err = a.denied(ctx, err)
	switch {
	case IsStatus(err, http.StatusForbidden, http.StatusNotFound):
		// The course hides its file list; its modules still name its files.
		if files, err = a.moduleFiles(ctx, id, read, &out); err != nil {
			return out, err
		}
	case err != nil:
		return out, err
	}
	for _, f := range files {
		if f.ID == "" || f.Hidden || f.HiddenFromUI {
			continue
		}
		file := File{
			ID:      "file:" + f.ID.String(),
			Name:    clip(cleanText(f.DisplayName), 200),
			Size:    f.Size,
			ViewURL: a.c.Base().ResolveReference(&url.URL{Path: "/courses/" + course.ID + "/files/" + f.ID.String()}).String(),
		}
		if !f.Locked {
			file.URL = f.URL
		}
		out.Files = append(out.Files, file)
	}

	type assignment struct {
		ID         json.Number `json:"id"`
		Name       string      `json:"name"`
		DueAt      string      `json:"due_at"`
		HTMLURL    string      `json:"html_url"`
		IsQuiz     bool        `json:"is_quiz_assignment"`
		Submission []string    `json:"submission_types"`
	}
	assignments, err := list[assignment](ctx, a, "/api/v1/courses/"+id+"/assignments?per_page=100&order_by=due_at")
	if err = a.denied(ctx, err); err != nil && !IsStatus(err, http.StatusForbidden, http.StatusNotFound) {
		return out, err
	}
	for _, as := range assignments {
		due, ok := ParseTime(as.DueAt)
		if !ok || as.ID == "" {
			continue
		}
		kind := KindAssignment
		if as.IsQuiz || slices.Contains(as.Submission, "online_quiz") {
			kind = KindQuiz
		}
		if strings.Contains(as.Name, "시험") || strings.Contains(strings.ToLower(as.Name), "exam") {
			kind = KindExam
		}
		out.Deadlines = append(out.Deadlines, Deadline{ID: "assignment:" + as.ID.String(), Kind: kind, Title: clip(cleanText(as.Name), 300), Due: due, URL: as.HTMLURL})
	}

	type announcement struct {
		ID       json.Number `json:"id"`
		Title    string      `json:"title"`
		PostedAt string      `json:"posted_at"`
		HTMLURL  string      `json:"html_url"`
		Message  string      `json:"message"`
	}
	var notices []announcement
	_, err = a.getJSON(ctx, "/api/v1/announcements?per_page=20&context_codes[]=course_"+id, &notices)
	if err = a.denied(ctx, err); err != nil && !IsStatus(err, http.StatusForbidden, http.StatusNotFound) {
		return out, err
	}
	for _, n := range notices {
		posted, _ := ParseTime(n.PostedAt)
		notice := Notice{ID: n.ID.String(), Title: clip(cleanText(n.Title), 300), Posted: posted, URL: n.HTMLURL}
		if doc, err := parseHTML([]byte(n.Message)); err == nil {
			notice.Body = clip(strings.Join(linesOf(doc), "\n"), MaxNoticeText)
		}
		out.Notices = append(out.Notices, notice)
	}
	return out, nil
}

// denied tells a part of a course the student may not see from a session
// that ended: Canvas answers both with 401. While the session still works,
// the 401 is taken as a 403.
func (a *Canvas) denied(ctx context.Context, err error) error {
	if errors.Is(err, ErrSession) && a.Check(ctx) == nil {
		return &StatusError{Status: http.StatusForbidden, Path: "/api/v1/courses"}
	}
	return err
}

// moduleFiles reads the files the course's modules name, one request per
// file not read before.
func (a *Canvas) moduleFiles(ctx context.Context, id string, read func(string) bool, out *Content) ([]canvasFile, error) {
	type module struct {
		Items []struct {
			Type      string      `json:"type"`
			ContentID json.Number `json:"content_id"`
		} `json:"items"`
	}
	modules, err := list[module](ctx, a, "/api/v1/courses/"+id+"/modules?include[]=items&per_page=50")
	if IsStatus(err, http.StatusForbidden, http.StatusNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []canvasFile
	for _, m := range modules {
		for _, item := range m.Items {
			if item.Type != "File" || item.ContentID == "" {
				continue
			}
			key := "module-file:" + item.ContentID.String()
			if read(key) {
				continue
			}
			var f canvasFile
			if _, err := a.getJSON(ctx, "/api/v1/courses/"+id+"/files/"+url.PathEscape(item.ContentID.String()), &f); err != nil {
				if IsStatus(err, http.StatusForbidden, http.StatusNotFound) {
					continue
				}
				return nil, err
			}
			files = append(files, f)
			out.Read = append(out.Read, key)
		}
	}
	return files, nil
}

// CanvasToken checks the form of an access token before it is stored.
func CanvasToken(token string) (string, bool) {
	token = strings.TrimSpace(token)
	if len(token) < 20 || len(token) > 200 || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	if _, err := strconv.Unquote(`"` + token + `"`); err != nil {
		return "", false
	}
	return token, true
}
