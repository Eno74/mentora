package search

import (
	"slices"
	"strings"
	"testing"

	"harness/internal/llm"
)

func TestTokensCutHangulIntoPairsAndKeepWords(t *testing.T) {
	got := Tokens("스택에서 pop은 O(1)이고, 큐 C언어")
	want := "스택 택에 에서 pop 은 o 1 이고 큐 c 언어"
	if got != want {
		t.Errorf("tokens %q, want %q", got, want)
	}
}

func texts(terms []Term) []string {
	var out []string
	for _, t := range terms {
		s := t.Text
		if t.Prefix {
			s += "*"
		}
		out = append(out, s)
	}
	return out
}

// What a question asks about is searched for, not how it asks.
func TestTermsLeaveOutHowTheQuestionIsAsked(t *testing.T) {
	for question, want := range map[string][]string{
		"스택이 뭐야? 설명해 줘":               {"스택", "택이"},
		"5쪽 핵심 개념을 표로 정리해 줘":          {"핵심", "개념", "념을", "표로"},
		"What is a pointer, and why?": {"pointer"},
		"힙 정렬 시간 복잡도":                 {"힙*", "정렬", "시간", "복잡", "잡도"},
		"이거 왜 그래?":                    nil,
	} {
		if got := texts(Terms(question, 10)); !slices.Equal(got, want) {
			t.Errorf("%q: terms %q, want %q", question, got, want)
		}
	}
	if got := Match(Terms("힙 정렬", 10)); got != `"힙"* OR "정렬"` {
		t.Errorf("match %s", got)
	}
	var many []string
	for i := range 50 {
		many = append(many, string([]rune{0xB000 + rune(i)*3, 0xC000 + rune(i)*5}))
	}
	if got := Terms(strings.Join(many, " "), 100); len(got) != maxTerms {
		t.Errorf("%d terms, want at most %d", len(got), maxTerms)
	}
}

// A long page is cut to the lines where the terms are, within budget.
func TestExcerptKeepsWhereTheTermsAre(t *testing.T) {
	var lines []string
	for range 60 {
		lines = append(lines, "관계없는 문장이 여기 길게 이어진다.")
	}
	lines[40] = "다익스트라 알고리즘은 음수 간선이 있으면 틀린 답을 낸다."
	text := strings.Join(lines, "\n")
	terms := Terms("다익스트라 음수 간선", 10)
	got := Excerpt(text, terms, 120)
	if !strings.Contains(got, "다익스트라 알고리즘은") || !strings.HasPrefix(got, "…\n") || !strings.HasSuffix(got, "\n…") {
		t.Errorf("excerpt:\n%s", got)
	}
	if n := llm.EstimateTokens(strings.Trim(got, "…\n")); n > 120 {
		t.Errorf("excerpt of %d tokens, budget 120", n)
	}
	if short := "짧은 쪽"; Excerpt(short, terms, 120) != short {
		t.Error("a page within budget is cut")
	}
	// One line longer than budget: the part from its term.
	long := strings.Repeat("앞 내용 ", 200) + "다익스트라 " + strings.Repeat("뒤 내용 ", 200)
	got = Excerpt(long, terms, 50)
	if !strings.Contains(got, "다익스트라") || !strings.HasPrefix(got, "…") || llm.EstimateTokens(got) > 50 {
		t.Errorf("cut of a long line (%d tokens): %q", llm.EstimateTokens(got), got)
	}
}

func TestPagesAndChunks(t *testing.T) {
	got := Pages("--- page 1 ---\nA\n\n--- page 3 ---\n B \n")
	if !slices.Equal(got, []Page{{1, "A"}, {3, "B"}}) {
		t.Errorf("pages %+v", got)
	}
	if Pages("no markers") != nil {
		t.Error("a text without markers has pages")
	}
	text := strings.Repeat("문단 하나의 줄이다.\n", 30) + "\n" + strings.Repeat("x", 250)
	chunks := Chunks(text, 100)
	if strings.Join(chunks, "") == "" || len(chunks) < 4 {
		t.Fatalf("chunks %q", chunks)
	}
	for _, c := range chunks {
		if n := len([]rune(c)); n > 100 {
			t.Errorf("chunk of %d characters", n)
		}
	}
	if joined := strings.Join(chunks, ""); strings.Count(joined, "x") != 250 || strings.Count(joined, "문단") != 30 {
		t.Errorf("chunks lost text: %q", chunks)
	}
}
