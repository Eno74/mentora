package study

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/study/store"
)

func material(id int64, name, text string) store.MaterialText {
	return store.MaterialText{
		Material: store.Material{ID: id, Name: name, Kind: "text", Chars: utf8.RuneCountInString(text), Tokens: llm.EstimateTokens(text)},
		Text:     text,
	}
}

// pagedText is n pages in the shape the PDF extractor produces.
func pagedText(n int, line string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "--- page %d ---\n", i)
		for range 20 {
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

func TestPlanKeepsEverythingInOnePartWhenItFits(t *testing.T) {
	materials := []store.MaterialText{material(1, "a.txt", "alpha beta gamma"), material(2, "b.txt", "델타 엡실론")}
	parts := Plan(materials, 1000)
	if len(parts) != 1 || len(parts[0].Segments) != 2 || !parts[0].Segments[0].Whole() || !parts[0].Segments[1].Whole() {
		t.Fatalf("parts: %+v", parts)
	}
}

// The reason for splitting at all: nothing may be dropped. Whatever the
// budget, the parts together are every character of every material, once, in
// order, and no part is larger than the budget.
func TestPlanCoversEveryCharacterOnceWithinTheBudget(t *testing.T) {
	materials := []store.MaterialText{
		material(1, "week1.pdf", pagedText(30, "A process is a program in execution with its own address space.")),
		material(2, "notes.md", "short note between two long files"),
		material(3, "week2.pdf", pagedText(25, "스레드는 같은 주소 공간을 공유하는 실행 흐름이다.")),
		material(4, "wall.txt", strings.Repeat("x", 9000)), // no place to cut at all
	}
	for _, budget := range []int{700, 2500, 6000, 1_000_000} {
		parts := Plan(materials, budget)
		rebuilt := map[int64]string{}
		next := map[int64]int{}
		order := []int64{}
		for i, part := range parts {
			tokens := 0
			for _, s := range part.Segments {
				if s.From != next[s.Material.ID] {
					t.Fatalf("budget %d: material %d continues at %d, expected %d", budget, s.Material.ID, s.From, next[s.Material.ID])
				}
				if len(order) == 0 || order[len(order)-1] != s.Material.ID {
					order = append(order, s.Material.ID)
				}
				next[s.Material.ID] = s.To
				rebuilt[s.Material.ID] += s.Text
				tokens += llm.EstimateTokens(s.Text)
			}
			if tokens > budget+len(part.Segments) { // rounding: at most one token per segment
				t.Errorf("budget %d: part %d holds about %d tokens", budget, i+1, tokens)
			}
		}
		for _, m := range materials {
			if rebuilt[m.ID] != m.Text {
				t.Errorf("budget %d: material %d was not reproduced exactly (%d of %d characters)", budget, m.ID, utf8.RuneCountInString(rebuilt[m.ID]), m.Chars)
			}
		}
		if fmt.Sprint(order) != "[1 2 3 4]" {
			t.Errorf("budget %d: materials came in order %v", budget, order)
		}
		if budget == 1_000_000 && len(parts) != 1 {
			t.Errorf("a budget that fits everything gave %d parts", len(parts))
		}
		if budget == 700 && len(parts) < 10 {
			t.Errorf("a small budget gave only %d parts", len(parts))
		}
	}
}

// A part whose notes do not fit one answer is read again as smaller parts:
// they hold the same stretches of the same materials, at the same places.
func TestHalveCutsAPartIntoSmallerOnesAtTheSamePlaces(t *testing.T) {
	materials := []store.MaterialText{
		material(1, "week1.pdf", pagedText(10, "A process is a program in execution with its own address space.")),
		material(2, "week2.pdf", pagedText(10, "스레드는 같은 주소 공간을 공유하는 실행 흐름이다.")),
	}
	// The end of the first material and the start of the second.
	first, second := []rune(materials[0].Text), []rune(materials[1].Text)
	part := Part{Segments: []Segment{
		{Material: materials[0].Material, From: 1000, To: len(first), Text: string(first[1000:])},
		{Material: materials[1].Material, From: 0, To: 3000, Text: string(second[:3000])},
	}}
	part.Tokens = estimate(first[1000:]) + estimate(second[:3000])
	halves := halve(part)
	if len(halves) < 2 {
		t.Fatalf("halve gave %d parts", len(halves))
	}
	next := map[int64]int{1: part.Segments[0].From, 2: 0}
	texts := map[int64]string{}
	for i, h := range halves {
		if h.Tokens > part.Tokens/2+len(h.Segments) {
			t.Errorf("half %d holds %d of %d tokens", i, h.Tokens, part.Tokens)
		}
		for _, s := range h.Segments {
			m := materials[s.Material.ID-1]
			if s.From != next[s.Material.ID] || string([]rune(m.Text)[s.From:s.To]) != s.Text {
				t.Fatalf("half %d: material %d at %d to %d, expected from %d", i, s.Material.ID, s.From, s.To, next[s.Material.ID])
			}
			next[s.Material.ID] = s.To
			texts[s.Material.ID] += s.Text
		}
	}
	for _, s := range part.Segments {
		if texts[s.Material.ID] != s.Text || next[s.Material.ID] != s.To {
			t.Errorf("material %d: the halves end at %d, the part at %d", s.Material.ID, next[s.Material.ID], s.To)
		}
	}
}

func TestPlanCutsAtPageBoundariesWhenItCan(t *testing.T) {
	parts := Plan([]store.MaterialText{material(1, "week1.pdf", pagedText(40, "A process is a program in execution with its own address space."))}, 3000)
	if len(parts) < 3 {
		t.Fatalf("expected several parts, got %d", len(parts))
	}
	for i, part := range parts[1:] {
		if text := part.Segments[0].Text; !strings.HasPrefix(text, "--- page ") {
			t.Errorf("part %d starts mid-page: %q", i+2, text[:40])
		}
	}
}

func TestPartLabelSaysWhichStretchOfAMaterialItCovers(t *testing.T) {
	parts := Plan([]store.MaterialText{material(1, "week1.pdf", strings.Repeat("word ", 2000))}, 1500)
	if len(parts) < 2 {
		t.Fatalf("expected a split, got %d parts", len(parts))
	}
	first, second := parts[0].Segments[0], parts[1].Segments[0]
	if want := fmt.Sprintf("week1.pdf (characters 1 to %d of 10000)", first.To); parts[0].Label() != want {
		t.Errorf("label %q, want %q", parts[0].Label(), want)
	}
	if second.From != first.To {
		t.Errorf("second part starts at %d, first ended at %d", second.From, first.To)
	}
}

func TestPartBudgetLeavesRoomInSmallWindowsAndCapsLargeOnes(t *testing.T) {
	if got := partBudget(1_000_000, 32_000); got != partTokens {
		t.Errorf("1M window: %d, want the cap %d", got, partTokens)
	}
	if got := partBudget(128_000, 32_000); got != 44_000 {
		t.Errorf("128k window: %d, want 44000", got)
	}
}

func tool(t *testing.T, tools []agent.Tool, name string) agent.Tool {
	t.Helper()
	for _, tool := range tools {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("no tool %s", name)
	return agent.Tool{}
}

// The tools of a run hold that run's text and nothing else. A model that asks
// for any other ID, whoever it belongs to, gets an error and no text.
func TestJobToolsReadOnlyTheJobsOwnMaterials(t *testing.T) {
	parts := Plan([]store.MaterialText{material(7, "week1.pdf", "process and thread"), material(9, "week2.pdf", "deadlock and starvation")}, 1000)
	tools := partTools(parts[0], 0, 1)
	if len(tools) != 2 {
		t.Fatalf("a job gets %d tools, want exactly list and read", len(tools))
	}
	ctx := context.Background()

	listing, err := tool(t, tools, toolList).Run(ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"part":1,"parts":1,"materials":[{"id":7,"name":"week1.pdf","type":"text","characters":18,"covers":"the whole material"},{"id":9,"name":"week2.pdf","type":"text","characters":23,"covers":"the whole material"}]}`
	if listing != want {
		t.Fatalf("listing:\n%s\nwant:\n%s", listing, want)
	}

	read := tool(t, tools, toolRead)
	text, err := read.Run(ctx, json.RawMessage(`{"ids":[9,7,9]}`))
	if err != nil {
		t.Fatal(err)
	}
	want = "=== material 9: week2.pdf ===\ndeadlock and starvation\n=== end of material 9 ===\n\n=== material 7: week1.pdf ===\nprocess and thread\n=== end of material 7 ===\n\n"
	if text != want {
		t.Fatalf("read:\n%q\nwant:\n%q", text, want)
	}
	for _, input := range []string{`{"ids":[8]}`, `{"ids":[7,1]}`, `{"ids":[-1]}`, `{"ids":[]}`} {
		if out, err := read.Run(ctx, json.RawMessage(input)); err == nil || out != "" {
			t.Errorf("%s: got text %q, err %v", input, out, err)
		}
	}
	// What the model may send is declared, and the loop checks it before Run.
	for _, input := range []string{`{"ids":["7"]}`, `{"ids":[7],"path":"/etc/passwd"}`, `{"id":7}`} {
		if err := read.Input.Validate(json.RawMessage(input)); err == nil {
			t.Errorf("input %s passes the tool's schema", input)
		}
	}
}

func TestSplitMaterialIsReadOnlyInItsOwnStretch(t *testing.T) {
	text := strings.Repeat("alpha beta gamma delta\n", 400)
	parts := Plan([]store.MaterialText{material(7, "week1.txt", text)}, 1200)
	if len(parts) < 3 {
		t.Fatalf("expected at least 3 parts, got %d", len(parts))
	}
	var all strings.Builder
	for i, part := range parts {
		out, err := tool(t, partTools(part, i, len(parts)), toolRead).Run(context.Background(), json.RawMessage(`{"ids":[7]}`))
		if err != nil {
			t.Fatal(err)
		}
		s := part.Segments[0]
		header := fmt.Sprintf("=== material 7: week1.txt (characters %d to %d of %d) ===\n", s.From+1, s.To, s.Material.Chars)
		if !strings.HasPrefix(out, header) {
			t.Fatalf("part %d header: %q", i+1, out[:80])
		}
		all.WriteString(strings.TrimSuffix(strings.TrimPrefix(out, header), "\n=== end of material 7 ===\n\n"))
	}
	if all.String() != text {
		t.Fatalf("the parts read through the tool do not add up to the material")
	}
}

func TestKindsUseOnlyTheTwoMaterialTools(t *testing.T) {
	for name, kind := range Kinds {
		if strings.Join(kind.Tools, ",") != toolList+","+toolRead {
			t.Errorf("kind %s lists tools %v", name, kind.Tools)
		}
	}
}
