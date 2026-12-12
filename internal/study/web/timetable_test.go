package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"harness/internal/everytime"
	"harness/internal/study"
	"harness/internal/study/store"
)

// everytimeEnv is the service with a stand-in for Everytime (see everytimeStand).
func everytimeEnv(t *testing.T) (*env, *atomic.Int32) {
	t.Helper()
	mod, calls := everytimeStand(t)
	return newEnv(t, mod), calls
}

// everytimeStand gives the service a stand-in for Everytime that answers the
// identifier SampleTable01 with the made-up timetable of the everytime
// package's tests, "missing" and "private" the way Everytime does, and
// "broken" with a server error. It counts the requests that reach it.
func everytimeStand(t *testing.T) (func(*options), *atomic.Int32) {
	t.Helper()
	sample, err := os.ReadFile("../../everytime/testdata/timetable.xml")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.PostFormValue("identifier") {
		case "SampleTable01":
			_, _ = w.Write(sample)
		case "missing":
			_, _ = w.Write([]byte("<response>-1</response>"))
		case "private":
			_, _ = w.Write([]byte("<response>-2</response>"))
		default:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(srv.Close)
	client := everytime.New()
	client.Endpoint = srv.URL
	return func(o *options) { o.everytime = client }, &calls
}

// The desktop app imports a timetable the same way, into its own data.
func TestEverytimeTimetableInTheDesktopApp(t *testing.T) {
	mod, _ := everytimeStand(t)
	e := desktopEnv(t, mod)
	app := e.launch()
	got := expect[study.Timetable](t, app.do(http.MethodPost, "/api/timetables/everytime", map[string]string{"link": "https://everytime.kr/@SampleTable01"}), http.StatusOK)
	s := got.Subjects[0]
	applied := expect[store.TimetableApplied](t, app.do(http.MethodPost, "/api/timetables/apply", map[string]any{"courses": []store.TimetableCourse{
		{Name: s.Name, Code: s.Code, Professor: s.Professor, Meetings: s.Meetings},
	}}), http.StatusOK)
	courses := expect[[]courseView](t, app.do(http.MethodGet, "/api/courses", nil), http.StatusOK)
	if applied.Created != 1 || len(courses) != 1 || app.courseHome(courses[0].ID).Info.Code != "SMP2010-01" {
		t.Fatalf("applied %+v, courses %+v", applied, courses)
	}
}

func (c *client) courseHome(id int64) study.CourseHome {
	c.e.t.Helper()
	return expect[study.CourseHome](c.e.t, c.do(http.MethodGet, fmt.Sprintf("/api/courses/%d", id), nil), http.StatusOK)
}

func TestEverytimeTimetableImport(t *testing.T) {
	e, calls := everytimeEnv(t)
	alice := e.signIn("alice@example.com")
	old := alice.course("자료구조 (지난번)")
	expect[any](t, alice.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/info", old), store.Syllabus{CourseInfo: store.CourseInfo{
		Code: "smp2010-01", Overview: "트리와 그래프", Importance: 5,
		Meetings: []store.Meeting{{Weekday: 5, Start: "15:00", End: "16:15", Place: "옛 강의실"}},
	}}), http.StatusNoContent)

	rec := alice.do(http.MethodPost, "/api/timetables/everytime", map[string]string{"link": "https://everytime.kr/@SampleTable01"})
	got := expect[study.Timetable](t, rec, http.StatusOK)
	if got.Year != 2026 || got.Semester != "2" || len(got.Subjects) != 3 {
		t.Fatalf("timetable: %+v", got)
	}
	first := got.Subjects[0]
	if first.Name != "자료구조" || first.Code != "SMP2010-01" || first.Professor != "김표본" || first.Match == nil || first.Match.ID != old ||
		len(first.Match.Meetings) != 1 || len(first.Meetings) != 2 ||
		first.Meetings[0] != (store.Meeting{Weekday: 1, Start: "09:00", End: "10:30", Place: "표본관 101"}) {
		t.Fatalf("the subject with the course's number: %+v %+v", first, first.Match)
	}
	if got.Subjects[1].Match != nil || got.Subjects[1].Meetings[1] != (store.Meeting{Weekday: 0, Start: "22:30", End: "24:00", Place: "표본관 B1"}) {
		t.Fatalf("a new subject: %+v", got.Subjects[1])
	}
	for _, private := range []string{"표본주인", "sample-owner", "SampleTable01"} {
		if strings.Contains(rec.Body.String(), private) {
			t.Errorf("the answer carries %q: %s", private, rec.Body.String())
		}
	}
	// Reading stores nothing.
	if courses := expect[[]courseView](t, alice.do(http.MethodGet, "/api/courses", nil), http.StatusOK); len(courses) != 1 {
		t.Fatalf("courses after reading: %+v", courses)
	}

	// The student keeps the first two subjects, renames the second and drops a time of it.
	second := got.Subjects[1]
	update := store.TimetableCourse{CourseID: old, Name: "ignored for an existing course", Code: first.Code, Professor: first.Professor, Meetings: first.Meetings}
	applied := expect[store.TimetableApplied](t, alice.do(http.MethodPost, "/api/timetables/apply", map[string]any{"year": got.Year, "semester": got.Semester, "courses": []store.TimetableCourse{
		update,
		{Name: "글쓰기", Code: second.Code, Professor: second.Professor, Meetings: second.Meetings[:1]},
	}}), http.StatusOK)
	if applied != (store.TimetableApplied{Created: 1, Updated: 1}) {
		t.Fatalf("applied: %+v", applied)
	}
	courses := expect[[]courseView](t, alice.do(http.MethodGet, "/api/courses", nil), http.StatusOK)
	if len(courses) != 2 || courses[0].Name != "글쓰기" || courses[1].Name != "자료구조 (지난번)" {
		t.Fatalf("courses: %+v", courses)
	}
	// Both are in the timetable's semester.
	for _, c := range courses {
		if c.TermYear != 2026 || c.TermSeason != "2" || c.TermBy != "everytime" {
			t.Errorf("the semester of %s: %+v", c.Name, c)
		}
	}
	// The student puts the old course in another semester; applying the timetable again leaves it there.
	expect[any](t, alice.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/term", old), map[string]any{"year": 2026, "season": "summer"}), http.StatusNoContent)
	expect[store.TimetableApplied](t, alice.do(http.MethodPost, "/api/timetables/apply", map[string]any{"year": got.Year, "semester": got.Semester, "courses": []store.TimetableCourse{update}}), http.StatusOK)
	if c := expect[[]courseView](t, alice.do(http.MethodGet, "/api/courses", nil), http.StatusOK)[1]; c.ID != old || c.TermYear != 2026 || c.TermSeason != "summer" || c.TermBy != "user" {
		t.Errorf("the course the student moved: %+v", c)
	}
	refused(t, "unknown semester", alice.do(http.MethodPut, fmt.Sprintf("/api/courses/%d/term", old), map[string]any{"year": 2026, "season": "3"}), http.StatusBadRequest, "invalid_term")
	refused(t, "a new course in an unknown semester", alice.do(http.MethodPost, "/api/courses", map[string]any{"name": "x", "term": map[string]any{"year": 2026, "season": "3"}}), http.StatusBadRequest, "invalid_term")
	if n := len(expect[[]courseView](t, alice.do(http.MethodGet, "/api/courses", nil), http.StatusOK)); n != 2 {
		t.Errorf("%d courses after a refused one, want 2", n)
	}
	updated := alice.courseHome(old).Info
	if updated.Code != "SMP2010-01" || updated.Professor != "김표본" || len(updated.Meetings) != 2 || updated.Overview != "트리와 그래프" || updated.Importance != 5 {
		t.Fatalf("the updated course: %+v", updated)
	}
	created := alice.courseHome(courses[0].ID).Info
	if created.Code != "SMP1001-03" || created.Professor != "이표본" || len(created.Meetings) != 1 {
		t.Fatalf("the new course: %+v", created)
	}

	// Read again, both subjects are recognized by their numbers.
	again := expect[study.Timetable](t, alice.do(http.MethodPost, "/api/timetables/everytime", map[string]string{"link": "everytime.kr/app/@SampleTable01"}), http.StatusOK)
	if again.Subjects[0].Match == nil || again.Subjects[0].Match.ID != old || again.Subjects[1].Match == nil || again.Subjects[1].Match.ID != courses[0].ID {
		t.Fatalf("read again: %+v", again.Subjects)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("%d requests to Everytime, want 2", n)
	}
	for _, private := range []string{"표본주인", "SampleTable01"} {
		if strings.Contains(e.logs.String(), private) {
			t.Errorf("the log carries %q:\n%s", private, e.logs.String())
		}
	}
}

