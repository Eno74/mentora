package everytime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestParseLink(t *testing.T) {
	for link, want := range map[string]string{
		"https://everytime.kr/@SampleTable01":      "SampleTable01",
		"https://everytime.kr/app/@SampleTable01":  "SampleTable01",
		"  everytime.kr/@abc_DEF-123/  ":           "abc_DEF-123",
		"http://www.everytime.kr/@abc?utm=1#share": "abc",
		"https://EVERYTIME.KR/@abc":                "abc",
	} {
		if got, ok := ParseLink(link); !ok || got != want {
			t.Errorf("ParseLink(%q) = %q, %v; want %q", link, got, ok, want)
		}
	}
	for _, link := range []string{
		"",
		"https://everytime.kr/",
		"https://everytime.kr/@",
		"https://everytime.kr/timetable",
		"https://everytime.kr/@abc/def",
		"https://everytime.kr/apple/@abc",
		"https://everytime.kr/@abc%2Fdef",
		"https://everytime.kr/@" + strings.Repeat("a", 65),
		"https://everytime.kr/@한글",
		"https://everytime.kr.example.com/@abc",
		"https://example.com/@abc",
		"https://user@everytime.kr/@abc",
		"https://everytime.kr:8443/@abc",
		"ftp://everytime.kr/@abc",
		"javascript:alert(1)//everytime.kr/@abc",
	} {
		if got, ok := ParseLink(link); ok {
			t.Errorf("ParseLink(%q) = %q, want no identifier", link, got)
		}
	}
}

func fixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/timetable.xml")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParse(t *testing.T) {
	got, err := Parse(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	want := Timetable{Year: 2026, Semester: "2", Subjects: []Subject{
		{Code: "SMP2010-01", Name: "자료구조", Professor: "김표본", Slots: []Slot{
			{Weekday: 1, Start: 9 * 60, End: 10*60 + 30, Place: "표본관 101"},
			{Weekday: 3, Start: 9 * 60, End: 10*60 + 30, Place: "표본관 101"},
		}},
		{Code: "SMP1001-03", Name: "글쓰기와 소통", Professor: "이표본", Slots: []Slot{
			{Weekday: 2, Start: 13 * 60, End: 14*60 + 30},
			{Weekday: 0, Start: 22*60 + 30, End: 24 * 60, Place: "표본관 B1"},
		}},
		{Code: "SMP3001-01", Name: "원격 강좌", Slots: []Slot{}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse:\n got %+v\nwant %+v", got, want)
	}
}

func TestParseRefusals(t *testing.T) {
	for body, want := range map[string]error{
		`<?xml version="1.0" encoding="UTF-8"?><response>-1</response>`: ErrNotFound,
		`<response> -2 </response>`:                                     ErrPrivate,
		`<response>0</response>`:                                        ErrUnavailable,
		`<html><body>점검 중</body></html>`:                                ErrUnavailable,
		`{"timetable": []}`:                                             ErrUnavailable,
		``:                                                              ErrUnavailable,
	} {
		if _, err := Parse([]byte(body)); !errors.Is(err, want) {
			t.Errorf("Parse(%q): %v, want %v", body, err, want)
		}
	}
}

func TestParseKeepsAtMostMaxSubjects(t *testing.T) {
	body := `<response><table year="2026" semester="1">` +
		strings.Repeat(`<subject><name value="x"/><time><data day="0" starttime="108" endtime="120"/></time></subject>`, MaxSubjects+5) +
		`</table></response>`
	got, err := Parse([]byte(body))
	if err != nil || len(got.Subjects) != MaxSubjects {
		t.Fatalf("%d subjects, %v", len(got.Subjects), err)
	}
}

func stand(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New()
	c.Endpoint = srv.URL + "/find/timetable/table/friend"
	return c
}

func TestFetchAsksTheWayThePageDoes(t *testing.T) {
	data := fixture(t)
	c := stand(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/find/timetable/table/friend" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil || r.PostForm.Get("identifier") != "SampleTable01" || r.PostForm.Get("friendInfo") != "true" {
			t.Errorf("form %v %v", r.PostForm, err)
		}
		if r.Header.Get("Origin") != "https://everytime.kr" || r.Header.Get("Referer") != "https://everytime.kr/@SampleTable01" ||
			!strings.HasPrefix(r.Header.Get("User-Agent"), "Mozilla/5.0") {
			t.Errorf("headers %v", r.Header)
		}
		_, _ = w.Write(data)
	})
	got, err := c.Fetch(context.Background(), "SampleTable01")
	if err != nil || got.Year != 2026 || len(got.Subjects) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestFetchFailures(t *testing.T) {
	big := strings.Repeat(" ", MaxResponseBytes) + "<response>-1</response>"
	for name, h := range map[string]http.HandlerFunc{
		"server error": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "down", http.StatusInternalServerError) },
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://example.com/elsewhere", http.StatusFound)
		},
		"too large": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(big)) },
		"not xml":   func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<!doctype html><p>로그인")) },
	} {
		c := stand(t, h)
		_, err := c.Fetch(context.Background(), "SampleTable01")
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "SampleTable01") {
			t.Errorf("%s: the error names the identifier: %v", name, err)
		}
	}
	c := stand(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<response>-2</response>")) })
	if _, err := c.Fetch(context.Background(), "SampleTable01"); !errors.Is(err, ErrPrivate) {
		t.Errorf("friends only: %v", err)
	}
	called := false
	c = stand(t, func(http.ResponseWriter, *http.Request) { called = true })
	if _, err := c.Fetch(context.Background(), "../../admin"); !errors.Is(err, ErrNotFound) || called {
		t.Errorf("an invalid identifier: %v, sent %v", err, called)
	}
}
