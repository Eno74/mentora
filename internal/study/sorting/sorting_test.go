package sorting

import (
	"strings"
	"testing"
)

const syllabusText = `2026학년도 1학기 강의계획서
교과목명: 자료구조  학수번호: CSE2010-01  담당교수: 김민수
교재: 쉽게 배우는 자료구조
성적 평가: 중간고사 30%, 기말고사 40%, 과제 20%, 출석 10%
주차별 강의 계획
1주차 3/3 강의 소개와 복잡도
2주차 3/10 배열과 연결 리스트
3주차 3/17 스택과 큐
4주차 3/24 트리와 이진 탐색 트리
5주차 3/31 힙과 우선순위 큐
6주차 4/7 그래프 탐색
`

func courses() []Course {
	return []Course{
		{ID: 1, Name: "자료구조", Code: "CSE2010-01", Professor: "김민수", Meetings: []Meeting{{Weekday: 2, Start: 630, End: 705}, {Weekday: 4, Start: 630, End: 705}},
			Weeks: ParseWeeks(syllabusText, 2026)},
		{ID: 2, Name: "운영체제", Code: "CSE3030-02", Professor: "이영희", Meetings: []Meeting{{Weekday: 1, Start: 540, End: 615}, {Weekday: 3, Start: 540, End: 615}}},
		{ID: 3, Name: "일반물리학1", Code: "PHY1001", Professor: "박정우", Meetings: []Meeting{{Weekday: 2, Start: 900, End: 990}}},
	}
}

func TestDetectKind(t *testing.T) {
	for _, c := range []struct {
		name, format, text string
		want               Kind
	}{
		{"3주차 스택.pdf", "pdf", "스택은 나중에 넣은 것을 먼저 꺼내는 구조다.", Material},
		{"자료구조 강의계획서.pdf", "pdf", "아무 글", Syllabus},
		{"outline.pdf", "pdf", syllabusText, Syllabus},
		{"0304 수업.txt", "text", "오늘은 스택을 배웁니다.", Transcript},
		{"class.srt", "srt", "", Transcript},
		{"class.vtt", "vtt", "", Transcript},
		{"정리.md", "text", "# 스택\n나중에 넣은 것을 먼저 꺼낸다.", Material},
		{"timetable.png", "image", "", Timetable},
	} {
		if got := DetectKind(c.name, c.format, c.text); got != c.want {
			t.Errorf("DetectKind(%q) = %s, want %s", c.name, got, c.want)
		}
	}
	slides := "자료구조 3주차\n스택과 큐\n중간고사에 나옵니다\n스택의 연산: push, pop"
	if LooksLikeSyllabus("lecture03.pdf", slides) {
		t.Error("lecture slides that mention the midterm count as a syllabus")
	}
}

func TestParseWeeks(t *testing.T) {
	weeks := ParseWeeks(syllabusText, 2026)
	if len(weeks) != 6 {
		t.Fatalf("weeks: %+v", weeks)
	}
	if w := weeks[2]; w.Week != 3 || w.Date != "2026-03-17" || w.Topic != "스택과 큐" {
		t.Errorf("week 3: %+v", w)
	}
	// A table the PDF cut into lines, in English, with the topic on the next line.
	cut := "Week 1\nIntroduction\nWeek 2 - Processes\nWeek 3: Threads (2026.3.18)\n"
	weeks = ParseWeeks(cut, 2026)
	if len(weeks) != 3 || weeks[0].Topic != "Introduction" || weeks[1].Topic != "Processes" || weeks[2].Date != "2026-03-18" || weeks[2].Topic != "Threads" {
		t.Errorf("cut table: %+v", weeks)
	}
	if ParseWeeks("1주차 소개\n2주차 배열", 2026) != nil {
		t.Error("two rows read as a table")
	}
}

