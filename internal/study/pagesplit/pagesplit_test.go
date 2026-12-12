package pagesplit

import (
	"fmt"
	"testing"
)

func show(rs []Range) string {
	out := ""
	for _, r := range rs {
		out += fmt.Sprintf("%d:%d-%d %s; ", r.Week, r.From, r.To, r.Basis)
	}
	return out
}

func TestSplit(t *testing.T) {
	cases := []struct {
		name  string
		pages int
		weeks []int
		clues []Clue
		want  string
	}{
		{"no clues share the pages evenly", 30, []int{3, 4, 5}, nil,
			"3:1-10 even; 4:11-20 even; 5:21-30 even; "},
		{"transcripts set the weeks, a class that ran over shares its last page, the rest is estimated", 60, []int{3, 4, 5},
			[]Clue{{Week: 3, Basis: Transcript, From: 2, To: 18}, {Week: 4, Basis: Transcript, From: 18, To: 35}},
			"3:1-18 transcript; 4:18-35 transcript; 5:36-60 even; "},
		{"a gap between two transcripts goes to the week before", 40, []int{1, 2},
			[]Clue{{Week: 1, Basis: Transcript, From: 1, To: 10}, {Week: 2, Basis: Transcript, From: 15, To: 40}},
			"1:1-14 transcript; 2:15-40 transcript; "},
		{"the student's pages stay as set and the weeks around follow", 50, []int{1, 2, 3},
			[]Clue{{Week: 2, Basis: User, From: 20, To: 25}, {Week: 2, Basis: Transcript, From: 10, To: 30}},
			"1:1-19 even; 2:20-25 user; 3:26-50 even; "},
		{"a weaker clue out of page order is dropped", 40, []int{1, 2, 3},
			[]Clue{{Week: 1, Basis: Transcript, From: 1, To: 20}, {Week: 2, Basis: Topic, From: 5}, {Week: 3, Basis: LMS, From: 30}},
			"1:1-20 transcript; 2:21-29 even; 3:30-40 lms; "},
		{"an anchor shares its pages with the weeks after it", 30, []int{1, 2, 3},
			[]Clue{{Week: 2, Basis: Topic, From: 11}},
			"1:1-10 even; 2:11-20 topic; 3:21-30 even; "},
		{"weeks the pages ran out before get nothing", 10, []int{1, 2, 3},
			[]Clue{{Week: 1, Basis: Transcript, From: 1, To: 10}},
			"1:1-10 transcript; "},
		{"the week after one set by hand starts right after it", 30, []int{1, 2, 3},
			[]Clue{{Week: 2, Basis: User, From: 5, To: 10}, {Week: 3, Basis: Topic, From: 15}},
			"1:1-4 even; 2:5-10 user; 3:11-30 topic; "},
		{"the stronger clue of a week counts", 20, []int{1, 2},
			[]Clue{{Week: 2, Basis: Topic, From: 5}, {Week: 2, Basis: LMS, From: 12}},
			"1:1-11 even; 2:12-20 lms; "},
	}
	for _, c := range cases {
		if got := show(Split(c.pages, c.weeks, c.clues)); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestSpan(t *testing.T) {
	if from, to := Span([]int{7, 5, 6}); from != 5 || to != 7 {
		t.Errorf("few pages: %d-%d", from, to)
	}
	// A look back at page 1 and a look ahead at page 40 are left out.
	pages := []int{1, 10, 10, 11, 12, 12, 13, 14, 15, 40}
	if from, to := Span(pages); from != 10 || to != 15 {
		t.Errorf("trimmed: %d-%d", from, to)
	}
}

func TestAnchors(t *testing.T) {
	pages := []string{
		"강의노트\n확률과 통계",
		"목차\n확률변수\n기대값과 분산\n이산분포\n연속분포",
		"확률변수\n표본공간의 원소에 수를 붙이는 함수",
		"예제\n확률변수 X의 값",
		"기대값과 분산\n평균과 흩어진 정도",
		"이산분포\n이항분포와 포아송분포",
	}
	got := Anchors(pages, []Title{
		{Week: 2, Text: "확률변수의 정의", Basis: Topic},
		{Week: 3, Text: "기대값과 분산", Basis: Topic},
		{Week: 4, Text: "이산분포", Basis: LMS},
		{Week: 5, Text: "베이즈 정리", Basis: Topic},
	})
	want := "2@3 topic; 3@5 topic; 4@6 lms; "
	s := ""
	for _, c := range got {
		s += fmt.Sprintf("%d@%d %s; ", c.Week, c.From, c.Basis)
	}
	if s != want {
		t.Errorf("anchors: got %s, want %s", s, want)
	}
}

// A word with a particle on one syllable ("힙과") is found in titles without
// it, and the slides leading up to the best match under titles with its
// words are the week's too.
func TestAnchorsStartAtTheFirstSlideOfTheTopic(t *testing.T) {
	got := Anchors([]string{"균형\n회전", "힙\n완전 이진 트리", "힙 연산\n넣기와 꺼내기", "우선순위 큐\n힙으로 만든다"},
		[]Title{{Week: 5, Text: "힙과 우선순위 큐", Basis: Topic}})
	if len(got) != 1 || got[0].From != 2 {
		t.Errorf("anchors of 힙과 우선순위 큐: %+v", got)
	}
}
