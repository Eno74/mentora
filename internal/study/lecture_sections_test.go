package study

import (
	"encoding/json"
	"strings"
	"testing"

	"harness/internal/extract"
	"harness/internal/llm"
)

func TestPlanSectionsKeepsSectionsWhole(t *testing.T) {
	pages := make([]extract.LecturePage, 10)
	for i := range pages {
		pages[i].Text = strings.Repeat("word ", 200)
	}
	sections := []noteSection{{1, 3, "a"}, {4, 7, "b"}, {8, 10, "c"}}
	parts := planSections(pages, sections, 1, 1_000_000, 1_000_000, false)
	if len(parts) != 1 || parts[0] != (notePart{1, 10}) {
		t.Fatalf("parts = %v, want one part of pages 1 to 10", parts)
	}
	// A resumed note starts inside a section: the rest of it, then whole sections.
	parts = planSections(pages, sections, 5, 1_000_000, 1_000_000, false)
	if len(parts) != 1 || parts[0] != (notePart{5, 10}) {
		t.Fatalf("resumed parts = %v, want pages 5 to 10", parts)
	}
	// A bound that holds one section at a time cuts between sections, never inside one.
	budget := 4*llm.EstimateTokens(pages[0].Text) + 4*20
	parts = planSections(pages, sections, 1, budget, 1_000_000, false)
	for _, p := range parts {
		for _, s := range sections {
			if p.from > s.From && p.from <= s.To {
				t.Fatalf("part %v starts inside section %v (parts %v)", p, s, parts)
			}
		}
	}
	if parts[0].from != 1 || parts[len(parts)-1].to != 10 {
		t.Fatalf("parts %v do not cover pages 1 to 10", parts)
	}
}

func TestCheckSectionNoteChips(t *testing.T) {
	note := func(md string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"title": "t", "blocks": []map[string]any{{"from": 3, "to": 5, "markdown": md}}})
		return raw
	}
	if err := checkSectionNote(note("정의 [p.3], 예 [p.4–5], 둘 [p.3, p.5]"), 3, 5); err != nil {
		t.Fatalf("chips inside the part: %v", err)
	}
	for _, md := range []string{"밖 [p.6]", "구간 [p.4–7]", "여럿 [p.3, p.2]"} {
		if err := checkSectionNote(note(md), 3, 5); err == nil {
			t.Fatalf("%q: a chip outside pages 3 to 5 was accepted", md)
		}
	}
}

func TestCheckOutlineCoversEveryPageOnce(t *testing.T) {
	plan := func(sections ...noteSection) json.RawMessage {
		raw, _ := json.Marshal(outlineResult{Title: "t", Overview: "o [p.1]", Closing: "c [p.4]", Sections: sections})
		return raw
	}
	if err := checkOutline(plan(noteSection{1, 2, "a"}, noteSection{3, 4, "b"}), 4); err != nil {
		t.Fatalf("a plan of every page: %v", err)
	}
	for name, raw := range map[string]json.RawMessage{
		"gap":     plan(noteSection{1, 2, "a"}, noteSection{4, 4, "b"}),
		"overlap": plan(noteSection{1, 3, "a"}, noteSection{3, 4, "b"}),
		"short":   plan(noteSection{1, 3, "a"}),
	} {
		if err := checkOutline(raw, 4); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