func TestEverytimeTimetableRefusals(t *testing.T) {
	e, calls := everytimeEnv(t)
	alice := e.signIn("alice@example.com")
	read := func(link string) *httptest.ResponseRecorder {
		return alice.do(http.MethodPost, "/api/timetables/everytime", map[string]string{"link": link})
	}
	refused(t, "another site", read("https://example.com/@SampleTable01"), http.StatusBadRequest, "invalid_timetable_link")
	refused(t, "not a link", read("SampleTable01"), http.StatusBadRequest, "invalid_timetable_link")
	if n := calls.Load(); n != 0 {
		t.Fatalf("an invalid link reached Everytime: %d", n)
	}
	refused(t, "unknown", read("https://everytime.kr/@missing"), http.StatusUnprocessableEntity, "timetable_not_found")
	refused(t, "friends only", read("https://everytime.kr/@private"), http.StatusUnprocessableEntity, "timetable_private")
	refused(t, "changed endpoint", read("https://everytime.kr/@broken"), http.StatusBadGateway, "timetable_unavailable")
	if logs := e.logs.String(); !strings.Contains(logs, "status 503") || strings.Contains(logs, "broken") {
		t.Errorf("the log of a failure says what failed, not whose timetable:\n%s", logs)
	}
	for i := 0; ; i++ {
		rec := read("https://everytime.kr/@missing")
		if rec.Code == http.StatusTooManyRequests {
			break
		}
		if i > 30 {
			t.Fatal("no limit on requests to Everytime")
		}
	}
}

