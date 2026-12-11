package study

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"harness/internal/llm"
)

// A long material does not fit: the model gets the page on screen and the
// pages around it, nearest first, and only those can be cited.
func TestChatPagesAroundTheFocusWithinBudget(t *testing.T) {
	var b strings.Builder
	for n := 1; n <= 40; n++ {
		fmt.Fprintf(&b, "--- page %d ---\n%s\n\n", n, strings.Repeat(fmt.Sprintf("page %d words ", n), 40))
	}
	one := llm.EstimateTokens(strings.Repeat("page 10 words ", 40)) + 12
	text, read := chatPages(b.String(), []int{10, 10, 30}, one*5)
	if !slices.Equal(read, []int{9, 10, 11, 29, 30}) {
		t.Fatalf("read %v", read)
	}
	if !strings.Contains(text, "=== page 30 ===\n") || strings.Contains(text, "=== page 12 ===") || !strings.Contains(text, "not given here") {
		t.Errorf("pages given:\n%.300s", text)
	}
	if got := citedPages("a [p.10] b [p.12] c [p.30][p.10] [p. 9]", read); !slices.Equal(got, []int{10, 30, 9}) {
		t.Errorf("cited %v", got)
	}

	// A short one goes in whole.
	if _, read := chatPages("--- page 1 ---\nA\n\n--- page 2 ---\nB", []int{2}, 1000); !slices.Equal(read, []int{1, 2}) {
		t.Errorf("short material read %v", read)
	}
	// A text material has no pages to cite.
	text, read = chatPages("plain notes", []int{1}, 1000)
	if read != nil || !strings.Contains(text, "plain notes") {
		t.Errorf("text material: %v %q", read, text)
	}
}
