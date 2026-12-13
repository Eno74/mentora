package study

import (
	"maps"
	"strings"
	"testing"

	"harness/internal/study/search"
	"harness/internal/study/store"
)

// A mix shares the questions by the weights, the largest remainders first;
// a set is written in runs of at most predictBatch, its kinds spread over
// them.
func TestPredictMixAndBatches(t *testing.T) {
	for _, c := range []struct {
		count   int
		weights map[string]int
		want    map[string]int
	}{
		{10, map[string]int{"choice": 4, "ox": 2, "short": 2, "essay": 2}, map[string]int{"choice": 4, "ox": 2, "short": 2, "essay": 2}},
		{5, map[string]int{"choice": 1, "essay": 1}, map[string]int{"choice": 3, "essay": 2}},
		{7, map[string]int{"choice": 12, "ox": 3, "code": 6}, map[string]int{"choice": 4, "ox": 1, "code": 2}},
		{1, map[string]int{"choice": 1, "ox": 1, "short": 1}, map[string]int{"choice": 1}},
	} {
		if got := apportion(c.count, c.weights); !maps.Equal(got, c.want) {
			t.Errorf("%d of %v: %v, want %v", c.count, c.weights, got, c.want)
		}
	}
	batches := predictBatches(map[string]int{"choice": 9, "ox": 5, "short": 4, "essay": 4}, predictBatch)
	if len(batches) != 3 {
		t.Fatalf("22 questions in %d runs: %v", len(batches), batches)
	}
	sum := map[string]int{}
	for _, b := range batches {
		if total(b) > predictBatch || b["essay"] == 0 || b["choice"] < 2 {
			t.Errorf("a run of %v", b)
		}
		for g, n := range b {
			sum[g] += n
		}
	}
	if !maps.Equal(sum, map[string]int{"choice": 9, "ox": 5, "short": 4, "essay": 4}) {
		t.Errorf("the runs write %v", sum)
	}
	if halves := halveBatch(map[string]int{"choice": 3, "essay": 1}); len(halves) != 2 || total(halves[0])+total(halves[1]) != 4 {
		t.Errorf("halves: %v", halves)
	}
}

func TestPredictName(t *testing.T) {
	for _, c := range []struct {
		kind  string
		weeks []int
		n     int
		want  string
	}{
		{"final", []int{3, 4, 5, 6, 7}, 9, "기말 · 3~7주"},
		{"midterm", []int{1, 3, 5}, 3, "중간 · 1·3·5주"},
		{"other", []int{4}, 2, "4주"},
		{"quiz", nil, 2, "퀴즈 · 자료 2개"},
	} {
		if got := predictName(c.kind, c.weeks, c.n); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.kind, c.weeks, got, c.want)
		}
	}
	if got := PastLabel(store.PastExam{Origin: store.PastGenerated, Name: "기말 · 3~7주", Year: 2026, Kind: "final"}); got != "예상 기말 · 3~7주" {
		t.Errorf("label: %q", got)
	}
}

// The excerpts of a scope: what the search ranked first, then of every
// material in turn what the professor said, its note and its text, spread
// over its pages; within the budget, in the order of the scope.
func TestPredictExcerpts(t *testing.T) {
	page := func(material int64, source string, n int, text string) store.SearchHit {
		return store.SearchHit{MaterialID: material, Material: map[int64]string{1: "w3.pdf", 2: "w4.pdf"}[material], Source: source, Page: n, Text: text}
	}
	var pages []store.SearchHit
	for n := 1; n <= 20; n++ {
		pages = append(pages, page(1, store.SearchMaterial, n, "text of page "+strings.Repeat("filler ", 10)))
	}
	pages = append(pages, page(2, store.SearchMaterial, 1, "scheduling round robin"), page(2, store.SearchTranscript, 1, "이건 시험에 나옵니다: round robin"))
	ranked := []store.SearchHit{page(1, store.SearchMaterial, 17, "")}
	terms := search.Terms("round robin scheduling", 8)
	text, refs := predictExcerpts([]int64{1, 2}, pages, ranked, terms, 400)
	if !strings.Contains(text, "=== excerpt [#1 p.17]") || !strings.Contains(text, "=== excerpt [#2 p.1]") {
		t.Fatalf("excerpts:\n%s", text)
	}
	if strings.Index(text, "[#1 p.") > strings.Index(text, "[#2 p.1]") {
		t.Errorf("not in the order of the scope:\n%s", text)
	}
	if !strings.Contains(text, "what the professor said") || !strings.Contains(text, "이건 시험에 나옵니다") {
		t.Errorf("the professor's words are left out:\n%s", text)
	}
	if strings.Count(text, "=== excerpt") > 6 || len(refs) < 3 {
		t.Errorf("%d excerpts, %d refs within 400 tokens:\n%s", strings.Count(text, "=== excerpt"), len(refs), text)
	}
	if got := spread(8); len(got) != 8 || got[0] != 0 || got[1] != 4 || got[2] != 2 || got[3] != 6 {
		t.Errorf("spread: %v", got)
	}
}

// A run is sent back when it wrote other kinds or numbers of questions than
// asked, or a choice or true-or-false question whose answer cannot be marked.
func TestCheckPredicted(t *testing.T) {
	choice := predictWritten{Kind: "choice", Body: "Which?", Choices: []string{"a", "b"}, Answer: "2"}
	essay := predictWritten{Kind: "essay", Body: "Explain.", Answer: "Because."}
	if err := checkPredicted([]predictWritten{choice, essay}, map[string]int{"choice": 1, "essay": 1}); err != nil {
		t.Errorf("as asked: %v", err)
	}
	for what, list := range map[string][]predictWritten{
		"too few":          {choice},
		"another kind":     {choice, {Kind: "ox", Body: "True?", Answer: "O"}},
		"no choice named":  {{Kind: "choice", Body: "Which?", Choices: []string{"a", "b"}, Answer: "the second"}, essay},
		"one choice":       {{Kind: "choice", Body: "Which?", Choices: []string{"a"}, Answer: "1"}, essay},
		"without a answer": {choice, {Kind: "essay", Body: "Explain."}},
	} {
		if err := checkPredicted(list, map[string]int{"choice": 1, "essay": 1}); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
}
