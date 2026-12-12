package study

import (
	"slices"
	"testing"
	"time"

	"harness/internal/lms"
	"harness/internal/study/store"
)

// The cheap screen lets through what may announce an exam and keeps notices of
// results (scores) out, whatever their text says.
func TestExamNotice(t *testing.T) {
	cases := []struct {
		title, body string
		want        bool
	}{
		{"중간시험 공지", "", true},
		{"기말 프로젝트 발표 순서", "", true},
		{"수업 공지", "다음 주 퀴즈가 있습니다.", true},
		{"강의실 변경", "시험장은 미래관 101호입니다.", true},
		{"Midterm exam room", "", true},
		{"중간시험 결과", "점수는 LMS 성적 메뉴에서 확인하세요. 시험 범위는 1~7주였습니다.", false},
		{"기말고사 점수 이의신청", "", false},
		{"휴강 안내", "다음 주 화요일은 휴강입니다.", false},
		{"Latest slides", "contest results", false},
	}
	for _, c := range cases {
		if got := examNotice(c.title, c.body); got != c.want {
			t.Errorf("examNotice(%q, %q) = %v, want %v", c.title, c.body, got, c.want)
		}
	}
}

// Without a model, a notice is read by its words and dates into one estimate:
// the kind and a name the syllabus would use, the date (by the posting date
// when it has no year), the room, the scope with its weeks, the way it is
// taken and its weight.
func TestNoticeRules(t *testing.T) {
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, lms.Seoul)
	n := store.LMSItem{Title: "[자료구조] 중간시험 공지", At: "2026-10-01 10:00", Body: "안녕하세요.\n" +
		"게시일 9월 30일\n" +
		"시험 일시: 10월 23일(목) 오후 3시\n" +
		"고사실: 미래관 101호\n" +
		"시험 범위: 1주~7주 강의노트 (3장~6장, 120쪽까지)\n" +
		"오픈북이며 공학용 계산기는 지참 가능합니다.\n" +
		"성적 반영 비율: 30%"}
	got := noticeRules(n, now)
	want := store.Event{Kind: "exam", Title: "중간고사", Date: "2026-10-23", Time: "15:00", Place: "미래관 101호",
		ScopeFrom: 1, ScopeTo: 7, ScopeText: "1주~7주 강의노트 (3장~6장, 120쪽까지)", Format: "오픈북, 계산기", Weight: 30}
	if len(got) != 1 || got[0] != want {
		t.Errorf("noticeRules = %+v\nwant %+v", got, want)
	}

	quiz := noticeRules(store.LMSItem{Title: "퀴즈 2 안내", At: "2026-10-01 10:00", Body: "10월 8일 수업 시작에 온라인으로 봅니다."}, now)
	if len(quiz) != 1 || quiz[0].Kind != "quiz" || quiz[0].Title != "퀴즈 2" || quiz[0].Date != "2026-10-08" || quiz[0].Time != "" || quiz[0].Format != "온라인" {
		t.Errorf("quiz = %+v", quiz)
	}
	talk := noticeRules(store.LMSItem{Title: "기말 프로젝트 발표 일정 안내", Body: "발표는 12월 9일 10:30부터 조별로."}, now)
	if len(talk) != 1 || talk[0].Kind != "other" || talk[0].Title != "기말 프로젝트 발표" || talk[0].Date != "2026-12-09" || talk[0].Time != "10:30" {
		t.Errorf("presentation = %+v", talk)
	}
}

// What a notice announces is matched with the event it changes by name, else
// by the exam of the term it names; one that changes nothing is not kept, and
// neither is one over already or one that says nothing but a name.
func TestNoticeProposals(t *testing.T) {
	events := []store.Event{
		{ID: 1, Kind: "exam", Title: "중간고사", Date: "2026-10-22", Time: "10:00", ScopeFrom: 1, ScopeTo: 7},
		{ID: 2, Kind: "exam", Title: "기말고사", Date: "2026-12-17"},
		{ID: 3, Kind: "quiz", Title: "퀴즈 1", Date: "2026-10-08"},
		{ID: 4, Kind: "quiz", Title: "퀴즈 2", Date: "2026-11-05"},
	}
	n := store.LMSItem{Title: "시험 공지", ViewURL: "https://lms.example/notice", At: "2026-10-01 10:00"}
	read := []store.Event{
		{Kind: "exam", Title: "중간시험", Date: "2026-10-23", Time: "15:00", Place: "미래관 101호"}, // moved: event 1
		{Kind: "exam", Title: "기말고사", Date: "2026-12-17"},                                   // as it is
		{Kind: "quiz", Title: "Quiz 2", Date: "2026-11-12"},                                 // event 4 by its number
		{Kind: "other", Title: "기말 프로젝트 발표", Date: "2026-12-09"},                            // new
		{Kind: "quiz", Title: "퀴즈 0", Date: "2026-09-01"},                                   // over
		{Kind: "exam", Title: "재시험"},                                                        // nothing but a name
	}
	got := noticeProposals(n, read, events, "2026-10-01", false)
	var summary []string
	for _, p := range got {
		summary = append(summary, p.Title+"→"+map[int64]string{0: "new", 1: "1", 2: "2", 3: "3", 4: "4"}[p.EventID])
		if p.NoticeURL != n.ViewURL || p.Posted != n.At || p.NoticeTitle != n.Title {
			t.Errorf("%+v does not name its notice", p)
		}
	}
	if want := []string{"중간시험→1", "Quiz 2→4", "기말 프로젝트 발표→new"}; !slices.Equal(summary, want) {
		t.Errorf("proposals = %q, want %q", summary, want)
	}

	// Two events of the term: neither is surely the one.
	twice := append(slices.Clone(events), store.Event{ID: 5, Kind: "exam", Title: "중간고사 (재시험)"})
	if got := noticeProposals(n, read[:1], twice, "2026-10-01", false); len(got) != 1 || got[0].EventID != 0 {
		t.Errorf("with two midterms = %+v", got)
	}
}

// The notice is recommended over the event when it was posted after the
// event was set and the student did not edit the event by hand.
func TestNoticeExamViews(t *testing.T) {
	set := time.Date(2026, 9, 1, 12, 0, 0, 0, lms.Seoul).UnixMilli()
	events := []store.Event{
		{ID: 1, CreatedAt: set},
		{ID: 2, CreatedAt: set, Edited: true},
		{ID: 3, CreatedAt: set},
	}
	list := []store.NoticeExam{
		{ID: 10, EventID: 1, Posted: "2026-10-01 10:00"},
		{ID: 11, EventID: 2, Posted: "2026-10-01 10:00"},
		{ID: 12, EventID: 3, Posted: "2026-08-20 10:00"},
		{ID: 13, EventID: 0, Posted: "2026-10-01 10:00"},
		{ID: 14, EventID: 9, Posted: "2026-10-01 10:00"}, // its event was deleted
	}
	var got []string
	for _, v := range noticeExamViews(list, events) {
		rec := "no"
		if v.Recommend {
			rec = "yes"
		}
		got = append(got, v.Why+":"+rec)
		if v.ID == 14 && v.EventID != 0 {
			t.Errorf("a proposal for a deleted event still names it: %+v", v)
		}
	}
	if want := []string{"newer:yes", "edited:no", "older:no", "new:yes", "new:yes"}; !slices.Equal(got, want) {
		t.Errorf("views = %q, want %q", got, want)
	}
}
