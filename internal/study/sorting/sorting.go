// Package sorting guesses where an uploaded file belongs: what it is (lecture
// material, class transcript, syllabus, timetable picture), which of the
// student's courses it is for, and which week of that course.
//
// Everything here is plain computation on file names, the first pages of text
// and the course information the student already has (name, course number,
// professor, class times, week table). Nothing is stored or sent anywhere; a
// guess comes with how sure it is and a reason the student can check.
package sorting

import (
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Kind is what a file is for.
type Kind string

const (
	Material   Kind = "material"   // lecture material: slides, handouts
	Transcript Kind = "transcript" // a class, already transcribed (txt, srt, vtt)
	Syllabus   Kind = "syllabus"   // the course's syllabus
	Timetable  Kind = "timetable"  // a picture of the student's timetable
)

// Meeting is a weekly class time. Weekday 0 is Sunday; times are minutes
// after midnight.
type Meeting struct {
	Weekday    int
	Start, End int
}

// Week is a row of a course's week table.
type Week struct {
	Week  int
	Date  string // YYYY-MM-DD of the week's first class, or ""
	Topic string
}

// Course is what is known about one of the student's courses.
type Course struct {
	ID        int64
	Name      string
	Code      string // 학수번호, with or without its section
	Professor string
	Meetings  []Meeting
	Weeks     []Week
	Videos    []Video // the online lectures of its weeks in the school's LMS
}

// Stamp is when a class was recorded, as far as its file tells.
type Stamp struct {
	Date   string // YYYY-MM-DD, "" when unknown
	Minute int    // minutes after midnight, -1 when unknown
	// Exact: read from the file's name or text. Otherwise it is the time the
	// file was last changed, which is after the class.
	Exact bool
	From  string // where it was read: "name", "text", "file" or "" when unknown
}

// File is an upload as sorting reads it.
type File struct {
	Name  string
	Kind  Kind
	Text  string // the first pages; of a transcript, its first lines with names masked
	Taken Stamp  // of a transcript
}

// Guess is where a file seems to belong. Score runs from 0 (no idea) to 1;
// Reason says why, in words for the student, also when nothing was found.
type Guess struct {
	Course int64 // 0: none
	Week   int   // 0: none
	Score  float64
	Reason string
}

// Sure is the score from which a guess is taken without a model.
const Sure = 0.5

// DetectKind decides what a file is from its name, its format ("pdf", "hwp",
// "pptx", "text", "srt", "vtt" or "image") and its first pages.
func DetectKind(name, format, text string) Kind {
	ext := strings.ToLower(path.Ext(name))
	switch {
	case format == "image":
		return Timetable
	case format == "srt" || format == "vtt" || ext == ".srt" || ext == ".vtt":
		return Transcript
	case LooksLikeSyllabus(name, text):
		return Syllabus
	case format == "text" && ext == ".txt":
		return Transcript
	}
	return Material
}

// Kinds returns what a file of the format may be, for the student to choose from.
func Kinds(format string) []Kind {
	switch format {
	case "pdf", "hwp", "pptx":
		return []Kind{Material, Syllabus}
	case "text":
		return []Kind{Material, Transcript, Syllabus}
	case "srt", "vtt":
		return []Kind{Transcript}
	case "image":
		return []Kind{Timetable, Syllabus}
	}
	return nil
}

func containsAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func head(s string, runes int) string {
	if len(s) <= runes {
		return s
	}
	n := 0
	for i := range s {
		if n == runes {
			return s[:i]
		}
		n++
	}
	return s
}

// LooksLikeSyllabus reports whether a document reads like a syllabus: its
// name says so, or its first pages have what a syllabus has (the word, a
// grading scheme, midterm and final, a week-by-week plan, a textbook).
func LooksLikeSyllabus(name, text string) bool {
	if containsAny(strings.ToLower(name), "강의계획서", "수업계획서", "syllabus", "계획서") {
		return true
	}
	t := strings.ToLower(head(text, 6000))
	score := 0
	if containsAny(t, "강의계획서", "강의 계획서", "수업계획서", "수업 계획서", "syllabus", "course outline") {
		score += 2
	}
	if containsAny(t, "평가방법", "평가 방법", "성적평가", "성적 평가", "평가비율", "평가 비율", "grading", "evaluation") {
		score++
	}
	if (strings.Contains(t, "중간고사") && strings.Contains(t, "기말고사")) || (strings.Contains(t, "midterm") && strings.Contains(t, "final")) {
		score++
	}
	if len(ParseWeeks(text, 2000)) >= 5 {
		score += 2
	}
	if containsAny(t, "교재", "textbook", "수업목표", "강의목표", "학습목표", "course objectives") {
		score++
	}
	return score >= 3
}

var (
	// A row of a week table: "3주차 자료구조", "제3주: …", "Week 3 - …",
	// or a week number followed by a date ("3  3/16  스택").
	weekRow     = regexp.MustCompile(`(?i)^\s*(?:제\s*)?(\d{1,2})\s*(?:주\s*차|주)(?:[\s:.)\]|\-–~]|$)(.*)$`)
	weekRowEn   = regexp.MustCompile(`(?i)^\s*week\s*(\d{1,2})(?:[\s:.)\]|\-–~]|$)(.*)$`)
	weekRowDate = regexp.MustCompile(`^\s*(\d{1,2})\s+((?:20\d{2}[./-]\s*)?\d{1,2}\s*[./]\s*\d{1,2}.*)$`)
	// A date in a week table, with or without its year.
	tableDate = regexp.MustCompile(`(?:(20\d{2})\s*[./-]\s*)?(\d{1,2})\s*[./월]\s*(\d{1,2})\s*일?(?:\s*\([월화수목금토일]\))?`)
	tableTrim = " \t:.|-–~()[]"
)

// ParseWeeks reads a week table out of a syllabus's text: week number, date
// and topic of each row it recognizes. A date without a year gets year. Fewer
// than three rows is no table.
func ParseWeeks(text string, year int) []Week {
	lines := strings.Split(text, "\n")
	seen := map[int]bool{}
	var out []Week
	for i, line := range lines {
		m := weekRow.FindStringSubmatch(line)
		if m == nil {
			m = weekRowEn.FindStringSubmatch(line)
		}
		if m == nil {
			m = weekRowDate.FindStringSubmatch(line)
		}
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if n < 1 || n > 30 || seen[n] {
			continue
		}
		rest := m[2]
		date := ""
		if d := tableDate.FindStringSubmatchIndex(rest); d != nil {
			y := year
			if d[2] >= 0 {
				y, _ = strconv.Atoi(rest[d[2]:d[3]])
			}
			month, _ := strconv.Atoi(rest[d[4]:d[5]])
			day, _ := strconv.Atoi(rest[d[6]:d[7]])
			if s, ok := makeDate(y, month, day); ok {
				date = s
				rest = rest[:d[0]] + " " + rest[d[1]:]
			}
		}
		topic := strings.Trim(strings.Join(strings.Fields(rest), " "), tableTrim)
		// A table cut into lines by the PDF: the topic on the next line.
		if topic == "" && i+1 < len(lines) && !weekRow.MatchString(lines[i+1]) && !weekRowEn.MatchString(lines[i+1]) {
			topic = strings.Trim(strings.Join(strings.Fields(lines[i+1]), " "), tableTrim)
		}
		seen[n] = true
		out = append(out, Week{Week: n, Date: date, Topic: head(topic, 120)})
	}
	if len(out) < 3 {
		return nil
	}
	slices.SortFunc(out, func(a, b Week) int { return a.Week - b.Week })
	return out
}

func makeDate(year, month, day int) (string, bool) {
	if month < 1 || month > 12 || day < 1 || day > 31 || year < 2000 || year > 2100 {
		return "", false
	}
	t := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if t.Day() != day {
		return "", false
	}
	return t.Format(time.DateOnly), true
}

func parseDay(s string) (time.Time, bool) {
	t, err := time.Parse(time.DateOnly, s)
	return t, err == nil
}

var (
	// 2026-03-04, 2026.3.4, 2026년 3월 4일, 20260304, then maybe a time.
	longDate  = regexp.MustCompile(`(20\d{2})\s*(?:[-._/년]\s*)?(\d{1,2})\s*(?:[-._/월]\s*)?(\d{1,2})\s*일?(?:\s*\(?[월화수목금토일](?:요일)?\)?)?(?:[\s_T-]*(?:(오전|오후|AM|PM|am|pm)\s*)?(\d{1,2})\s*[:시._h]\s*(\d{2}))?`)
	shortDate = regexp.MustCompile(`(?:^|\D)(\d{2})(\d{2})(\d{2})[_ -](\d{2})(\d{2})(?:\d{2})?(?:\D|$)`) // 음성 260304_103015
	// A day without its year, in a file's name: 260915, then 0915, 9월 15일,
	// 9.15 or 09-15. Digits after Latin letters are a course number (CSE1010).
	yymmdd   = regexp.MustCompile(`(?:^|[^A-Za-z\d])(2\d)(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])(?:\D|$)`)
	monthDay = []*regexp.Regexp{
		regexp.MustCompile(`(?:^|[^A-Za-z\d])(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])(?:\D|$)`),
		regexp.MustCompile(`(?:^|\D)(\d{1,2})\s*월\s*(\d{1,2})\s*일`),
		regexp.MustCompile(`(?:^|[^A-Za-z\d.])(\d{1,2})[.-](\d{2})(?:[^\d.]|$)`),
	}
)

// findDay reads a day written without its year (or with two digits of it)
// in a file's name; year is the year it is taken to be in.
func findDay(name string, year int) (Stamp, bool) {
	if m := yymmdd.FindStringSubmatch(name); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		if date, ok := makeDate(2000+y, mo, d); ok {
			return Stamp{Date: date, Minute: -1, Exact: true, From: "name"}, true
		}
	}
	for _, re := range monthDay {
		if m := re.FindStringSubmatch(name); m != nil {
			mo, _ := strconv.Atoi(m[1])
			d, _ := strconv.Atoi(m[2])
			if date, ok := makeDate(year, mo, d); ok {
				return Stamp{Date: date, Minute: -1, Exact: true, From: "name"}, true
			}
		}
	}
	return Stamp{Minute: -1}, false
}

