package sorting

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Which week of its course a class transcript is of. The clues, each with how
// sure it makes the guess: a week number in the file's name or first lines,
// an online lecture of the school's LMS with the same title, the date the
// class was recorded against the week table or the semester's calendar and
// the course's class days, and the topics of the week table against what was
// said first. Clues that point at the same week add up; clues that disagree
// make the guess an estimate.

// Video is an online lecture of a week of the course in the school's LMS.
type Video struct {
	Week  int
	Title string
}

// Term is when the semester's first week starts, as far as the student's
// courses tell.
type Term struct {
	Monday string // YYYY-MM-DD, the Monday of week 1; "" when unknown
	// Known: read off a dated week table of one of the courses. Otherwise it
	// is the usual start of a semester in Korea (2 March, 1 September).
	Known bool
}

// TermWeeks is how many weeks a semester has where no week table says.
const TermWeeks = 16

func monday(d time.Time) time.Time {
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

// TermOf is the semester a date falls in: the latest first week of a dated
// week table of the courses on or before the date, at most a semester before
// it, else the usual start of the semester of the date's month.
func TermOf(date string, courses []Course) Term {
	d, ok := parseDay(date)
	if !ok {
		return Term{}
	}
	var best time.Time
	for _, c := range courses {
		for _, w := range c.Weeks {
			wd, ok := parseDay(w.Date)
			if !ok || w.Week < 1 {
				continue
			}
			first := monday(wd).AddDate(0, 0, -7*(w.Week-1))
			if !first.After(d) && d.Sub(first) < (TermWeeks+4)*7*24*time.Hour && first.After(best) {
				best = first
			}
			break // the first dated row of a table is enough
		}
	}
	if !best.IsZero() {
		return Term{Monday: best.Format(time.DateOnly), Known: true}
	}
	year, month := d.Year(), d.Month()
	var start time.Time
	switch {
	case month == time.January:
		start = time.Date(year-1, time.September, 1, 0, 0, 0, 0, time.UTC)
	case month <= time.July:
		start = time.Date(year, time.March, 2, 0, 0, 0, 0, time.UTC)
	default:
		start = time.Date(year, time.September, 1, 0, 0, 0, 0, time.UTC)
	}
	// A semester starting on a weekend starts the Monday after.
	switch start.Weekday() {
	case time.Saturday:
		start = start.AddDate(0, 0, 2)
	case time.Sunday:
		start = start.AddDate(0, 0, 1)
	}
	return Term{Monday: monday(start).Format(time.DateOnly)}
}

// CalendarWeek is the week of the term a date falls in, weeks running Monday
// to Sunday from the term's first; 0 before it or after last.
func CalendarWeek(t Term, date string, last int) int {
	first, ok1 := parseDay(t.Monday)
	d, ok2 := parseDay(date)
	if !ok1 || !ok2 || d.Before(first) {
		return 0
	}
	n := int(d.Sub(first).Hours()/24)/7 + 1
	if n > last {
		return 0
	}
	return n
}

// fixedHolidays are the public holidays of Korea on the same day every year.
var fixedHolidays = map[string]string{
	"01-01": "신정", "03-01": "삼일절", "05-05": "어린이날", "06-06": "현충일",
	"08-15": "광복절", "10-03": "개천절", "10-09": "한글날", "12-25": "성탄절",
}

// holidays are the public holidays that move: the lunar ones, substitute
// holidays and election days, as far as they are known.
var holidays = map[string]string{
	"2025-01-28": "설날", "2025-01-29": "설날", "2025-01-30": "설날", "2025-03-03": "대체공휴일",
	"2025-05-06": "대체공휴일", "2025-06-03": "대통령 선거",
	"2025-10-05": "추석", "2025-10-06": "추석", "2025-10-07": "추석", "2025-10-08": "대체공휴일",
	"2026-02-16": "설날", "2026-02-17": "설날", "2026-02-18": "설날", "2026-03-02": "대체공휴일",
	"2026-05-24": "부처님오신날", "2026-05-25": "대체공휴일", "2026-06-03": "지방선거", "2026-08-17": "대체공휴일",
	"2026-09-24": "추석", "2026-09-25": "추석", "2026-09-26": "추석", "2026-10-05": "대체공휴일",
	"2027-02-06": "설날", "2027-02-07": "설날", "2027-02-08": "설날", "2027-02-09": "대체공휴일",
	"2027-05-13": "부처님오신날", "2027-08-16": "대체공휴일",
	"2027-09-14": "추석", "2027-09-15": "추석", "2027-09-16": "추석", "2027-10-04": "대체공휴일",
	"2027-10-11": "대체공휴일", "2027-12-27": "대체공휴일",
	"2028-01-26": "설날", "2028-01-27": "설날", "2028-01-28": "설날", "2028-04-12": "국회의원 선거",
	"2028-05-02": "부처님오신날", "2028-10-02": "추석", "2028-10-03": "추석", "2028-10-04": "추석", "2028-10-05": "대체공휴일",
}

// Holiday names the public holiday on a day, or "".
func Holiday(d time.Time) string {
	if name, ok := holidays[d.Format(time.DateOnly)]; ok {
		return name
	}
	return fixedHolidays[d.Format("01-02")]
}

// missedClass is the first class day of the course in the week of d that is
// a public holiday, with the holiday's name; a class missed then is made up
// on another day, maybe in another week.
func missedClass(c Course, d time.Time) (time.Time, string) {
	start := monday(d)
	for i := range 7 {
		day := start.AddDate(0, 0, i)
		if !meets(c, int(day.Weekday())) {
			continue
		}
		if name := Holiday(day); name != "" {
			return day, name
		}
	}
	return time.Time{}, ""
}

func meets(c Course, weekday int) bool {
	return slices.ContainsFunc(c.Meetings, func(m Meeting) bool { return m.Weekday == weekday })
}

func dayText(d time.Time) string {
	return strconv.Itoa(int(d.Month())) + "/" + strconv.Itoa(d.Day()) + "(" + weekdayNames[d.Weekday()] + ")"
}

// clue is one reason to take a week, and how sure it makes that week.
type clue struct {
	week   int
	score  float64
	reason string
	// limit, when not 0, bounds the week unless a strong clue of its own
	// backs it: a class on a day the course does not meet or in a week with a
	// holiday may be a make-up class of another week.
	limit float64
}

// classDay is the day the class recorded at t was: the day itself when the
// file says it, else the latest class day of the course on or before the day
// the file was last changed, within a week. said says where the day was read.
func classDay(c Course, t Stamp) (day time.Time, said string, ok bool) {
	d, ok := parseDay(t.Date)
	if !ok {
		return d, "", false
	}
	switch {
	case t.From == "name":
		said = "파일 이름 날짜"
	case t.From == "text":
		said = "녹취 첫머리 날짜"
	}
	if t.Exact || len(c.Meetings) == 0 {
		if said == "" {
			said = "파일 시각"
		}
		return d, said, true
	}
	for back := range 7 {
		day := d.AddDate(0, 0, -back)
		if !meets(c, int(day.Weekday())) {
			continue
		}
		if back == 0 {
			return day, "파일 시각", true
		}
		return day, "파일 시각 " + strconv.Itoa(int(d.Month())) + "/" + strconv.Itoa(d.Day()) + " →", true
	}
	return d, "파일 시각", true
}

// shortDay is "9/1" of a YYYY-MM-DD date.
func shortDay(date string) string {
	d, _ := parseDay(date)
	return strconv.Itoa(int(d.Month())) + "/" + strconv.Itoa(d.Day())
}

// dateClue is the week the class's day falls in: by the dates of the week
// table, else by the semester's calendar. A day the course does not meet (a
// make-up class?) or a week with a holiday on a class day leaves an estimate.
func dateClue(c Course, t Stamp, term Term, last int) (clue, bool) {
	day, said, ok := classDay(c, t)
	if !ok {
		return clue{}, false
	}
	date := day.Format(time.DateOnly)
	week, score, basis := WeekOfDate(c.Weeks, date), 0.8, ""
	if week == 0 {
		if week = CalendarWeek(term, date, last); week == 0 {
			return clue{}, false
		}
		basis, score = " (학기 시작 "+shortDay(term.Monday)+" 기준)", 0.75
		if !term.Known {
			basis, score = " (보통 학기 시작 "+shortDay(term.Monday)+" 기준)", 0.45
		}
	}
	if !t.Exact {
		score *= 0.75
	}
	reason := said + " " + dayText(day)
	if t.Minute >= 0 && t.Exact {
		reason += " " + clock(t.Minute)
	}
	reason += " 수업 → " + strconv.Itoa(week) + "주차" + basis
	limit := 0.0
	if len(c.Meetings) > 0 && !meets(c, int(day.Weekday())) {
		limit = 0.4
		reason += " · 수업 요일이 아님(보강?)"
	}
	if missed, name := missedClass(c, day); name != "" {
		if limit == 0 {
			limit = 0.45
		}
		reason += " · " + dayText(missed) + " " + name + " 휴강 주, 보강일 수 있음"
	}
	if limit > 0 {
		score = min(score, limit)
	}
	return clue{week, score, reason, limit}, true
}

// videoClue is the week of the LMS online lecture whose title is the file's
// name, or close to it.
func videoClue(videos []Video, name string, last int) (clue, bool) {
	file := norm(stem(name))
	if utf8.RuneCountInString(file) < 4 {
		return clue{}, false
	}
	best, bestLen := Video{}, 0
	for _, v := range videos {
		title := norm(v.Title)
		size := min(utf8.RuneCountInString(title), utf8.RuneCountInString(file))
		if v.Week < 1 || v.Week > last || size < 4 {
			continue
		}
		l := common(title, file)
		if (l == size || (l >= 6 && 10*l >= 7*size)) && l > bestLen {
			best, bestLen = v, l
		}
	}
	if bestLen == 0 {
		return clue{}, false
	}
	return clue{best.Week, 0.8, "LMS " + strconv.Itoa(best.Week) + "주차 영상 '" + head(best.Title, 40) + "'와 이름이 같음", 0}, true
}

// MatchTranscriptWeek guesses the week of the course a class transcript is
// of, from every clue it has. A Score under Sure is an estimate: the clues
// are weak or disagree.
func MatchTranscriptWeek(c Course, f File, term Term) Guess {
	last := 0
	for _, w := range c.Weeks {
		last = max(last, w.Week)
	}
	table := last > 0
	if !table {
		last = TermWeeks
	}
	var clues []clue
	if n, said := weekNumber(stem(f.Name)); n > 0 && n <= last {
		score := 0.9
		if !table {
			score = 0.45
		}
		clues = append(clues, clue{n, score, "파일 이름의 '" + said + "'", 0})
	}
	if n, said := weekNumber(head(f.Text, 300)); n > 0 && n <= last {
		clues = append(clues, clue{n, 0.6, "녹취 첫머리의 '" + said + "'", 0})
	}
	if k, ok := videoClue(c.Videos, f.Name, last); ok {
		clues = append(clues, k)
	}
	if k, ok := dateClue(c, f.Taken, term, last); ok {
		clues = append(clues, k)
	}
	if table {
		if g := topicWeek(c.Weeks, File{Text: f.Text}); g.Week > 0 {
			clues = append(clues, clue{g.Week, round(g.Score * 0.75), "녹취 앞부분이 " + g.Reason, 0})
		}
	}
	if len(clues) == 0 {
		if !table {
			return Guess{Reason: "주차표 없음"}
		}
		return Guess{Reason: "주차 단서 없음"}
	}
	type week struct {
		n       int
		score   float64
		reasons []string
		limit   float64
		strong  bool // a clue without a limit makes it sure on its own
	}
	var weeks []week
	for _, k := range clues {
		i := slices.IndexFunc(weeks, func(w week) bool { return w.n == k.week })
		if i < 0 {
			weeks = append(weeks, week{n: k.week})
			i = len(weeks) - 1
		}
		w := &weeks[i]
		w.score = either(w.score, k.score)
		w.reasons = append(w.reasons, k.reason)
		if k.limit > 0 && (w.limit == 0 || k.limit < w.limit) {
			w.limit = k.limit
		}
		w.strong = w.strong || (k.limit == 0 && k.score >= 0.8)
	}
	for i := range weeks {
		if w := &weeks[i]; w.limit > 0 && !w.strong {
			w.score = min(w.score, w.limit)
		}
	}
	slices.SortStableFunc(weeks, func(a, b week) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return 0
	})
	best := weeks[0]
	score := min(best.score, 0.95)
	reason := strings.Join(best.reasons, " · ")
	if len(weeks) > 1 && weeks[1].score >= 0.4 && best.score-weeks[1].score < 0.25 {
		score = min(score, 0.4)
		reason += " · 다른 근거는 " + strconv.Itoa(weeks[1].n) + "주차(" + weeks[1].reasons[0] + ")"
	}
	if score < Sure {
		reason += " · 추정"
	}
	return Guess{Week: best.n, Score: round(score), Reason: reason}
}

