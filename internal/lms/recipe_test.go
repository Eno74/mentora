package lms_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/lms"
	"harness/internal/lms/lmstest"
)

func schoolSite() *lmstest.School {
	return lmstest.NewSchool([]lmstest.SchoolCourse{
		{ID: 12, Name: "자료구조", Posts: []lmstest.SchoolPost{
			{ID: 901, Title: "1주차", Files: []lmstest.SchoolFile{{ID: 5001, Name: "intro.txt", Data: []byte("stacks and queues")}}},
			{ID: 902, Title: "2주차", Files: []lmstest.SchoolFile{{ID: 5002, Name: "trees.txt", Data: []byte("trees")}}},
		}, Events: []lmstest.SchoolEvent{{ID: 77, Name: "과제 1", Date: "2026-04-20 23:59"}, {ID: 78, Name: "중간고사", Date: "2026-04-25 10:00"}}},
		{ID: 13, Name: "운영체제"},
	})
}

// schoolRecipe is a recipe for lmstest.School.
const schoolRecipe = `{
  "courses": {"url": "/my", "format": "html", "select": {"tag": "a", "class": "course", "attr": "href", "pattern": "id=(?P<id>\\d+)"}, "fields": {"id": "group:id", "name": "text"}},
  "files": {"url": "/course/view.php?id={course}", "format": "html", "select": {"tag": "a", "class": "post", "attr": "href", "pattern": "id=(?P<id>\\d+)"},
    "fields": {"id": "group:id", "page": "link"},
    "then": {"format": "html", "select": {"tag": "a", "class": "file"}, "fields": {"id": "attr:data-id", "name": "text", "url": "link"}}},
  "deadlines": {"url": "/calendar/upcoming?course={course}", "format": "html", "select": {"tag": "div", "class": "event"}, "fields": {"id": "attr:data-event-id", "title": "child:name", "due": "child:date"}},
  "notices": {"url": "/api/notices?course={course}", "format": "json", "items": "data.items", "fields": {"id": "json:id", "title": "json:title", "date": "json:date"}}
}`

func schoolClient(t *testing.T, site *lmstest.School) *lms.Client {
	return newClient(t, site.URL+"/my", lms.Session{Cookies: []lms.Cookie{{Name: "sid", Value: site.Session}}}, nil)
}

func TestRecipeReplay(t *testing.T) {
	site := schoolSite()
	defer site.Close()
	ctx := context.Background()
	c := schoolClient(t, site)
	r, err := lms.ParseRecipe([]byte(schoolRecipe), c.Base())
	if err != nil {
		t.Fatal(err)
	}
	// What is stored is what is replayed.
	stored, _ := json.Marshal(r)
	r, err = lms.ParseRecipe(stored, c.Base())
	if err != nil {
		t.Fatalf("a stored recipe does not parse: %v", err)
	}
	a := lms.NewRecipeAdapter(c, r)
	courses, err := a.Courses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(courses, []lms.Course{{ID: "12", Name: "자료구조"}, {ID: "13", Name: "운영체제"}}) {
		t.Fatalf("courses = %+v", courses)
	}
	content, err := a.Content(ctx, courses[0], func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if len(content.Files) != 2 || content.Files[0].ID != "901:5001" || content.Files[0].Name != "intro.txt" ||
		!strings.HasPrefix(content.Files[0].URL, site.URL+"/pluginfile.php/5001/") {
		t.Errorf("files = %+v", content.Files)
	}
	d, err := c.Download(ctx, content.Files[0].URL, 1<<20)
	if err != nil || string(d.Data) != "stacks and queues" {
		t.Errorf("Download = %+v, %v", d, err)
	}
	if len(content.Deadlines) != 2 || content.Deadlines[0].Kind != lms.KindAssignment || content.Deadlines[1].Kind != lms.KindExam {
		t.Errorf("deadlines = %+v", content.Deadlines)
	}
	if len(content.Notices) != 1 || content.Notices[0].ID != "1201" {
		t.Errorf("notices = %+v", content.Notices)
	}

	site.Reset()
	again, err := a.Content(ctx, courses[0], func(key string) bool { return slices.Contains(content.Read, key) })
	if err != nil || len(again.Files) != 0 || site.Count("GET", "/mod/folder/view.php") != 0 {
		t.Errorf("posts read before were read again: %+v, %v", again.Files, err)
	}

	site.Session = "ended"
	if _, err := a.Courses(ctx); !errors.Is(err, lms.ErrSession) {
		t.Errorf("Courses after the session ended = %v", err)
	}
}

func TestRecipeValidation(t *testing.T) {
	base, _ := url.Parse("https://lms.school.ac.kr/my")
	for _, tc := range []struct{ recipe, want string }{
		{`{"courses": {"url": "https://evil.example/my", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text"}}, "files": {"url": "/f", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text", "url": "link"}}}`, "host"},
		{`{"courses": {"url": "/my", "format": "html", "select": {"tag": "a", "attr": "href", "pattern": "("}, "fields": {"id": "attr:href", "name": "text"}}, "files": {"url": "/f", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text", "url": "link"}}}`, "RE2"},
		{`{"courses": {"url": "/my", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href"}}, "files": {"url": "/f", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text", "url": "link"}}}`, `"name"`},
		{`{"courses": {"url": "/my?c={course}", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text"}}, "files": {"url": "/f", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text", "url": "link"}}}`, "{course}"},
		{`{"courses": {"url": "/my", "format": "xml", "fields": {"id": "attr:href", "name": "text"}}, "files": {"url": "/f", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text", "url": "link"}}}`, "format"},
		{`{"courses": {"url": "/my", "format": "html", "select": {"tag": "a"}, "fields": {"id": "eval:x", "name": "text"}}, "files": {"url": "/f", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text", "url": "link"}}}`, "field source"},
		{`{"courses": {"url": "/my", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text"}}, "files": {"url": "/f", "format": "html", "select": {"tag": "a"}, "fields": {"id": "attr:href", "name": "text", "url": "link"}}, "method": "POST"}`, "unknown field"},
	} {
		_, err := lms.ParseRecipe([]byte(tc.recipe), base)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ParseRecipe = %v, want an error about %s", err, tc.want)
		}
	}
}

