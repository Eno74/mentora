package sorting

import (
	"reflect"
	"strings"
	"testing"
)

// fall is a second semester: 회로이론 with a dated week table (its first
// class on Wednesday 2 September 2026), and 자료구조 that meets on Tuesdays
// and Thursdays with a table of topics but no dates.
func fall() (dated, ds Course) {
	dated = Course{ID: 1, Name: "회로이론", Meetings: []Meeting{{Weekday: 3, Start: 540, End: 615}},
		Weeks: []Week{{Week: 1, Date: "2026-09-02", Topic: "소개"}, {Week: 2, Date: "2026-09-09", Topic: "옴의 법칙"}, {Week: 3, Topic: "키르히호프 법칙"}}}
	ds = Course{ID: 2, Name: "자료구조", Meetings: []Meeting{{Weekday: 2, Start: 630, End: 705}, {Weekday: 4, Start: 630, End: 705}}}
	for i, topic := range []string{"강의 소개와 복잡도", "배열과 연결 리스트", "스택과 큐", "트리와 이진 탐색 트리", "힙과 우선순위 큐", "그래프 탐색", "최단 경로", "중간고사"} {
		ds.Weeks = append(ds.Weeks, Week{Week: i + 1, Topic: topic})
	}
	return dated, ds
}

func TestTermOf(t *testing.T) {
	dated, ds := fall()
	if got := TermOf("2026-09-15", []Course{dated, ds}); got != (Term{Monday: "2026-08-31", Known: true}) {
		t.Errorf("from a dated table: %+v", got)
	}
	// No dated table: the usual start, 1 September (a Tuesday) or 2 March.
	for date, want := range map[string]string{"2026-09-15": "2026-08-31", "2026-04-01": "2026-03-02", "2027-01-05": "2026-08-31", "2028-03-10": "2028-02-28"} {
		if got := TermOf(date, []Course{ds}); got != (Term{Monday: want}) {
			t.Errorf("TermOf(%s) = %+v, want %s", date, got, want)
		}
	}
	// 2 March 2025 is a Sunday: the semester starts the Monday after.
	if got := TermOf("2025-03-20", nil); got.Monday != "2025-03-03" {
		t.Errorf("weekend start: %+v", got)
	}
	if got := TermOf("", []Course{dated}); got != (Term{}) {
		t.Errorf("no date: %+v", got)
	}
}

func TestMatchTranscriptWeek(t *testing.T) {
	dated, ds := fall()
	known := TermOf("2026-09-15", []Course{dated, ds})
	guessed := TermOf("2026-09-15", []Course{ds})
	ds.Videos = []Video{{Week: 5, Title: "5주차 힙과 우선순위 큐 (온라인)"}, {Week: 6, Title: "그래프 탐색 강의"}}
	for _, c := range []struct {
		what     string
		name     string
		modified string
		term     Term
		week     int
		sure     bool
		reason   string
	}{
		{"week in the name", "자료구조 3주차.srt", "", known, 3, true, "파일 이름의 '3주차'"},
		{"week in English", "DS_week4.vtt", "", known, 4, true, "week4"},
		{"W and two digits", "W02 녹음.txt", "", known, 2, true, "W02"},
		// Tuesday 15 September is in the third week from Monday 31 August.
		{"day in the name, by the calendar", "자료구조_0915.srt", "", known, 3, true, "파일 이름 날짜 9/15(화) 수업 → 3주차 (학기 시작 8/31 기준)"},
		{"day in Korean", "9월 17일 수업.srt", "", known, 3, true, "9/17(목)"},
		{"full date and time", "2026-09-08 10.31 자료구조.srt", "", known, 2, true, "9/8(화) 10:31"},
		// Saved Wednesday night: the class was the Tuesday before.
		{"file time", "녹음.srt", "2026-09-16T21:10", known, 3, true, "파일 시각 9/16 → 9/15(화) 수업"},
		{"LMS video of the same name", "힙과 우선순위 큐 (온라인).srt", "", known, 5, true, "LMS 5주차 영상"},
		// The usual start of a semester is a guess: an estimate only.
		{"no dated table anywhere", "자료구조_0915.srt", "", guessed, 3, false, "보통 학기 시작 8/31 기준"},
		// Friday is no class day of 자료구조: a make-up class, maybe of another week.
		{"not a class day", "자료구조_0918.srt", "", known, 3, false, "수업 요일이 아님(보강?)"},
		// 추석 is on Thursday 24 September: the class that week may be made up later.
		{"holiday week", "자료구조_0922.srt", "", known, 4, false, "9/24(목) 추석 휴강 주"},
		// The name and the day disagree.
		{"clues disagree", "자료구조 5주차_0915.srt", "", known, 5, false, "다른 근거는 3주차"},
		{"nothing", "녹음.srt", "", known, 0, false, "주차 단서 없음"},
	} {
		f := File{Name: c.name, Kind: Transcript, Taken: TakenAt(c.name, "", c.modified, 2026)}
		g := MatchTranscriptWeek(ds, f, c.term)
		if g.Week != c.week || (g.Score >= Sure) != c.sure || !strings.Contains(g.Reason, c.reason) {
			t.Errorf("%s: week %d score %v (%s), want week %d sure %v with %q", c.what, g.Week, g.Score, g.Reason, c.week, c.sure, c.reason)
		}
		if !c.sure && g.Week > 0 && !strings.Contains(g.Reason, "추정") {
			t.Errorf("%s: an estimate not said to be one: %s", c.what, g.Reason)
		}
	}
	// A dated week table counts from its own dates.
	table := courses()[0]
	if g := MatchTranscriptWeek(table, File{Name: "녹음.txt", Kind: Transcript, Taken: Stamp{Date: "2026-04-09", Minute: 630, Exact: true, From: "text"}}, Term{}); g.Week != 6 || g.Score < Sure {
		t.Errorf("by the table's dates: %+v", g)
	}
	// What was said first, against the topics of the table.
	said := "오늘은 스택과 큐를 봅니다. 스택은 나중에 넣은 것을 먼저 꺼내고 큐는 먼저 넣은 것을 먼저 꺼냅니다. 스택과 큐 모두 배열로 만들 수 있습니다."
	if g := MatchTranscriptWeek(ds, File{Name: "녹음.srt", Kind: Transcript, Text: said}, known); g.Week != 3 || !strings.Contains(g.Reason, "녹취 앞부분이 주제 '스택과 큐'") {
		t.Errorf("by topic: %+v", g)
	}
	// Without a week table only the calendar and the name can tell, as estimates.
	plain := Course{ID: 3, Meetings: ds.Meetings}
	if g := MatchTranscriptWeek(plain, File{Name: "3주차.srt", Kind: Transcript}, known); g.Week != 3 || g.Score >= Sure {
		t.Errorf("no table: %+v", g)
	}
}

func TestHoliday(t *testing.T) {
	for date, want := range map[string]string{"2026-09-25": "추석", "2026-10-09": "한글날", "2027-10-09": "한글날", "2026-05-24": "부처님오신날", "2026-09-15": ""} {
		d, _ := parseDay(date)
		if got := Holiday(d); got != want {
			t.Errorf("Holiday(%s) = %q, want %q", date, got, want)
		}
	}
}

func TestKeywords(t *testing.T) {
	text := "스택 스택 스택 큐 큐 큐 그래서 그래서 그래서 그래서 배열 배열 pop pop pop push"
	if got := Keywords(text, 5); !reflect.DeepEqual(got, []string{"스택", "pop"}) {
		t.Errorf("Keywords = %v", got)
	}
}