// findStamp reads a date and maybe a time of day from s. The eight digits of
// 20260304 must stand alone; a run of more digits is a number, not a date.
func findStamp(s string) (Stamp, bool) {
	for _, m := range longDate.FindAllStringSubmatchIndex(s, -1) {
		if m[0] > 0 && isDigit(s[m[0]-1]) {
			continue
		}
		y, _ := strconv.Atoi(s[m[2]:m[3]])
		mo, _ := strconv.Atoi(s[m[4]:m[5]])
		d, _ := strconv.Atoi(s[m[6]:m[7]])
		date, ok := makeDate(y, mo, d)
		if !ok {
			continue
		}
		minute := -1
		if m[10] >= 0 {
			h, _ := strconv.Atoi(s[m[10]:m[11]])
			mi, _ := strconv.Atoi(s[m[12]:m[13]])
			if m[8] >= 0 {
				half := strings.ToLower(s[m[8]:m[9]])
				if (half == "오후" || half == "pm") && h < 12 {
					h += 12
				}
				if (half == "오전" || half == "am") && h == 12 {
					h = 0
				}
			}
			if h < 24 && mi < 60 {
				minute = h*60 + mi
			}
		}
		return Stamp{Date: date, Minute: minute, Exact: true}, true
	}
	if m := shortDate.FindStringSubmatch(s); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		h, _ := strconv.Atoi(m[4])
		mi, _ := strconv.Atoi(m[5])
		if date, ok := makeDate(2000+y, mo, d); ok && h < 24 && mi < 60 {
			return Stamp{Date: date, Minute: h*60 + mi, Exact: true}, true
		}
	}
	return Stamp{Minute: -1}, false
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// TakenAt tells when a class was recorded: from a date (and time) in the
// file's name, then in the first lines of its text (a recorder's header),
// then from modified, the time the file was last changed on the student's
// computer as "YYYY-MM-DDTHH:MM" in their own time zone, or "". A day in the
// name without its year is taken to be in the year of modified, else in year.
func TakenAt(name, text, modified string, year int) Stamp {
	file, err := time.Parse("2006-01-02T15:04", modified)
	if err == nil {
		year = file.Year()
	}
	if s, ok := findStamp(name); ok {
		s.From = "name"
		return s
	}
	if s, ok := findDay(stem(name), year); ok {
		return s
	}
	if s, ok := findStamp(head(text, 400)); ok {
		s.From = "text"
		return s
	}
	if err == nil {
		return Stamp{Date: file.Format(time.DateOnly), Minute: file.Hour()*60 + file.Minute(), From: "file"}
	}
	return Stamp{Minute: -1}
}

