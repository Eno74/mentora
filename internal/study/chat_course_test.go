package study

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"harness/internal/llm"
	"harness/internal/study/search"
	"harness/internal/study/store"
)

// However many pages match, the excerpts stay within their budget: a few,
// each cut to where the question's words are, one per page of a material,
// not too many of one material, none that matches far worse than the best.
func TestExcerptsStayWithinTheirBudget(t *testing.T) {
	terms := search.Terms("신뢰구간 표준오차", 10)
	long := strings.Repeat("관계없는 문장이 길게 이어진다.\n", 80) + "신뢰구간은 표준오차의 1.96배다.\n" + strings.Repeat("다른 이야기.\n", 80)
	var hits []store.SearchHit
	for m := int64(1); m <= 8; m++ {
		for p := 1; p <= 3; p++ {
			hits = append(hits, store.SearchHit{MaterialID: m, Material: fmt.Sprintf("%d주차.pdf", m), Source: store.SearchMaterial, Page: p, Text: long, Score: -10})
		}
	}
	// The same page in the lecture note, and one with a word only, and a weak match.
	hits = slices.Insert(hits, 1, store.SearchHit{MaterialID: 1, Material: "1주차.pdf", Source: store.SearchNote, Page: 1, Text: long, Score: -10})
	hits = slices.Insert(hits, 2, store.SearchHit{MaterialID: 9, Material: "한 낱말.pdf", Source: store.SearchMaterial, Page: 1, Text: "신뢰", Score: -9})
	hits = append([]store.SearchHit{{MaterialID: 10, Material: "best.pdf", Source: store.SearchTranscript, Page: 4, Text: "신뢰구간 표준오차", Score: -20}}, hits...)
	hits = append(hits, store.SearchHit{MaterialID: 11, Material: "weak.pdf", Source: store.SearchMaterial, Page: 1, Text: "신뢰구간 표준오차", Score: -1})

	block, refs := excerpts(hits, terms, courseTokens)
	if n := llm.EstimateTokens(block); n > courseTokens {
		t.Errorf("excerpts of %d tokens, budget %d", n, courseTokens)
	}
	if len(refs) == 0 || len(refs) > courseExcerpts || refs[0].MaterialID != 10 || refs[0].Source != store.SearchTranscript {
		t.Fatalf("refs %+v", refs)
	}
	per := map[int64]int{}
	for i, r := range refs {
		per[r.MaterialID]++
		if per[r.MaterialID] > excerptsPerItem || r.MaterialID == 9 || r.MaterialID == 11 || slices.ContainsFunc(refs[:i], func(x store.ChatRef) bool { return x.MaterialID == r.MaterialID && x.Page == r.Page }) {
			t.Errorf("excerpt %d %+v should not be given: %+v", i, r, refs)
		}
		if !strings.Contains(block, refMark(r)) {
			t.Errorf("no marker %s", refMark(r))
		}
	}
	if strings.Count(block, "신뢰구간은 표준오차의 1.96배다.") != len(refs)-1 || strings.Contains(block, strings.Repeat("관계없는 문장이 길게 이어진다.\n", 60)) {
		t.Errorf("excerpts are not cut to the matching lines:\n%s", block)
	}
	if block, refs := excerpts(nil, terms, courseTokens); block != "" || refs != nil {
		t.Errorf("nothing found gave %q %v", block, refs)
	}
}

func TestCitedRefsAreOnlyExcerptsGiven(t *testing.T) {
	given := []store.ChatRef{{MaterialID: 5, Name: "a", Page: 2}, {MaterialID: 7, Name: "b", Page: 0}, {MaterialID: 5, Name: "a", Page: 3}}
	got := citedRefs("x [#5 p.3] y [#9 p.1] [#5, p. 2] [p.2] [#7] [#5 p.3] [#7 p.1]", given)
	if !slices.Equal(got, []store.ChatRef{given[2], given[0], given[1]}) {
		t.Errorf("cited %+v", got)
	}
}
