package study

import (
	"encoding/json"
	"strings"
	"testing"

	"harness/internal/extract"
)

func TestCheckStoryBeats(t *testing.T) {
	story := func(beats ...storyBeat) json.RawMessage {
		raw, _ := json.Marshal(storyResult{Title: "t", Question: "q", Closing: "c [p.8]", Story: beats})
		return raw
	}
	beat := func(from, to int) storyBeat {
		return storyBeat{From: from, To: to, Title: "t", Problem: "p", Answer: "a"}
	}
	// A cover and a closing page may stay outside every beat.
	if err := checkStory(story(beat(2, 3), beat(4, 6), beat(7, 7)), 8); err != nil {
		t.Fatalf("beats in order: %v", err)
	}
	for name, raw := range map[string]json.RawMessage{
		"overlap":       story(beat(1, 3), beat(3, 5), beat(6, 8)),
		"out of order":  story(beat(4, 5), beat(1, 3), beat(6, 8)),
		"past the end":  story(beat(1, 3), beat(4, 5), beat(6, 9)),
		"too few":       story(beat(1, 4), beat(5, 8)),
		"too many":      story(beat(1, 1), beat(2, 2), beat(3, 3), beat(4, 4), beat(5, 5), beat(6, 6), beat(7, 7), beat(8, 8)),
		"no answer":     story(beat(1, 3), beat(4, 5), storyBeat{From: 6, To: 8, Title: "t", Problem: "p"}),
		"chip past end": json.RawMessage(strings.Replace(string(story(beat(1, 3), beat(4, 5), beat(6, 8))), "[p.8]", "[p.9]", 1)),
	} {
		if err := checkStory(raw, 8); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A handout of two pages has a story of two beats at most.
	short, _ := json.Marshal(storyResult{Title: "t", Question: "q", Closing: "c [p.2]", Story: []storyBeat{beat(1, 1), beat(2, 2)}})
	if err := checkStory(short, 2); err != nil {
		t.Fatalf("a story of a short handout: %v", err)
	}
}

func TestCheckPagesExplainsEveryPage(t *testing.T) {
	page := func(n int, tag, explain string) pageExplained {
		return pageExplained{Page: n, Tag: tag, Title: "제목", Explain: explain}
	}
	note := func(pages ...pageExplained) json.RawMessage {
		raw, _ := json.Marshal(pagesResult{Title: "t", Pages: pages})
		return raw
	}
	long := strings.Repeat("가", pageCharsMax["core"]+1)
	code := "```c\n" + long + "\n```\n| " + long + " |\n짧은 설명"
	if err := checkPages(note(page(3, "meta", "표지야."), page(4, "core", code)), 3, 4, false); err != nil {
		t.Fatalf("pages 3 and 4 (code and tables are not counted): %v", err)
	}
	heard := page(4, "core", "설명")
	heard.Remarks = []string{"강조함 (유닉스09 05:18)"}
	if err := checkPages(note(page(3, "meta", "표지야."), heard), 3, 4, true); err != nil {
		t.Fatalf("remarks from a transcript: %v", err)
	}
	for name, raw := range map[string]json.RawMessage{
		"missing page":         note(page(3, "core", "a")),
		"out of order":         note(page(4, "core", "a"), page(3, "core", "b")),
		"unknown tag":          note(page(3, "important", "a"), page(4, "core", "b")),
		"empty":                note(page(3, "core", " "), page(4, "core", "b")),
		"too long":             note(page(3, "core", long), page(4, "core", "b")),
		"long background":      note(page(3, "background", strings.Repeat("가", 301)), page(4, "core", "b")),
		"chip off the run":     note(page(3, "core", "a [p.5]"), page(4, "core", "b")),
		"remarks unheard":      note(page(3, "core", "a"), heard),
		"title of two lines":   note(pageExplained{Page: 3, Tag: "core", Title: "a\nb", Explain: "a"}, page(4, "core", "b")),
		"no title":             note(pageExplained{Page: 3, Tag: "core", Explain: "a"}, page(4, "core", "b")),
		"extra chip off range": note(pageExplained{Page: 3, Tag: "core", Title: "t", Explain: "a", Extra: "b [p.9]"}, page(4, "core", "b")),
	} {
		if err := checkPages(raw, 3, 4, false); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A page the class did not explain is marked so when the run had what the
// class said and the model says so, or when the run had nothing because the
// class transcripts are placed on other pages only; never without class
// transcripts, and never on a page the professor is quoted on.
func TestPageResultMarksWhatTheClassDidNotExplain(t *testing.T) {
	raw, _ := json.Marshal(pagesResult{Title: "t", Pages: []pageExplained{
		{Page: 1, Tag: "core", Title: "가", Explain: "설명", Remarks: []string{"예를 들어 설명함 (유닉스09 05:18)"}},
		{Page: 2, Tag: "support", Title: "나", Explain: "설명", Untaught: true, Extra: "자료 밖 사실.\n둘째 줄."},
		{Page: 3, Tag: "meta", Title: "다", Explain: "표지"},
	}})
	heardOn := func(pages ...int) *noteWriter {
		w := &noteWriter{}
		for _, p := range pages {
			w.remarks = append(w.remarks, noteRemark{page: p})
		}
		return w
	}
	r, err := heardOn(1).pageResult(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"### 가\n\n설명\n\n> 「교수님」 수업에서\n> - 예를 들어 설명함 (유닉스09 05:18)",
		"### 나\n\n설명\n\n> 수업에서 설명 안 함\n\n> 보충 (자료·수업에 없음)\n>\n> 자료 밖 사실.\n> 둘째 줄.",
		"### 다\n\n표지",
	}
	for i, b := range r.Blocks {
		if b.From != i+1 || b.To != i+1 || b.Markdown != want[i] {
			t.Errorf("block %d: %d–%d %q, want %q", i, b.From, b.To, b.Markdown, want[i])
		}
	}
	if r.Blocks[1].Tag != "support" {
		t.Errorf("tag %q", r.Blocks[1].Tag)
	}
	// Without a transcript for the run: what the class said elsewhere
	// decides, and the model's remarks are not taken.
	r, _ = heardOn(1, 5).pageResult(raw, false)
	for i, untaught := range []bool{false, true, true} {
		if got := strings.Contains(r.Blocks[i].Markdown, "수업에서 설명 안 함"); got != untaught || strings.Contains(r.Blocks[i].Markdown, "「교수님」") {
			t.Errorf("page %d without a transcript for the run: %q", i+1, r.Blocks[i].Markdown)
		}
	}
	// No class transcripts at all: nothing is untaught.
	r, _ = heardOn().pageResult(raw, false)
	for _, b := range r.Blocks {
		if strings.Contains(b.Markdown, "수업에서 설명 안 함") {
			t.Errorf("without transcripts: %q", b.Markdown)
		}
	}
}

func TestStoryMarkdownChipsEachBeat(t *testing.T) {
	md := storyMarkdown(storyResult{Question: "시간을\n어떻게 다루나?", Story: []storyBeat{
		{From: 2, To: 5, Title: "초 하나로 세기", Problem: "p", Answer: "a", Tradeoff: "t", Bridge: "b"},
		{From: 6, To: 6, Title: "사람이 읽는 시간", Problem: "p2", Answer: "a2"},
	}})
	want := "### 이 강의의 흐름\n\n이 강의가 답하는 질문: 시간을 어떻게 다루나?\n\n" +
		"#### ① 초 하나로 세기 [p.2–5]\n\n- 문제: p\n- 해결: a\n- 대가·한계: t\n- 다음으로: b\n\n" +
		"#### ② 사람이 읽는 시간 [p.6]\n\n- 문제: p2\n- 해결: a2"
	if md != want {
		t.Fatalf("story:\n%s\nwant:\n%s", md, want)
	}
	if pages := chipPages(md); len(pages) != 3 || pages[0] != 2 || pages[1] != 5 || pages[2] != 6 {
		t.Fatalf("chips name pages %v", pages)
	}
}

// The audit names the restored blanks, the original's bold terms and the
// values of a page its explanation leaves out, but not a page number.
func TestAuditPagesNamesWhatIsMissing(t *testing.T) {
	pages := []extract.LecturePage{{Text: "The **Epoch** is 1970, [[covered: UTC]] time.\n`tm_year` counts from 1900; 3.5 seconds\n16"}}
	note := func(explain string) json.RawMessage {
		raw, _ := json.Marshal(pagesResult{Title: "t", Pages: []pageExplained{{Page: 1, Tag: "core", Title: "t", Explain: explain}}})
		return raw
	}
	if err := auditPages(note("Epoch (기준 시각)은 1970년 UTC 기준이고 `tm_year`는 1900부터, 3.5초."), pages); err != nil {
		t.Fatalf("a complete note: %v", err)
	}
	err := auditPages(note("epoch는 1970년부터야."), pages)
	if err == nil {
		t.Fatal("a note without the restored blank and the values was accepted")
	}
	for _, want := range []string{`"UTC"`, `"1900"`, `"3.5"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the audit does not name %s: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), `"16"`) || strings.Contains(err.Error(), `"Epoch"`) {
		t.Errorf("the audit names a page number or what is there: %v", err)
	}
}

// What half the pages repeat (a running foot with the lecturer's name) is
// not asked for.
func TestAuditPagesSkipsRunningHeads(t *testing.T) {
	foot := "\n**Laihyuk Park** 2026"
	pages := []extract.LecturePage{{Text: "cover" + foot}, {Text: "a" + foot}, {Text: "b" + foot}, {Text: "value 42" + foot}}
	raw, _ := json.Marshal(pagesResult{Title: "t", Pages: []pageExplained{{Page: 4, Tag: "core", Title: "t", Explain: "값은 42야."}}})
	if err := auditPages(raw, pages); err != nil {
		t.Fatalf("a running foot was asked for: %v", err)
	}
}