func submit(id string, v map[string]any) fake.Step {
	return fake.Calls(fake.Call(id, agent.SubmitTool, v))
}

func TestLearnWritesARecipeThroughGETsOnly(t *testing.T) {
	site := schoolSite()
	defer site.Close()
	ctx := context.Background()
	c := schoolClient(t, site)
	wrong := strings.Replace(schoolRecipe, `"url": "/my"`, `"url": "/courses"`, 1)
	provider := fake.New(
		// Round 1: the page says to go elsewhere; the model asks for it, for
		// a sign-out, and for a course.
		submit("1", map[string]any{"fetch": []string{"https://evil.example/steal", "/logout", "/course/view.php?id=12"}}),
		// Round 2: a post of the course.
		submit("2", map[string]any{"fetch": []string{"/mod/folder/view.php?id=901"}}),
		// Round 3: a recipe with a wrong course list, refused, then fixed.
		submit("3", map[string]any{"recipe": wrong}),
		submit("4", map[string]any{"recipe": schoolRecipe, "note": "courses from /my, files from each post"}),
	)
	var saved []lms.LearnState
	l := &lms.Learner{
		Get:  c,
		Base: c.Base().String(),
		Model: func(in agent.Input) agent.Input {
			in.Provider, in.Model = provider, "test-model"
			return in
		},
		Save: func(st lms.LearnState) { saved = append(saved, st) },
	}
	var st lms.LearnState
	recipe, trial, err := l.Learn(ctx, &st)
	if err != nil {
		t.Fatal(err)
	}
	if trial.Courses != 2 || trial.Files != 2 {
		t.Errorf("trial = %+v", trial)
	}
	reqs := provider.Requests()
	if len(reqs) != 4 {
		t.Fatalf("%d model calls, want 4", len(reqs))
	}
	round2 := reqs[1].Messages[0].Text
	for _, want := range []string{"evil.example/steal: REFUSED", "/logout: REFUSED", "course/view.php?id=12"} {
		if !strings.Contains(round2, want) {
			t.Errorf("round 2's task lacks %q:\n%s", want, round2)
		}
	}
	if results := fake.LastResults(reqs[3]); len(results) != 1 || !results[0].IsError || !strings.Contains(results[0].Content, "courses rule failed") {
		t.Errorf("the wrong recipe was not refused with a reason: %+v", results)
	}
	if len(saved) == 0 || saved[len(saved)-1].Rounds != 3 {
		t.Errorf("saved states = %+v", saved)
	}
	for _, r := range site.Requests() {
		if !strings.HasPrefix(r, "GET ") || strings.Contains(r, "logout") || strings.Contains(r, "unenrol") {
			t.Errorf("the LMS got %q", r)
		}
	}

	// Replaying the recipe needs no model.
	site.Reset()
	a := lms.NewRecipeAdapter(c, recipe)
	courses, err := a.Courses(ctx)
	if err != nil || len(courses) != 2 {
		t.Fatalf("replay: %+v, %v", courses, err)
	}
	if _, err := a.Content(ctx, courses[0], func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if len(provider.Requests()) != 4 {
		t.Errorf("the replay called the model")
	}
}

func TestLearnResumesWhereAFailedAttemptStopped(t *testing.T) {
	site := schoolSite()
	defer site.Close()
	ctx := context.Background()
	c := schoolClient(t, site)
	first := fake.New(
		submit("1", map[string]any{"fetch": []string{"/course/view.php?id=12"}}),
		fake.Fail(&llm.Error{Provider: "test", Kind: llm.KindUnavailable, Status: 529}),
	)
	model := func(p llm.Provider) func(agent.Input) agent.Input {
		return func(in agent.Input) agent.Input {
			in.Provider, in.Model = p, "m"
			return in
		}
	}
	var st lms.LearnState
	l := &lms.Learner{Get: c, Base: c.Base().String(), Model: model(first)}
	if _, _, err := l.Learn(ctx, &st); err == nil {
		t.Fatal("the failed attempt reported success")
	}
	if st.Rounds != 1 || len(st.Pages) != 2 {
		t.Fatalf("state after the failure = %d rounds, %d pages", st.Rounds, len(st.Pages))
	}
	second := fake.New(submit("1", map[string]any{"recipe": schoolRecipe}))
	l.Model = model(second)
	if _, _, err := l.Learn(ctx, &st); err != nil {
		t.Fatal(err)
	}
	task := second.Requests()[0].Messages[0].Text
	if !strings.Contains(task, "Round 2 of") || !strings.Contains(task, "=== page 2 ===") {
		t.Errorf("the second attempt did not start from the pages read:\n%s", task)
	}
}