func TestTakenAt(t *testing.T) {
	for _, c := range []struct {
		name, text, modified string
		want                 Stamp
	}{
		{"음성 260317_103015.txt", "", "", Stamp{Date: "2026-03-17", Minute: 630, Exact: true, From: "name"}},
		{"2026-03-17 10.32 자료구조.srt", "", "", Stamp{Date: "2026-03-17", Minute: 632, Exact: true, From: "name"}},
		{"녹음.txt", "2026.03.17 화 오전 10:31 ・ 1시간 12분\n참석자 1", "", Stamp{Date: "2026-03-17", Minute: 631, Exact: true, From: "text"}},
		{"녹음.txt", "오늘은 스택", "2026-03-17T12:05", Stamp{Date: "2026-03-17", Minute: 725, From: "file"}},
		{"녹음 12345678901.txt", "", "", Stamp{Minute: -1}},
		// A day without its year is in the year of the file's time, else the year given.
		{"자료구조 0915.srt", "", "2025-09-16T20:00", Stamp{Date: "2025-09-15", Minute: -1, Exact: true, From: "name"}},
		{"자료구조 0915.srt", "", "", Stamp{Date: "2026-09-15", Minute: -1, Exact: true, From: "name"}},
		{"9월 15일 수업.vtt", "", "", Stamp{Date: "2026-09-15", Minute: -1, Exact: true, From: "name"}},
		{"수업 9.15.txt", "", "", Stamp{Date: "2026-09-15", Minute: -1, Exact: true, From: "name"}},
		{"녹음_09-15.srt", "", "", Stamp{Date: "2026-09-15", Minute: -1, Exact: true, From: "name"}},
		{"260915 자료구조.srt", "", "", Stamp{Date: "2026-09-15", Minute: -1, Exact: true, From: "name"}},
		// A course number is not a day, nor a chapter and its section.
		{"CSE1010 강의.srt", "", "2026-09-15T12:00", Stamp{Date: "2026-09-15", Minute: 720, From: "file"}},
		{"3-1 스택.srt", "", "", Stamp{Minute: -1}},
		{"3주차 W03.srt", "", "", Stamp{Minute: -1}},
	} {
		if got := TakenAt(c.name, c.text, c.modified, 2026); got != c.want {
			t.Errorf("TakenAt(%q, %q) = %+v, want %+v", c.name, c.text, got, c.want)
		}
	}
}

func TestWeekOfDate(t *testing.T) {
	weeks := ParseWeeks(syllabusText, 2026)
	for date, want := range map[string]int{
		"2026-03-03": 1, "2026-03-05": 1, "2026-03-19": 3, "2026-04-09": 6,
		"2026-03-01": 0, // before the term
		"2026-05-30": 0, // past the table
	} {
		if got := WeekOfDate(weeks, date); got != want {
			t.Errorf("WeekOfDate(%s) = %d, want %d", date, got, want)
		}
	}
	// Only the first week dated: the rest are counted on from it.
	sparse := []Week{{Week: 1, Date: "2026-03-02"}, {Week: 2}, {Week: 3}, {Week: 4}}
	if got := WeekOfDate(sparse, "2026-03-18"); got != 3 {
		t.Errorf("counted on: %d", got)
	}
}