// WeekOfDate returns the week of the table a date falls in, counted on from
// the nearest dated week before it, or 0 when the date is before the first
// dated week or past the table.
func WeekOfDate(weeks []Week, date string) int {
	d, ok := parseDay(date)
	if !ok {
		return 0
	}
	last := 0
	var from Week
	var fromDay time.Time
	for _, w := range weeks {
		last = max(last, w.Week)
		wd, ok := parseDay(w.Date)
		if !ok || wd.After(d) {
			continue
		}
		if from.Week == 0 || wd.After(fromDay) {
			from, fromDay = w, wd
		}
	}
	if from.Week == 0 {
		return 0
	}
	n := from.Week + int(d.Sub(fromDay).Hours()/24)/7
	if n > last {
		return 0
	}
	return n
}

// norm keeps the letters and digits of s, in lower case, for comparing names.
func norm(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func stem(name string) string { return strings.TrimSuffix(name, path.Ext(name)) }

// common is the length in runes of the longest stretch a and b share.
func common(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	best := 0
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			if ra[i-1] == rb[j-1] {
				cur[j] = prev[j-1] + 1
				best = max(best, cur[j])
			} else {
				cur[j] = 0
			}
		}
		prev, cur = cur, prev
	}
	return best
}

// codeBase is a course number without its section: CSE2010-01 → cse2010.
func codeBase(code string) string {
	code = strings.ToLower(strings.Join(strings.Fields(code), ""))
	if i := strings.IndexAny(code, "-._/("); i > 0 {
		code = code[:i]
	}
	return norm(code)
}

