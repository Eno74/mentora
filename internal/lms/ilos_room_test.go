package lms

import (
	"errors"
	"testing"

	"harness/internal/semester"
)

// The classroom is the course asked for when the page's course key is that
// course's, or, on a page without a key, its title names the course; a page
// naming neither is not read.
func TestILOSCheckRoom(t *testing.T) {
	ds := Course{ID: "A20263109829011001", Name: "자료구조"}
	other := Course{ID: "A20263109829011002", Name: "자료구조"} // another section, the same name
	cases := []struct {
		name string
		page string
		c    Course
		want error
	}{
		{"hidden key", `<input type="hidden" value="A20263109829011001" name="KJKEY"><div class="lecture_title">자료구조</div>`, ds, nil},
		{"key of another section", `<input type="hidden" name="KJKEY" value="A20263109829011001"><div class="lecture_title">자료구조</div>`, other, ErrWrongCourse},
		{"script key", `<script>var KJKEY = "A20263109829011002";</script><div class="lecture_title">자료구조</div>`, other, nil},
		{"title with the section", `<div class="lecture_title">자료 구조 (01)</div>`, ds, nil},
		{"title of another course", `<div class="lecture_title">운영체제</div>`, ds, ErrWrongCourse},
		{"neither", `<div>강의실</div>`, ds, ErrBroken},
	}
	for _, c := range cases {
		err := ilosCheckRoom(&Page{Body: []byte(c.page)}, c.c)
		if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

// A course's semester is what its classroom writes, else what its key says;
// a page naming several semesters (a list of them) is left to the key.
func TestILOSTerm(t *testing.T) {
	cases := []struct {
		page, key string
		want      semester.Term
	}{
		{`<div class="lecture_title">자료구조 (2026-2학기)</div>`, "A20263109829011001", semester.Term{Year: 2026, Season: semester.Second}},
		{`<div class="lecture_title">자료구조</div>`, "A20261109829011001", semester.Term{Year: 2026, Season: semester.First}},
		{`<select><option>2026-1학기</option><option>2026-2학기</option></select>`, "A20262109829011001", semester.Term{Year: 2026, Season: semester.Summer}},
		{`<div>강의실</div>`, "A20254109829011001", semester.Term{Year: 2025, Season: semester.Winter}},
		{`<div>강의실</div>`, "12345", semester.Term{}},
	}
	for _, c := range cases {
		if got := ilosTerm(&Page{Body: []byte(c.page)}, c.key); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.page, c.key, got, c.want)
		}
	}
}