func TestMatchCourse(t *testing.T) {
	cs := courses()
	for _, c := range []struct {
		file Guess
		f    File
	}{
		{Guess{Course: 1}, File{Name: "자료구조_3주차.pdf", Kind: Material}},
		{Guess{Course: 2}, File{Name: "lecture05.pdf", Kind: Material, Text: "CSE3030 Operating Systems\nProcess scheduling"}},
		{Guess{Course: 2}, File{Name: "ch3.pdf", Kind: Material, Text: "Chapter 3\n이영희\n프로세스"}},
		{Guess{Course: 3}, File{Name: "물리학 3장.pdf", Kind: Material}},
		{Guess{Course: 0}, File{Name: "slides.pdf", Kind: Material, Text: "Introduction"}},
		// A transcript by its time: Tuesday 10:30 is only 자료구조.
		{Guess{Course: 1}, File{Name: "음성 260317_103015.txt", Kind: Transcript, Taken: TakenAt("음성 260317_103015.txt", "", "", 2026)}},
		// Tuesday 15:00 is only 일반물리학1.
		{Guess{Course: 3}, File{Name: "녹음.txt", Kind: Transcript, Taken: Stamp{Date: "2026-03-17", Minute: 905, Exact: true}}},
		// Saved Monday afternoon, after 운영체제 in the morning.
		{Guess{Course: 2}, File{Name: "녹음.txt", Kind: Transcript, Taken: Stamp{Date: "2026-03-16", Minute: 700}}},
		// A Tuesday without a time: two courses meet then.
		{Guess{Course: 0}, File{Name: "녹음.txt", Kind: Transcript, Taken: Stamp{Date: "2026-03-17", Minute: -1, Exact: true}}},
		// A Friday: no class.
		{Guess{Course: 0}, File{Name: "녹음.txt", Kind: Transcript, Taken: Stamp{Date: "2026-03-20", Minute: 630, Exact: true}}},
	} {
		got := MatchCourse(cs, c.f)
		if got.Course != c.file.Course {
			t.Errorf("%s: course %d (%s), want %d", c.f.Name, got.Course, got.Reason, c.file.Course)
		}
		if got.Course != 0 && got.Score < Sure {
			t.Errorf("%s: score %v under Sure", c.f.Name, got.Score)
		}
		if got.Reason == "" {
			t.Errorf("%s: no reason", c.f.Name)
		}
	}
	// Two courses named in one file: neither is taken.
	both := MatchCourse(cs, File{Name: "자료구조 운영체제 공통.pdf", Kind: Material})
	if both.Course != 0 || !strings.Contains(both.Reason, "중 어느") {
		t.Errorf("ambiguous: %+v", both)
	}
}

func TestMatchWeek(t *testing.T) {
	c := courses()[0]
	for _, x := range []struct {
		f    File
		want int
	}{
		{File{Name: "자료구조_3주차.pdf", Kind: Material}, 3},
		{File{Name: "DS week 4.pdf", Kind: Material}, 4},
		{File{Name: "lecture.pdf", Kind: Material, Text: "Week 2\nArrays"}, 2},
		{File{Name: "2026-03-24 수업자료.pdf", Kind: Material}, 4},
		{File{Name: "lecture.pdf", Kind: Material, Text: "힙과 우선순위 큐\n완전 이진 트리로 만든 힙"}, 5},
		{File{Name: "lecture.pdf", Kind: Material, Text: "Introduction to something else"}, 0},
		{File{Name: "자료구조_12주차.pdf", Kind: Material}, 0}, // past the table
	} {
		if got := MatchWeek(c, x.f); got.Week != x.want {
			t.Errorf("%s: week %d (%s), want %d", x.f.Name, got.Week, got.Reason, x.want)
		}
	}
	if g := MatchWeek(courses()[1], File{Name: "운영체제_3주차.pdf"}); g.Week != 0 || g.Reason != "주차표 없음" {
		t.Errorf("course without a week table: %+v", g)
	}
}

// Without a week table only a week number written in the file is taken, as
// an estimate.
func TestEstimateWeek(t *testing.T) {
	for _, x := range []struct {
		f    File
		want int
	}{
		{File{Name: "운영체제_3주차.pdf"}, 3},
		{File{Name: "lecture.pdf", Text: "Week 7\nDeadlocks"}, 7},
		{File{Name: "2026-03-24 수업자료.pdf"}, 0},
	} {
		if g := EstimateWeek(x.f); g.Week != x.want || (g.Week > 0 && !strings.Contains(g.Reason, "추정")) {
			t.Errorf("%s: %+v, want week %d", x.f.Name, g, x.want)
		}
	}
}
