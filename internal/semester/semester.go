// Package semester names the semesters of a Korean university year: the
// first (spring), the summer session, the second (fall) and the winter
// session. A year is the academic year, so the winter session of 2025 runs
// into January and February of 2026.
package semester

import (
	"regexp"
	"strings"
	"time"
)

// Season is which semester of the academic year.
type Season string

const (
	First  Season = "1"
	Summer Season = "summer"
	Second Season = "2"
	Winter Season = "winter"
)

// Term is a semester of a year. The zero Term is no semester.
type Term struct {
	Year   int
	Season Season
}

// Valid says whether t is a semester; the zero Term is not.
func (t Term) Valid() bool {
	return t.Year >= 1900 && t.Year <= 9999 && t.Season.order() > 0
}

func (s Season) order() int {
	switch s {
	case First:
		return 1
	case Summer:
		return 2
	case Second:
		return 3
	case Winter:
		return 4
	}
	return 0
}

// Before says whether t comes earlier than u.
func (t Term) Before(u Term) bool {
	return t.Year*10+t.Season.order() < u.Year*10+u.Season.order()
}

// OfDate is the semester a day most likely belongs to: March to June the
// first, July and August the summer session, September to December the
// second, January and February the winter session of the year before.
func OfDate(d time.Time) Term {
	y, m := d.Year(), d.Month()
	switch {
	case m >= time.March && m <= time.June:
		return Term{y, First}
	case m == time.July || m == time.August:
		return Term{y, Summer}
	case m >= time.September:
		return Term{y, Second}
	}
	return Term{y - 1, Winter}
}

// OfDates is the semester of a course's dates (the days of its weeks, its
// exams): the one their middle day falls in. Text that is not a date
// YYYY-MM-DD is skipped; false when none is.
func OfDates(days []string) (Term, bool) {
	var sum int64
	n := 0
	for _, d := range days {
		t, err := time.Parse(time.DateOnly, d)
		if err != nil {
			continue
		}
		sum += t.Unix() / 86400
		n++
	}
	if n == 0 {
		return Term{}, false
	}
	return OfDate(time.Unix(sum/int64(n)*86400, 0).UTC()), true
}

// written is a semester as Korean schools and LMSs write it: "2026-2학기",
// "2026년 1학기", "2026학년도 2학기", "2026 여름학기", "2025 동계 계절학기",
// "2026 Fall".
var written = regexp.MustCompile(`(?i)(20\d\d)\s*(?:학년도|년)?\s*[-./]?\s*(?:([12])\s*학기|(여름|하계|겨울|동계)|(spring|summer|fall|autumn|winter)\b)`)

var seasonWords = map[string]Season{
	"1": First, "2": Second,
	"여름": Summer, "하계": Summer, "겨울": Winter, "동계": Winter,
	"spring": First, "summer": Summer, "fall": Second, "autumn": Second, "winter": Winter,
}

// Find returns the semester a text names, when every semester it names is
// the same one; false when it names none or several.
func Find(text string) (Term, bool) {
	var found Term
	for _, m := range written.FindAllStringSubmatch(text, -1) {
		year := 0
		for _, c := range m[1] {
			year = year*10 + int(c-'0')
		}
		t := Term{year, seasonWords[strings.ToLower(m[2]+m[3]+m[4])]}
		if found.Valid() && t != found {
			return Term{}, false
		}
		found = t
	}
	return found, found.Valid()
}

// Everytime is the semester of a timetable shared from Everytime, whose
// semester is "1", "2", "S" (summer) or "W" (winter). False when the year
// or the semester is not given or not known.
func Everytime(year int, semester string) (Term, bool) {
	s := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(semester), "학기")))
	season, ok := map[string]Season{"1": First, "2": Second, "s": Summer, "w": Winter}[s]
	if !ok {
		season = seasonWords[s]
	}
	t := Term{year, season}
	return t, t.Valid()
}