// Words a class says all the time, whatever it is about.
var fillers = map[string]bool{
	"그래서": true, "그러면": true, "그리고": true, "이제": true, "여기": true, "이거": true, "이것": true, "우리": true,
	"여러분": true, "그런데": true, "근데": true, "이렇게": true, "그렇게": true, "있는": true, "하는": true, "합니다": true,
	"있습니다": true, "됩니다": true, "거예요": true, "거죠": true, "이런": true, "그런": true, "저희": true, "지금": true,
	"그냥": true, "이게": true, "그게": true, "수업": true, "오늘": true, "다음": true, "때문에": true, "같은": true,
	"있고": true, "해서": true, "하고": true,
}

var wordRe = regexp.MustCompile(`[\p{L}\p{N}]+`)

// Keywords are the words said most often in a stretch of a class, at most n:
// words of two letters or more, said at least three times, without fillers.
func Keywords(text string, n int) []string {
	count := map[string]int{}
	var order []string
	for _, w := range wordRe.FindAllString(strings.ToLower(text), -1) {
		if utf8.RuneCountInString(w) < 2 || fillers[w] || isDigit(w[0]) {
			continue
		}
		if count[w] == 0 {
			order = append(order, w)
		}
		count[w]++
	}
	slices.SortStableFunc(order, func(a, b string) int { return count[b] - count[a] })
	out := []string{}
	for _, w := range order {
		if count[w] < 3 || len(out) == n {
			break
		}
		out = append(out, w)
	}
	return out
}
