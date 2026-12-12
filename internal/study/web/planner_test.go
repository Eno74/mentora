package web

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/llm/fake"
	"harness/internal/study"
	"harness/internal/study/store"
)

// syllabusModel reads the midterm's date from a line "midterm: YYYY-MM-DD"
// of the syllabus and submits it with a fixed week table.
func syllabusModel(string, string) (llm.Provider, error) {
	date := regexp.MustCompile(`midterm: (\d{4}-\d{2}-\d{2})`)
	return fake.Func(func(_ context.Context, req llm.Request) (*llm.Response, error) {
		m := date.FindStringSubmatch(req.Messages[0].Text)
		midterm := ""
		if m != nil {
			midterm = m[1]
		}
		return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{
			"title": "운영체제", "overview": "프로세스와 메모리", "textbook": "공룡책",
			"grading":  []map[string]any{{"name": "중간고사", "weight": 40}, {"name": "기말고사", "weight": 60}},
			"meetings": []map[string]any{{"weekday": 2, "start": "10:30", "end": "11:45", "place": ""}, {"weekday": 9, "start": "x", "end": "y", "place": ""}},
			"weeks": []map[string]any{
				{"week": 1, "date": "2026-03-03", "topic": "개요", "question": ""},
				{"week": 2, "date": "2026-03-10", "topic": "프로세스", "question": "프로세스란?"},
				{"week": 3, "date": "not a date", "topic": "스레드", "question": ""},
			},
			"events": []map[string]any{
				{"kind": "exam", "title": "중간고사", "date": midterm, "time": "10:00", "scope_from": 1, "scope_to": 3, "scope_text": ""},
				{"kind": "assignment", "title": "과제 1", "date": "2026-04-01", "time": "", "scope_from": 0, "scope_to": 0, "scope_text": ""},
			},
		})), nil
	}), nil
}

func (c *client) uploadImport(courseID int64, filename string, data []byte) int64 {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile("file", filename)
	_, _ = part.Write(data)
	_ = form.Close()
	rec := c.send(http.MethodPost, fmt.Sprintf("/api/courses/%d/imports", courseID), form.FormDataContentType(), &body)
	return expect[study.ImportView](c.e.t, rec, http.StatusCreated).ID
}

// extract uploads a syllabus, has it read and returns what was read.
func (c *client) extract(courseID int64, text string) *store.Syllabus {
	c.e.t.Helper()
	importID := c.uploadImport(courseID, "syllabus.txt", []byte(text))
	rec := c.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/imports/%d/extract", courseID, importID), map[string]string{"provider": "anthropic", "today": "2026-03-01"})
	job := c.await(expect[jobView](c.e.t, rec, http.StatusCreated).ID)
	if job.Status != "done" || job.Result == nil || job.Result.Syllabus == nil {
		c.e.t.Fatalf("extraction: %+v", job)
	}
	return job.Result.Syllabus
}

type courseHome struct {
	study.CourseHome
	Jobs []jobView `json:"jobs"`
}

