package semester

import (
	"testing"
	"time"
)

func TestOfDate(t *testing.T) {
	for day, want := range map[string]Term{
		"2026-03-02": {2026, First},
		"2026-06-30": {2026, First},
		"2026-07-01": {2026, Summer},
		"2026-08-31": {2026, Summer},
		"2026-09-01": {2026, Second},
		"2026-12-31": {2026, Second},
		"2027-01-05": {2026, Winter},
		"2027-02-28": {2026, Winter},
	} {
		d, _ := time.Parse(time.DateOnly, day)
		if got := OfDate(d); got != want {
			t.Errorf("OfDate(%s) = %v, want %v", day, got, want)
		}
	}
}

func TestOfDates(t *testing.T) {
	// A second semester whose first week starts in late August is still the second.
	if got, ok := OfDates([]string{"2026-08-31", "2026-09-07", "2026-10-19", "2026-12-14", ""}); !ok || got != (Term{2026, Second}) {
		t.Errorf("fall weeks: %v %v", got, ok)
	}
	// A winter session over the new year is the winter of the year before.
	if got, ok := OfDates([]string{"2026-12-28", "2027-01-04", "2027-01-11"}); !ok || got != (Term{2026, Winter}) {
		t.Errorf("winter weeks: %v %v", got, ok)
	}
	if _, ok := OfDates([]string{"", "soon"}); ok {
		t.Error("no date gave a semester")
	}
}

func TestFind(t *testing.T) {
	for text, want := range map[string]Term{
		"자료구조 (2026-2학기)":                {2026, Second},
		"2026년 1학기 강의계획서":                {2026, First},
		"2026학년도 2 학기":                   {2026, Second},
		"2026 여름학기":                      {2026, Summer},
		"2025학년도 동계 계절학기":                {2025, Winter},
		"Data Structures 2026 Fall":      {2026, Second},
		"2026-2학기 ... 2026-2학기 중간고사":     {2026, Second},
		"2026-2학기, 선수과목 2025-1학기":        {},
		"중간고사 2026-10-20, 기말 2026-12-15": {},
		"": {},
	} {
		got, ok := Find(text)
		if got != want || ok != want.Valid() {
			t.Errorf("Find(%q) = %v %v, want %v", text, got, ok, want)
		}
	}
}

func TestEverytime(t *testing.T) {
	for _, c := range []struct {
		year     int
		semester string
		want     Term
	}{
		{2026, "2", Term{2026, Second}},
		{2026, "1", Term{2026, First}},
		{2026, "S", Term{2026, Summer}},
		{2025, "W", Term{2025, Winter}},
		{2026, "여름", Term{2026, Summer}},
		{0, "1", Term{}},
		{2026, "", Term{}},
		{2026, "3", Term{}},
	} {
		got, ok := Everytime(c.year, c.semester)
		if ok != c.want.Valid() || ok && got != c.want {
			t.Errorf("Everytime(%d, %q) = %v %v, want %v", c.year, c.semester, got, ok, c.want)
		}
	}
}

func TestBefore(t *testing.T) {
	order := []Term{{2025, Second}, {2025, Winter}, {2026, First}, {2026, Summer}, {2026, Second}}
	for i := 1; i < len(order); i++ {
		if !order[i-1].Before(order[i]) || order[i].Before(order[i-1]) {
			t.Errorf("%v and %v out of order", order[i-1], order[i])
		}
	}
}