// either joins two independent pieces of evidence.
func either(a, b float64) float64 { return 1 - (1-a)*(1-b) }

var weekdayNames = []string{"일", "월", "화", "수", "목", "금", "토"}

func clock(m int) string { return strconv.Itoa(m/60) + ":" + twoDigits(m%60) }

func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// meetingScores matches a recording's time against the courses' class times.
// A class that the time falls in is strong evidence when it is the only one.
func meetingScores(courses []Course, taken Stamp) map[int64]struct {
	score  float64
	reason string
} {
	out := map[int64]struct {
		score  float64
		reason string
	}{}
	day, ok := parseDay(taken.Date)
	if !ok {
		return out
	}
	weekday := int(day.Weekday())
	type hit struct {
		id int64
		m  Meeting
	}
	var hits []hit
	for _, c := range courses {
		for _, m := range c.Meetings {
			if m.Weekday != weekday {
				continue
			}
			in := true
			switch {
			case taken.Minute < 0:
			case taken.Exact:
				in = taken.Minute >= m.Start-30 && taken.Minute <= m.End+30
			default:
				// A file is saved after the class, maybe hours after.
				in = taken.Minute >= m.Start && taken.Minute <= m.End+240
			}
			if in {
				hits = append(hits, hit{c.ID, m})
				break
			}
		}
	}
	score := 0.0
	switch {
	case len(hits) == 1 && taken.Minute >= 0 && taken.Exact:
		score = 0.85
	case len(hits) == 1 && taken.Minute >= 0:
		score = 0.6
	case len(hits) == 1:
		score = 0.55
	case len(hits) > 1:
		score = 0.25
	}
	for _, h := range hits {
		reason := weekdayNames[h.m.Weekday] + " " + clock(h.m.Start) + "–" + clock(h.m.End) + " 수업"
		if taken.Minute < 0 {
			reason = weekdayNames[h.m.Weekday] + "요일 수업"
		}
		out[h.id] = struct {
			score  float64
			reason string
		}{score, takenText(taken) + " → " + reason}
	}
	return out
}

func takenText(t Stamp) string {
	d, _ := parseDay(t.Date)
	s := strconv.Itoa(int(d.Month())) + "/" + strconv.Itoa(d.Day())
	if t.Minute >= 0 {
		s += " " + clock(t.Minute)
	}
	if !t.Exact {
		s += "(파일 시각)"
	}
	return s
}

