package transcript

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
)

// The fixtures are made up (testdata/README.md): the same class as srt, vtt
// and txt, starting with a roll call of five invented students.
var fakeNames = []string{"김철수", "이영희", "박민수", "최지우", "정하나"}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func joined(segments []Segment) string {
	texts := make([]string, len(segments))
	for i, s := range segments {
		texts[i] = s.Text
	}
	return strings.Join(texts, "\n")
}

func TestParseSRT(t *testing.T) {
	format, segments, err := Parse(bytes.NewReader(fixture(t, "class.srt")))
	if err != nil || format != SRT {
		t.Fatalf("Parse: %q %v", format, err)
	}
	if len(segments) != 17 {
		t.Fatalf("%d segments, want 17:\n%s", len(segments), joined(segments))
	}
	if s := segments[0]; s.Start != 1000 || s.End != 3500 || s.Text != "자 출석 부를게요" {
		t.Errorf("first cue: %+v", s)
	}
	// Markup is gone; a cue of two lines is one text.
	if segments[4].Text != "네" {
		t.Errorf("cue 5: %q", segments[4].Text)
	}
	if s := segments[11]; s.Start != 31000 || s.End != 40000 || !strings.HasSuffix(s.Text, "process control block에 레지스터랑 프로그램 카운터가 들어 있어요") {
		t.Errorf("cue 12: %+v", s)
	}
	if s := segments[16]; s.Start != 104000 || s.End != 114000 {
		t.Errorf("last cue: %+v", s)
	}
}

func TestParseVTT(t *testing.T) {
	format, segments, err := Parse(bytes.NewReader(fixture(t, "class.vtt")))
	if err != nil || format != VTT {
		t.Fatalf("Parse: %q %v", format, err)
	}
	text := joined(segments)
	// The header, the NOTE, the speaker tags and the styling are gone.
	for _, gone := range []string{"WEBVTT", "Kind:", "자동 자막", "화자1", "<", "align:"} {
		if strings.Contains(text, gone) {
			t.Errorf("%q left in:\n%s", gone, text)
		}
	}
	// A repeated cue is folded into one; minutes:seconds times are read.
	if strings.Count(text, "프로세스는 실행 중인") != 1 {
		t.Errorf("repeated cue kept:\n%s", text)
	}
	if s := segments[0]; s.Start != 1000 || s.End != 13000 || !strings.HasPrefix(s.Text, "자 출석 부를게요 김철수") {
		t.Errorf("first cue: %+v", s)
	}
	if s := segments[len(segments)-1]; s.Start != 104000 || !strings.HasSuffix(s.Text, "context switch라고 하죠") {
		t.Errorf("last cue: %+v", s)
	}
	if !strings.Contains(text, "이 PCB 구성은 시험에 꼭 나옵니다") {
		t.Errorf("styled cue:\n%s", text)
	}
}

