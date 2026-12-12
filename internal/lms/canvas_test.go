package lms_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"harness/internal/lms"
	"harness/internal/lms/lmstest"
)

func canvasSite() *lmstest.Canvas {
	return lmstest.NewCanvas([]lmstest.CanvasCourse{
		{ID: 101, Name: "Linear Algebra", Code: "MATH201",
			Files: []lmstest.CanvasFile{
				{ID: 1, Name: "week1.txt", Data: []byte("vectors")},
				{ID: 2, Name: "answers.pdf", Data: []byte("x"), Locked: true},
			},
			Assignments: []lmstest.CanvasAssignment{
				{ID: 7, Name: "Homework 1", DueAt: "2026-04-20T14:59:00Z"},
				{ID: 8, Name: "Quiz 1", DueAt: "2026-04-22T05:00:00Z", Quiz: true},
				{ID: 9, Name: "Reading", DueAt: ""},
			},
			Announcements: []lmstest.CanvasAnnouncement{{ID: 3, Title: "Welcome", PostedAt: "2026-03-02T00:00:00Z"}},
		},
		{ID: 102, Name: "Physics", Code: "PHYS101", HideFiles: true,
			Files: []lmstest.CanvasFile{{ID: 5, Name: "lab.txt", Data: []byte("lab")}},
		},
	})
}

func TestCanvasWithAToken(t *testing.T) {
	site := canvasSite()
	defer site.Close()
	ctx := context.Background()
	c := newClient(t, site.URL, lms.Session{Token: site.Token}, site.Client().Transport)
	a := lms.NewCanvas(c)

	if err := a.Check(ctx); err != nil {
		t.Fatalf("Check: %v", err)
	}
	courses, err := a.Courses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []lms.Course{{ID: "101", Name: "Linear Algebra", Code: "MATH201"}, {ID: "102", Name: "Physics", Code: "PHYS101"}}
	if !slices.Equal(courses, want) {
		t.Fatalf("courses (over two pages) = %+v", courses)
	}

	content, err := a.Content(ctx, courses[0], func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if len(content.Files) != 2 || content.Files[0].URL == "" || content.Files[1].URL != "" || content.Files[1].ViewURL == "" {
		t.Errorf("files = %+v (the locked one must have no download address)", content.Files)
	}
	if len(content.Deadlines) != 2 || content.Deadlines[0].Kind != lms.KindAssignment || content.Deadlines[1].Kind != lms.KindQuiz ||
		content.Deadlines[0].Due.Format("2006-01-02 15:04") != "2026-04-20 23:59" {
		t.Errorf("deadlines = %+v", content.Deadlines)
	}
	if len(content.Notices) != 1 || content.Notices[0].Title != "Welcome" {
		t.Errorf("notices = %+v", content.Notices)
	}

	// The file is served from another host after a redirect; the token
	// does not go there.
	d, err := c.Download(ctx, content.Files[0].URL, 1<<20)
	if err != nil || string(d.Data) != "vectors" || d.Name != "week1.txt" {
		t.Fatalf("Download = %+v, %v", d, err)
	}
	for _, h := range site.StorageAuthorization() {
		if h != "" {
			t.Errorf("the storage host got Authorization %q", h)
		}
	}

	// A course that hides its file list still names its files in modules.
	hidden, err := a.Content(ctx, courses[1], func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if len(hidden.Files) != 1 || hidden.Files[0].Name != "lab.txt" || !slices.Equal(hidden.Read, []string{"module-file:5"}) {
		t.Errorf("files of a course without a file list = %+v, read %q", hidden.Files, hidden.Read)
	}

	bad := lms.NewCanvas(newClient(t, site.URL, lms.Session{Token: "wrong-token-0123456789"}, site.Client().Transport))
	if err := bad.Check(ctx); !errors.Is(err, lms.ErrSession) {
		t.Errorf("Check with a wrong token = %v", err)
	}
}

func TestCanvasWithTheSignInSession(t *testing.T) {
	site := canvasSite()
	defer site.Close()
	ctx := context.Background()
	a := lms.NewCanvas(newClient(t, site.URL, lms.Session{Cookies: []lms.Cookie{{Name: "canvas_session", Value: site.Session}}}, site.Client().Transport))
	if err := a.Check(ctx); err != nil {
		t.Fatalf("Check: %v", err)
	}
	courses, err := a.Courses(ctx)
	if err != nil || len(courses) != 2 {
		t.Fatalf("courses = %+v, %v", courses, err)
	}
	for _, r := range site.Requests() {
		if r[:3] != "GET" {
			t.Errorf("request %q", r)
		}
	}
}