// MatchCourse guesses the course of a file by the course's name, course
// number and professor in the file's name and first pages, and for a
// transcript by its time against the class times. A guess under Sure, or two
// courses about as likely, is no guess: Course is 0 and Reason says what was
// seen.
func MatchCourse(courses []Course, f File) Guess {
	name := norm(stem(f.Name))
	text := norm(head(f.Text, 3000))
	meetings := map[int64]struct {
		score  float64
		reason string
	}{}
	if f.Kind == Transcript {
		meetings = meetingScores(courses, f.Taken)
	}
	type candidate struct {
		id      int64
		name    string
		score   float64
		reasons []string
	}
	var cands []candidate
	for _, c := range courses {
		k := candidate{id: c.ID, name: c.Name}
		add := func(score float64, reason string) {
			k.score = either(k.score, score)
			k.reasons = append(k.reasons, reason)
		}
		if code := norm(c.Code); code != "" {
			if strings.Contains(name, code) || strings.Contains(text, code) {
				add(0.9, "학수번호 "+c.Code)
			} else if base := codeBase(c.Code); utf8.RuneCountInString(base) >= 5 && (strings.Contains(name, base) || strings.Contains(text, base)) {
				add(0.8, "학수번호 "+strings.ToUpper(base))
			}
		}
		if n := norm(c.Name); utf8.RuneCountInString(n) >= 2 {
			switch {
			case strings.Contains(name, n):
				add(0.85, "파일 이름에 '"+c.Name+"'")
			case strings.Contains(text, n) && f.Kind == Transcript:
				add(0.5, "녹취에 '"+c.Name+"'")
			case strings.Contains(text, n):
				add(0.7, "첫 쪽에 '"+c.Name+"'")
			default:
				size := utf8.RuneCountInString(n)
				if l := common(n, name); l >= 3 && 2*l >= size {
					add(0.3+0.4*float64(l)/float64(size), "파일 이름이 '"+c.Name+"'와 비슷")
				}
			}
		}
		if p := norm(strings.TrimSuffix(strings.TrimSpace(c.Professor), "교수")); utf8.RuneCountInString(p) >= 2 && (strings.Contains(name, p) || strings.Contains(text, p)) {
			add(0.6, "교수 "+strings.TrimSpace(c.Professor))
		}
		if m, ok := meetings[c.ID]; ok {
			add(m.score, m.reason)
		}
		if k.score > 0 {
			cands = append(cands, k)
		}
	}
	if len(cands) == 0 {
		return Guess{Reason: "과목 단서 없음"}
	}
	slices.SortStableFunc(cands, func(a, b candidate) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return 0
	})
	best := cands[0]
	reason := strings.Join(best.reasons, ", ")
	if len(cands) > 1 && cands[1].score >= Sure && best.score-cands[1].score < 0.15 {
		return Guess{Score: 0, Reason: "'" + best.name + "'와 '" + cands[1].name + "' 중 어느 쪽인지 모름"}
	}
	if best.score < Sure {
		return Guess{Score: 0, Reason: "약한 단서: " + reason}
	}
	return Guess{Course: best.id, Score: round(best.score), Reason: reason}
}

func round(x float64) float64 { return math.Round(x*100) / 100 }

var (
	weekInName = []*regexp.Regexp{
		regexp.MustCompile(`(?:^|\D)(\d{1,2})\s*주\s*차`),
		regexp.MustCompile(`(?:^|\D)(\d{1,2})\s*주(?:[^가-힣]|$)`),
		regexp.MustCompile(`(?i)week\s*[-_.]?\s*(\d{1,2})(?:\D|$)`),
		regexp.MustCompile(`(?i)(?:^|[^a-z])w(\d{1,2})(?:\D|$)`),
	}
)

// weekNumber finds a week number written in s ("3주차", "week 3", "W03").
func weekNumber(s string) (int, string) {
	for _, re := range weekInName {
		if m := re.FindStringSubmatch(s); m != nil {
			n, _ := strconv.Atoi(m[1])
			if n >= 1 && n <= 30 {
				return n, strings.TrimSpace(m[0])
			}
		}
	}
	return 0, ""
}