func TestParseText(t *testing.T) {
	format, segments, err := Parse(bytes.NewReader(fixture(t, "class.txt")))
	if err != nil || format != TXT {
		t.Fatalf("Parse: %q %v", format, err)
	}
	if len(segments) != 9 {
		t.Fatalf("%d lines, want 9", len(segments))
	}
	for i, s := range segments {
		if s.Start != NoTime || s.End != NoTime {
			t.Errorf("line %d has a time: %+v", i, s)
		}
		// A blank line starts a paragraph; the two lines of one paragraph stay together.
		if want := i > 0 && i != 3; s.Break != want {
			t.Errorf("line %d: break %v, want %v", i, s.Break, want)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for name, data := range map[string]string{
		"not UTF-8":       "\xff\xfe\x00a\x00b",
		"empty":           "\n \n\t\n",
		"only cue markup": "1\n00:00:01,000 --> 00:00:02,000\n<i></i>\n",
	} {
		if _, _, err := Parse(strings.NewReader(data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, _, err := Parse(strings.NewReader("\xEF\xBB\xBF첫 줄\r\n둘째 줄\r\n")); err != nil {
		t.Errorf("BOM and CRLF: %v", err)
	}
}

// The roll call is taken out of every format, and a student named later in
// the lecture is masked; the lecture itself is left as it was.
func TestHideNamesTakesOutTheRollCall(t *testing.T) {
	for _, file := range []string{"class.srt", "class.vtt", "class.txt"} {
		t.Run(file, func(t *testing.T) {
			_, segments, err := Parse(bytes.NewReader(fixture(t, file)))
			if err != nil {
				t.Fatal(err)
			}
			kept, report := HideNames(segments)
			text := joined(kept)
			for _, name := range fakeNames {
				if strings.Contains(text, name) {
					t.Errorf("%s is still in:\n%s", name, text)
				}
			}
			if report.Stretches != 1 || report.Names != 5 || report.Masked != 1 {
				t.Errorf("report %+v, want 1 stretch, 5 names, 1 masked", report)
			}
			for _, want := range []string{
				"자 출석 부를게요",
				"아까 " + Mask + " 학생이 질문한 것처럼",
				"프로세스는 실행 중인 프로그램이에요",
				"이 PCB 구성은 시험에 꼭 나옵니다",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("%q is missing from:\n%s", want, text)
				}
			}
			for _, s := range kept {
				if strings.TrimSpace(s.Text) == "" || s.Text == "네" || s.Text == "예" {
					t.Errorf("a roll-call answer was kept: %q", s.Text)
				}
			}
		})
	}
}

// Words shaped like names in ordinary speech, and a single answer, are not a
// roll call.
func TestHideNamesLeavesOrdinarySpeech(t *testing.T) {
	speech := []Segment{
		{Start: NoTime, End: NoTime, Text: "오늘은 정리를 하고 이번에 여기서 조금만 더 보면 됩니다"},
		{Start: NoTime, End: NoTime, Text: "질문 있나요? 네 좋아요. 지금은 이렇게 하고 여러분 학생 여러분 다음 장 볼게요"},
		{Start: NoTime, End: NoTime, Text: "Kim Lee Park Choi Jung are not checked here"},
	}
	kept, report := HideNames(append([]Segment(nil), speech...))
	if report != (NameReport{}) || joined(kept) != joined(speech) {
		t.Fatalf("ordinary speech changed: %+v\n%s", report, joined(kept))
	}
}

// A roll call with nobody answering, names read one after another.
func TestHideNamesTakesOutAListOfNames(t *testing.T) {
	segments := []Segment{
		{Start: NoTime, End: NoTime, Text: "조 편성 발표할게요 1조 김철수 이영희 박민수 최지우 이렇게 네 명이고요"},
		{Start: NoTime, End: NoTime, Text: "김철수가 조장이에요"},
	}
	kept, report := HideNames(segments)
	text := joined(kept)
	for _, name := range fakeNames[:4] {
		if strings.Contains(text, name) {
			t.Fatalf("%s is still in: %s", name, text)
		}
	}
	if !strings.Contains(text, "조 편성 발표할게요 1조 이렇게 네 명이고요") || !strings.Contains(text, Mask+"가 조장이에요") || report.Names != 4 {
		t.Fatalf("%+v\n%s", report, text)
	}
}

func TestParagraphs(t *testing.T) {
	_, segments, err := Parse(bytes.NewReader(fixture(t, "class.srt")))
	if err != nil {
		t.Fatal(err)
	}
	kept, _ := HideNames(segments)
	paragraphs := Paragraphs(kept)
	// Each pause of four seconds or more after enough words starts a paragraph;
	// the short leftover of the roll call joins the first sentence of the lecture.
	if len(paragraphs) != 7 {
		t.Fatalf("%d paragraphs, want 7: %+v", len(paragraphs), paragraphs)
	}
	if p := paragraphs[0]; p.Start != 1000 || p.End != 26000 || !strings.HasPrefix(p.Text, "자 출석 부를게요 없나요 오늘은") {
		t.Errorf("first paragraph: %+v", p)
	}
	if p := paragraphs[2]; p.Start != 45000 || p.End != 52000 {
		t.Errorf("third paragraph: %+v", p)
	}

	_, lines, err := Parse(bytes.NewReader(fixture(t, "class.txt")))
	if err != nil {
		t.Fatal(err)
	}
	kept, _ = HideNames(lines)
	if got := Paragraphs(kept); len(got) != 8 || got[2].Start != NoTime || !strings.Contains(got[2].Text, "block에 레지스터랑") {
		t.Errorf("text paragraphs: %+v", got)
	}

	// One very long line is cut, at sentence ends where there are some.
	long := strings.Repeat("프로세스는 실행 중인 프로그램입니다. ", 60)
	cut := Paragraphs([]Segment{{Start: NoTime, End: NoTime, Text: long}})
	if len(cut) < 3 {
		t.Fatalf("long line: %d paragraphs", len(cut))
	}
	for _, p := range cut {
		if n := len([]rune(p.Text)); n > paragraphMax || !strings.HasSuffix(p.Text, "입니다.") {
			t.Errorf("piece of %d characters: %q", n, p.Text)
		}
	}
}

func TestSplitPages(t *testing.T) {
	pages := SplitPages("--- page 1 ---\nOne\n\n--- page 2 ---\n\n--- page 3 ---\nThree\nlines", 3)
	if len(pages) != 3 || pages[0] != "One" || pages[1] != "" || pages[2] != "Three\nlines" {
		t.Fatalf("%q", pages)
	}
}

// slides are the pages of the fixture class's lecture.
var slides = []string{
	"Operating Systems\n1주차: 프로세스와 스레드",
	"Process\n프로세스는 실행 중인 프로그램이다\nPCB (process control block): 레지스터, 프로그램 카운터",
	"Thread\n스레드는 프로세스 안의 실행 흐름\n코드, 데이터, 힙을 공유하고 스택은 따로 가진다",
	"Context switch\n문맥 교환: 레지스터를 PCB에 저장하고 다음 프로세스를 불러온다",
}

func TestMatchPlacesParagraphsOnPages(t *testing.T) {
	_, segments, err := Parse(bytes.NewReader(fixture(t, "class.srt")))
	if err != nil {
		t.Fatal(err)
	}
	kept, _ := HideNames(segments)
	paragraphs := Paragraphs(kept)
	got := Match(slides, paragraphs)
	want := []struct {
		page    int
		kind    Kind
		decided Decided
	}{
		{1, Explain, ByText}, // today: processes and threads
		{2, Explain, ByText}, // what a process is, the PCB
		{2, Explain, ByText}, // "the PCB is on the exam": about the page, like any other
		{0, Extra, Pending},  // a story between pages 2 and 3: which page was on screen?
		{3, Explain, ByText}, // threads
		{3, Explain, ByText}, // the student's question about the stack
		{4, Explain, ByText}, // context switch
	}
	for i, w := range want {
		p := got[i]
		if (w.page != 0 && p.Page != w.page) || p.Kind != w.kind || p.Decided != w.decided {
			t.Errorf("paragraph %d %q: %+v, want page %d %s %s", i, paragraphs[i].Text, p, w.page, w.kind, w.decided)
		}
	}
	if p := got[3]; p.From != 2 || p.To != 3 {
		t.Errorf("the story's candidates: pages %d to %d, want 2 to 3", p.From, p.To)
	}
}

// Off-topic talk between paragraphs of the same page, talk about the exam
// included, is placed on that page by order, as not in the slides.
func TestMatchSettlesByOrder(t *testing.T) {
	paragraphs := []Paragraph{
		{Text: "스레드는 프로세스 안의 실행 흐름이고 코드 데이터 힙은 공유해요"},
		{Text: "잠깐 창문 좀 닫아 줄래요 바람이 많이 부네요"},
		{Text: "스택은 스레드마다 따로 가지고 힙은 공유한다는 걸 기억하세요"},
		{Text: "이 부분은 기말고사에 나와요"},
		{Text: "다시 스레드의 실행 흐름과 공유하는 힙 이야기로 돌아가면"},
	}
	got := Match(slides, paragraphs)
	if p := got[1]; p.Page != 3 || p.Kind != Extra || p.Decided != ByOrder {
		t.Errorf("aside: %+v", p)
	}
	if p := got[3]; p.Page != 3 || p.Kind != Extra || p.Decided != ByOrder {
		t.Errorf("talk about the exam: %+v", p)
	}
}

// The path through the pages goes forward with the lecture, does not jump
// for a single weak resemblance, and can go back for a clear one.
func TestBestPath(t *testing.T) {
	scores := [][]float64{
		{0.5, 0, 0, 0},
		{0.1, 0, 0, 0},
		{0, 0.4, 0, 0},
		{0, 0.05, 0, 0.08}, // weakly like page 4: stays on 2
		{0, 0, 0.5, 0},
		{0.6, 0, 0, 0}, // clearly back to page 1
	}
	if got := bestPath(len(scores), 4, func(i int) []float64 { return scores[i] }); !slices.Equal(got, []int{0, 0, 1, 1, 2, 0}) {
		t.Fatalf("path %v", got)
	}
}