func (c *client) home(courseID int64) courseHome {
	c.e.t.Helper()
	return expect[courseHome](c.e.t, c.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", courseID), nil), http.StatusOK)
}

// Reading a syllabus saves nothing; the student's confirmed version does.
// A syllabus uploaded again with a moved exam does not move it: the change
// waits until the student accepts it, and a rejected one leaves the date.
func TestSyllabusIsConfirmedAndChangedDatesWaitForApproval(t *testing.T) {
	e := newEnv(t, func(o *options) { o.provider = syllabusModel })
	alice := e.signIn("alice@example.com")
	alice.key("anthropic", testKey("alice"))
	course := alice.course("OS")

	draft := alice.extract(course, "Operating Systems\nmidterm: 2026-04-20\n")
	if len(draft.Events) != 2 || draft.Events[0].Date != "2026-04-20" || len(draft.Meetings) != 1 || draft.Weeks[2].Date != "" {
		t.Fatalf("extracted: %+v", draft)
	}
	if h := alice.home(course); len(h.Events) != 0 || len(h.Weeks) != 0 || h.Info.Overview != "" {
		t.Fatalf("an extraction saved something before it was confirmed: %+v", h.CourseHome)
	}

	// The student corrects the assignment's title on the confirm screen and saves.
	draft.Events[1].Title = "과제 1 (보고서)"
	applied := expect[store.Applied](t, alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/syllabus", course), map[string]any{"source": "syllabus.txt", "syllabus": draft}), http.StatusOK)
	if applied.EventsAdded != 2 || applied.WeeksAdded != 3 || applied.Proposed != 0 {
		t.Fatalf("applied: %+v", applied)
	}
	h := alice.home(course)
	if len(h.Events) != 2 || h.Events[0].Title != "과제 1 (보고서)" || h.Info.Overview != "프로세스와 메모리" || len(h.Info.Grading) != 2 {
		t.Fatalf("saved: %+v", h.CourseHome)
	}

	// The revised syllabus moves the midterm.
	revised := alice.extract(course, "Operating Systems (revised)\nmidterm: 2026-04-22\n")
	revised.Events[1].Title = "과제 1 (보고서)"
	applied = expect[store.Applied](t, alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/syllabus", course), map[string]any{"source": "revised.txt", "syllabus": revised}), http.StatusOK)
	if applied.EventsAdded != 0 || applied.Proposed != 1 {
		t.Fatalf("applied again: %+v", applied)
	}
	h = alice.home(course)
	if len(h.Events) != 2 || h.Events[1].Date != "2026-04-20" {
		t.Fatalf("the date was overwritten: %+v", h.Events)
	}
	if len(h.Changes) != 1 || h.Changes[0].OldDate != "2026-04-20" || h.Changes[0].NewDate != "2026-04-22" || h.Changes[0].Source != "revised.txt" {
		t.Fatalf("changes: %+v", h.Changes)
	}

	// Another user cannot decide it.
	bob := e.signIn("bob@example.com")
	refused(t, "bob accepts", bob.do(http.MethodPost, fmt.Sprintf("/api/changes/%d/accept", h.Changes[0].ID), nil), http.StatusNotFound, "not_found")

	accepted := h.Changes[0].ID
	expect[any](t, alice.do(http.MethodPost, fmt.Sprintf("/api/changes/%d/accept", accepted), nil), http.StatusNoContent)
	h = alice.home(course)
	if h.Events[1].Date != "2026-04-22" || len(h.Changes) != 0 {
		t.Fatalf("after accepting: %+v %+v", h.Events, h.Changes)
	}
	refused(t, "accept twice", alice.do(http.MethodPost, fmt.Sprintf("/api/changes/%d/accept", accepted), nil), http.StatusNotFound, "not_found")

	// Moved once more, and this time rejected.
	again := alice.extract(course, "Operating Systems (third version)\nmidterm: 2026-05-01\n")
	again.Events[1].Title = "과제 1 (보고서)"
	expect[store.Applied](t, alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/syllabus", course), map[string]any{"source": "v3.txt", "syllabus": again}), http.StatusOK)
	h = alice.home(course)
	if len(h.Changes) != 1 {
		t.Fatalf("changes: %+v", h.Changes)
	}
	expect[any](t, alice.do(http.MethodPost, fmt.Sprintf("/api/changes/%d/reject", h.Changes[0].ID), nil), http.StatusNoContent)
	if h = alice.home(course); h.Events[1].Date != "2026-04-22" || len(h.Changes) != 0 {
		t.Fatalf("after rejecting: %+v %+v", h.Events, h.Changes)
	}

	// The editor saves dates as written, and refuses one that is not a date.
	bad := h.CourseHome
	edited := store.Syllabus{CourseInfo: bad.Info, Weeks: bad.Weeks, Events: bad.Events}
	edited.Events[1].Date = "2026-13-01"
	refused(t, "bad date", alice.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/info", course), edited), http.StatusBadRequest, "invalid_syllabus")
	refused(t, "bob edits", bob.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/info", course), store.Syllabus{CourseInfo: store.CourseInfo{Importance: 3}}), http.StatusNotFound, "not_found")
}

type planView struct {
	Items    []store.PlanItem `json:"items"`
	Missed   []store.PlanItem `json:"missed"`
	Unplaced []store.Unplaced `json:"unplaced"`
}

// The planner end to end: classes and blocked times are left free, a day
// that passes unchecked is planned again in the days left, and what was
// checked off stays.
func TestPlanAroundBlockedTimeAndAfterAMissedDay(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	course := alice.course("OS")
	info := store.Syllabus{
		CourseInfo: store.CourseInfo{Importance: 1, Grading: []store.Grade{}, Meetings: []store.Meeting{{Weekday: 1, Start: "09:00", End: "12:00"}}},
		Weeks:      []store.Week{{Week: 1, Topic: "개요"}, {Week: 2, Topic: "프로세스"}, {Week: 3, Topic: "스레드"}, {Week: 4, Topic: "동기화"}},
		Events:     []store.Event{{Kind: "exam", Title: "중간고사", Date: "2026-04-10", ScopeFrom: 1, ScopeTo: 4}},
	}
	expect[any](t, alice.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/info", course), info), http.StatusNoContent)
	// Work every evening and all of Saturday (bit 6).
	time := map[string]any{
		"settings": store.PlannerSettings{DayStart: 9 * 60, DayEnd: 22 * 60, DailyMax: 120},
		"blocks":   []store.Block{{Label: "알바", Kind: "work", Days: 127, Start: 18 * 60, End: 22 * 60}, {Label: "주말 알바", Kind: "work", Days: 1 << 6, Start: 9 * 60, End: 18 * 60}},
	}
	expect[any](t, alice.do(http.MethodPut, "/api/planner/time", time), http.StatusNoContent)

	proposed := expect[planView](t, alice.do(http.MethodPost, "/api/planner/propose", map[string]any{"today": "2026-04-01", "now": 0}), http.StatusOK)
	if got := expect[struct {
		Items []store.PlanItem `json:"items"`
	}](t, alice.do(http.MethodGet, "/api/planner?from=2026-04-01&to=2026-04-30&today=2026-04-01", nil), http.StatusOK); len(got.Items) != 0 {
		t.Fatalf("a proposal was saved: %+v", got.Items)
	}
	plan := expect[planView](t, alice.do(http.MethodPost, "/api/planner/apply", map[string]any{"today": "2026-04-01", "now": 0}), http.StatusOK)
	if len(plan.Items) != len(proposed.Items) || len(plan.Items) != 4 || len(plan.Unplaced) != 0 {
		t.Fatalf("plan %+v, proposed %+v", plan, proposed)
	}
	for _, p := range plan.Items {
		if p.Date >= "2026-04-10" || p.End > 18*60 || p.Start < 9*60 || p.Date == "2026-04-04" || (p.Date == "2026-04-06" && p.Start < 12*60) || p.End-p.Start != 45 {
			t.Errorf("placed in blocked time or after the exam: %+v", p)
		}
	}

	// Alice checks off the first unit and skips the second; then a day passes.
	first, second := plan.Items[0], plan.Items[1]
	expect[any](t, alice.do(http.MethodPost, fmt.Sprintf("/api/plan-items/%d/done", first.ID), map[string]bool{"done": true}), http.StatusNoContent)
	bob := e.signIn("bob@example.com")
	refused(t, "bob checks off", bob.do(http.MethodPost, fmt.Sprintf("/api/plan-items/%d/done", second.ID), map[string]bool{"done": true}), http.StatusNotFound, "not_found")

	next := second.Date
	day := map[string]any{"today": nextDay(next), "now": 0}
	again := expect[planView](t, alice.do(http.MethodPost, "/api/planner/apply", day), http.StatusOK)
	if len(again.Missed) != 1 || again.Missed[0].Task != second.Task {
		t.Fatalf("missed: %+v", again.Missed)
	}
	found := false
	for _, p := range again.Items {
		if p.Task == first.Task {
			t.Errorf("the unit checked off was planned again: %+v", p)
		}
		if p.Task == second.Task {
			found = true
			if p.Date <= next {
				t.Errorf("the missed unit is still on a past day: %+v", p)
			}
		}
	}
	if !found {
		t.Fatalf("the missed unit was dropped: %+v", again.Items)
	}
	got := expect[struct {
		Items []store.PlanItem `json:"items"`
		State store.PlanState  `json:"state"`
	}](t, alice.do(http.MethodGet, "/api/planner?from=2026-04-01&to=2026-04-30&today="+nextDay(next), nil), http.StatusOK)
	if got.State.Missed != 0 || len(got.Items) != 4 || !got.Items[0].Done {
		t.Fatalf("saved plan: %+v", got)
	}

	ics := alice.do(http.MethodGet, "/api/planner/calendar.ics", nil)
	if ics.Code != http.StatusOK || !strings.HasPrefix(ics.Body.String(), "BEGIN:VCALENDAR\r\n") || strings.Count(ics.Body.String(), "BEGIN:VEVENT") != 5 ||
		!strings.Contains(ics.Body.String(), "DTSTART;VALUE=DATE:20260410") {
		t.Fatalf("ics: %d %s", ics.Code, ics.Body.String())
	}
	if bobs := bob.do(http.MethodGet, "/api/planner/calendar.ics", nil).Body.String(); strings.Contains(bobs, "VEVENT") {
		t.Fatalf("bob's calendar holds alice's plan: %s", bobs)
	}
}

func nextDay(d string) string {
	var y, m, day int
	fmt.Sscanf(d, "%d-%d-%d", &y, &m, &day)
	return fmt.Sprintf("%04d-%02d-%02d", y, m, day+1) // tests stay inside one month
}

// A timetable picture is kept as it is and handed to the model as a picture;
// a file that is neither a document nor a picture is refused.
func TestTimetablePictureGoesToTheModelAsAPicture(t *testing.T) {
	var got []llm.Image
	e := newEnv(t, func(o *options) {
		o.provider = func(string, string) (llm.Provider, error) {
			return fake.Func(func(_ context.Context, req llm.Request) (*llm.Response, error) {
				got = req.Messages[0].Images
				return fake.Reply("", fake.Call("s", agent.SubmitTool, map[string]any{
					"title": "OS", "overview": "", "textbook": "", "grading": []any{}, "weeks": []any{}, "events": []any{},
					"meetings": []map[string]any{{"weekday": 3, "start": "13:00", "end": "14:15", "place": "B101"}},
				})), nil
			}), nil
		}
	})
	alice := e.signIn("alice@example.com")
	alice.key("anthropic", testKey("alice"))
	course := alice.course("OS")
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 100)...)
	id := alice.uploadImport(course, "timetable.png", png)
	rec := alice.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/imports/%d/extract", course, id), map[string]string{"provider": "anthropic", "today": "2026-03-01"})
	job := alice.await(expect[jobView](t, rec, http.StatusCreated).ID)
	if job.Status != "done" || len(job.Result.Syllabus.Meetings) != 1 {
		t.Fatalf("job: %+v", job)
	}
	if len(got) != 1 || got[0].MediaType != "image/png" || !bytes.Equal(got[0].Data, png) {
		t.Fatalf("the model got %d pictures", len(got))
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile("file", "x.bin")
	_, _ = part.Write([]byte{0, 1, 2, 3})
	_ = form.Close()
	refused(t, "binary", alice.send(http.MethodPost, fmt.Sprintf("/api/courses/%d/imports", course), form.FormDataContentType(), &body), http.StatusUnsupportedMediaType, "unsupported_type")
	bob := e.signIn("bob@example.com")
	bob.key("anthropic", testKey("bob"))
	refused(t, "bob extracts", bob.do(http.MethodPost, fmt.Sprintf("/api/courses/%d/imports/%d/extract", course, id), map[string]string{"provider": "anthropic", "today": "2026-03-01"}), http.StatusNotFound, "not_found")
}

// A course's importance is set by its owner only, 1 to 5. Before there is a
// plan nothing is planned; once there is one, a change makes it again at once
// and tells how each course's minutes moved, and when two exams leave too
// little time the more important one keeps more of what it asks for. The
// change can be undone once, keeping what was checked off since; another
// replan ends the chance to undo.
func TestImportanceReplansAndUndoes(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	major, minor := alice.course("Major"), alice.course("Minor")
	for _, course := range []int64{major, minor} {
		info := store.Syllabus{
			CourseInfo: store.CourseInfo{Importance: 3, Grading: []store.Grade{}, Meetings: []store.Meeting{}},
			Weeks:      []store.Week{{Week: 1, Topic: "하나"}, {Week: 2, Topic: "둘"}, {Week: 3, Topic: "셋"}, {Week: 4, Topic: "넷"}},
			Events:     []store.Event{{Kind: "exam", Title: "중간고사", Date: "2026-04-06", ScopeFrom: 1, ScopeTo: 4}},
		}
		expect[any](t, alice.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/info", course), info), http.StatusNoContent)
	}
	time := map[string]any{"settings": store.PlannerSettings{DayStart: 9 * 60, DayEnd: 22 * 60, DailyMax: 120}, "blocks": []store.Block{}}
	expect[any](t, alice.do(http.MethodPut, "/api/planner/time", time), http.StatusNoContent)

	type shift struct {
		CourseID int64  `json:"course_id"`
		Name     string `json:"name"`
		Before   int    `json:"before"`
		After    int    `json:"after"`
	}
	type result struct {
		Replanned bool    `json:"replanned"`
		Courses   []shift `json:"courses"`
	}
	rate := func(c *client, courses ...store.CourseImportance) *httptest.ResponseRecorder {
		return c.do(http.MethodPost, "/api/planner/importance", map[string]any{"courses": courses, "today": "2026-04-01", "now": 0})
	}
	undo := func() *httptest.ResponseRecorder {
		return alice.do(http.MethodPost, "/api/planner/importance/undo", nil)
	}
	for name, courses := range map[string][]store.CourseImportance{
		"importance 0": {{CourseID: minor, Importance: 0}},
		"importance 6": {{CourseID: minor, Importance: 6}},
		"no course":    {},
		"twice":        {{CourseID: minor, Importance: 2}, {CourseID: minor, Importance: 4}},
	} {
		refused(t, name, rate(alice, courses...), http.StatusBadRequest, "invalid_syllabus")
	}
	bob := e.signIn("bob@example.com")
	refused(t, "bob sets importance", rate(bob, store.CourseImportance{CourseID: major, Importance: 1}), http.StatusNotFound, "not_found")
	if r := expect[result](t, rate(alice, store.CourseImportance{CourseID: major, Importance: 5}, store.CourseImportance{CourseID: minor, Importance: 1}), http.StatusOK); r.Replanned {
		t.Fatalf("planned without a plan: %+v", r)
	}
	refused(t, "undo without a replan", undo(), http.StatusNotFound, "not_found")

	type planner struct {
		Courses []struct {
			ID         int64 `json:"id"`
			Importance int   `json:"importance"`
		} `json:"courses"`
		Items []store.PlanItem `json:"items"`
	}
	look := func() (map[int64]int, map[string]bool) {
		p := expect[planner](t, alice.do(http.MethodGet, "/api/planner?from=2026-04-01&to=2026-04-06&today=2026-04-01", nil), http.StatusOK)
		rated, items := map[int64]int{}, map[string]bool{}
		for _, c := range p.Courses {
			rated[c.ID] = c.Importance
		}
		for _, i := range p.Items {
			items[fmt.Sprintf("%s %s %d-%d done=%v", i.Task, i.Date, i.Start, i.End, i.Done)] = true
		}
		return rated, items
	}
	if rated, _ := look(); len(rated) != 2 || rated[major] != 5 || rated[minor] != 1 {
		t.Fatalf("planner courses: %+v", rated)
	}

	type share struct {
		CourseID   int64 `json:"course_id"`
		Importance int   `json:"importance"`
		Wanted     int   `json:"wanted"`
		Planned    int   `json:"planned"`
		Saved      int   `json:"saved"`
	}
	type proposal struct {
		planView
		Courses []share `json:"courses"`
	}
	today := map[string]any{"today": "2026-04-01", "now": 0}
	shares := func(p proposal) map[int64]share {
		out := map[int64]share{}
		for _, c := range p.Courses {
			out[c.CourseID] = c
		}
		if len(p.Unplaced) != 0 {
			t.Errorf("unplaced: %+v", p.Unplaced)
		}
		return out
	}
	first := shares(expect[proposal](t, alice.do(http.MethodPost, "/api/planner/apply", today), http.StatusOK))
	// Four units each: 90 minutes at importance 5, 45 at 1; five days of 120 minutes cannot hold them whole.
	if a, b := first[major], first[minor]; a.Wanted != 360 || b.Wanted != 180 || a.Planned+b.Planned > 600 ||
		a.Planned >= a.Wanted && b.Planned >= b.Wanted || a.Planned*b.Wanted <= b.Planned*a.Wanted {
		t.Fatalf("shares at 5 and 1: %+v", first)
	}
	_, firstPlan := look()

	// Turned round, the plan is made again at once.
	swapped := expect[result](t, rate(alice, store.CourseImportance{CourseID: major, Importance: 1}, store.CourseImportance{CourseID: minor, Importance: 5}), http.StatusOK)
	moved := map[int64]shift{}
	for _, c := range swapped.Courses {
		moved[c.CourseID] = c
	}
	if a, b := moved[major], moved[minor]; !swapped.Replanned || a.Name != "Major" || a.Before != first[major].Planned || a.After >= a.Before ||
		b.Before != first[minor].Planned || b.After <= b.Before {
		t.Fatalf("after swapping: %+v, first plan %+v", swapped, first)
	}
	now := shares(expect[proposal](t, alice.do(http.MethodPost, "/api/planner/propose", today), http.StatusOK))
	if a, b := now[major], now[minor]; a.Importance != 1 || b.Importance != 5 || a.Saved != moved[major].After || b.Saved != moved[minor].After {
		t.Fatalf("the saved plan after swapping: %+v, %+v", now, swapped)
	}

	// A unit checked off after the change stays done when it is undone; the rest is the plan from before.
	p := expect[planner](t, alice.do(http.MethodGet, "/api/planner?from=2026-04-01&to=2026-04-06&today=2026-04-01", nil), http.StatusOK)
	doneItem := p.Items[0]
	expect[any](t, alice.do(http.MethodPost, fmt.Sprintf("/api/plan-items/%d/done", doneItem.ID), map[string]bool{"done": true}), http.StatusNoContent)
	expect[any](t, undo(), http.StatusNoContent)
	rated, plan := look()
	if rated[major] != 5 || rated[minor] != 1 {
		t.Fatalf("importance after undoing: %+v", rated)
	}
	want := map[string]bool{}
	for k := range firstPlan {
		if !strings.HasPrefix(k, doneItem.Task+" ") {
			want[k] = true
		}
	}
	for _, i := range p.Items {
		if i.Task == doneItem.Task {
			want[fmt.Sprintf("%s %s %d-%d done=true", i.Task, i.Date, i.Start, i.End)] = true
		}
	}
	if fmt.Sprint(plan) != fmt.Sprint(want) {
		t.Fatalf("the plan after undoing:\n%v\nwant\n%v", plan, want)
	}
	refused(t, "undo twice", undo(), http.StatusNotFound, "not_found")

	// The same importance again leaves the plan; a change followed by another replan cannot be undone.
	if r := expect[result](t, rate(alice, store.CourseImportance{CourseID: major, Importance: 5}), http.StatusOK); r.Replanned {
		t.Fatalf("replanned for nothing: %+v", r)
	}
	if r := expect[result](t, rate(alice, store.CourseImportance{CourseID: major, Importance: 3}), http.StatusOK); !r.Replanned {
		t.Fatalf("not replanned: %+v", r)
	}
	expect[proposal](t, alice.do(http.MethodPost, "/api/planner/apply", today), http.StatusOK)
	refused(t, "undo after another replan", undo(), http.StatusNotFound, "not_found")

	// A new course can be given its importance as it is made.
	rated4 := expect[courseView](t, alice.do(http.MethodPost, "/api/courses", map[string]any{"name": "Rated", "importance": 4}), http.StatusCreated).ID
	if rated, _ := look(); rated[rated4] != 4 {
		t.Fatalf("the new course: %+v", rated)
	}
	refused(t, "a new course of importance 9", alice.do(http.MethodPost, "/api/courses", map[string]any{"name": "Bad", "importance": 9}), http.StatusBadRequest, "invalid_syllabus")
}