// MatchWeek guesses the week of the course a material is for: a week number
// in its name or on its first page, a date in its name against the week
// table, or the week whose topic its first pages talk about. A course without
// a week table gets no week. A transcript's week is MatchTranscriptWeek's.
func MatchWeek(c Course, f File) Guess {
	if len(c.Weeks) == 0 {
		return Guess{Reason: "주차표 없음"}
	}
	last := 0
	for _, w := range c.Weeks {
		last = max(last, w.Week)
	}
	if n, said := weekNumber(stem(f.Name)); n > 0 && n <= last {
		return Guess{Week: n, Score: 0.9, Reason: "파일 이름의 '" + said + "'"}
	}
	if n, said := weekNumber(head(f.Text, 300)); n > 0 && n <= last {
		return Guess{Week: n, Score: 0.7, Reason: "첫 쪽의 '" + said + "'"}
	}
	if taken, ok := findStamp(f.Name); ok {
		if n := WeekOfDate(c.Weeks, taken.Date); n > 0 {
			return Guess{Week: n, Score: 0.8, Reason: takenText(taken) + " → " + strconv.Itoa(n) + "주차"}
		}
	}
	if g := topicWeek(c.Weeks, f); g.Week > 0 {
		return g
	}
	return Guess{Reason: "주차 단서 없음"}
}

// terms are the words of s as compared here: pairs of letters in Korean,
// whole words of three letters or more otherwise.
func terms(s string) map[string]bool {
	out := map[string]bool{}
	for _, word := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		runes := []rune(word)
		if runes[0] >= 0xAC00 && runes[0] <= 0xD7A3 {
			if len(runes) == 1 {
				continue
			}
			for i := 0; i+1 < len(runes); i++ {
				out[string(runes[i:i+2])] = true
			}
			continue
		}
		if len(runes) >= 3 && !stopWords[word] && !unicode.IsDigit(runes[0]) {
			out[word] = true
		}
	}
	return out
}

var stopWords = map[string]bool{"the": true, "and": true, "for": true, "with": true, "from": true, "lecture": true, "chapter": true, "week": true, "pdf": true}

// topicWeek is the week whose topic the file's name and first pages share the
// most words with, weighted so a word in many topics counts little.
func topicWeek(weeks []Week, f File) Guess {
	file := terms(stem(f.Name) + " " + head(f.Text, 1500))
	if len(file) == 0 {
		return Guess{}
	}
	topics := make([]map[string]bool, len(weeks))
	df := map[string]int{}
	for i, w := range weeks {
		topics[i] = terms(w.Topic)
		for t := range topics[i] {
			df[t]++
		}
	}
	best, second, at := 0.0, 0.0, -1
	for i, ts := range topics {
		total, shared := 0.0, 0.0
		for t := range ts {
			idf := math.Log(1 + float64(len(weeks))/float64(df[t]))
			total += idf
			if file[t] {
				shared += idf
			}
		}
		if total == 0 {
			continue
		}
		score := shared / total
		if score > best {
			best, second, at = score, best, i
		} else if score > second {
			second = score
		}
	}
	if at < 0 || best < 0.45 || best-second < 0.15 {
		return Guess{}
	}
	return Guess{Week: weeks[at].Week, Score: round(min(0.8, 0.35+0.45*best)), Reason: "주제 '" + head(weeks[at].Topic, 30) + "'와 비슷"}
}

// EstimateWeek guesses the week of a file of a course without a week table,
// from a week number in its name or on its first page only. The guess is an
// estimate the student checks: there is no table to hold it against.
func EstimateWeek(f File) Guess {
	if n, said := weekNumber(stem(f.Name)); n > 0 && n <= 30 {
		return Guess{Week: n, Score: 0.4, Reason: "파일 이름의 '" + said + "' (강의계획서 없음, 추정)"}
	}
	if n, said := weekNumber(head(f.Text, 300)); n > 0 && n <= 30 {
		return Guess{Week: n, Score: 0.3, Reason: "첫 쪽의 '" + said + "' (강의계획서 없음, 추정)"}
	}
	return Guess{Reason: "주차표 없음"}
}