func TestApplyTimetableRefusals(t *testing.T) {
	e, _ := everytimeEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	course := alice.course("운영체제")
	meetings := []store.Meeting{{Weekday: 1, Start: "09:00", End: "10:30"}}
	apply := func(c *client, courses ...store.TimetableCourse) *httptest.ResponseRecorder {
		return c.do(http.MethodPost, "/api/timetables/apply", map[string]any{"courses": courses})
	}
	refused(t, "nothing", apply(alice), http.StatusBadRequest, "invalid_timetable")
	refused(t, "the same course twice", apply(alice, store.TimetableCourse{CourseID: course, Meetings: meetings}, store.TimetableCourse{CourseID: course, Meetings: meetings}),
		http.StatusBadRequest, "invalid_timetable")
	refused(t, "a new course without a name", apply(alice, store.TimetableCourse{Name: "  ", Meetings: meetings}), http.StatusBadRequest, "invalid_name")
	refused(t, "a time that ends before it starts", apply(alice, store.TimetableCourse{Name: "x", Meetings: []store.Meeting{{Weekday: 1, Start: "10:00", End: "09:00"}}}),
		http.StatusBadRequest, "invalid_syllabus")
	// Another user's course is not there, and the new course sent with it is not made either.
	refused(t, "another user's course", apply(bob, store.TimetableCourse{Name: "새 과목", Meetings: meetings}, store.TimetableCourse{CourseID: course, Meetings: meetings}),
		http.StatusNotFound, "not_found")
	if courses := expect[[]courseView](t, bob.do(http.MethodGet, "/api/courses", nil), http.StatusOK); len(courses) != 0 {
		t.Fatalf("bob's courses after a refused import: %+v", courses)
	}
	if info := alice.courseHome(course).Info; len(info.Meetings) != 0 || info.Code != "" {
		t.Fatalf("alice's course after bob's import: %+v", info)
	}
}
