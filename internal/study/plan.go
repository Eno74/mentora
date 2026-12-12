package study

import (
	"fmt"
	"strings"

	"harness/internal/study/store"
)

// A job's materials can be longer than the model's context window. They are
// then split into parts that each fit, every part is read by a run of its own,
// and the results are merged. Nothing is cut off: the parts together cover
// every character exactly once, in order.

// partTokens caps a part even when the model's window would take more: the
// notes of one run are limited in length, so a smaller part keeps more detail,
// and one model call over a very long input is slow and expensive to repeat.
const partTokens = 100_000

// outputShare: a run is planned to write at most 1/outputShare of what the
// model may write in one answer. The rest is room for thinking, which counts
// toward the same limit, and for estimates that fall short.
const outputShare = 4

// overheadTokens is set aside in the window for instructions, tool definitions
// and the model's own turns.
const overheadTokens = 8_000

// partBudget is the estimated size of material one run may read, for a model
// with the given context window and output limit. Half of what the window
// leaves is used: the size is an estimate (llm.EstimateTokens), and the real
// count may be well above it.
func partBudget(window, maxOutput int) int {
	return min((window-maxOutput-overheadTokens)/2, partTokens)
}

// Segment is a stretch of one material: characters From up to To of its text.
type Segment struct {
	Material store.Material
	From, To int
	Text     string
}

// Whole reports whether the segment is the material's entire text.
func (s Segment) Whole() bool { return s.From == 0 && s.To == s.Material.Chars }

// Part is what one run reads.
type Part struct {
	Segments []Segment
	Tokens   int // estimated
}

// Label names the part for the merge step.
func (p Part) Label() string {
	names := make([]string, len(p.Segments))
	for i, s := range p.Segments {
		names[i] = s.Material.Name
		if !s.Whole() {
			names[i] += fmt.Sprintf(" (characters %d to %d of %d)", s.From+1, s.To, s.Material.Chars)
		}
	}
	return strings.Join(names, ", ")
}

// Plan splits the materials, in order, into parts of at most budget estimated
// tokens. A material that does not fit is cut at a page marker, a paragraph, a
// line or a word, whichever is closest to the limit.
func Plan(materials []store.MaterialText, budget int) []Part {
	var parts []Part
	var current Part
	flush := func() {
		if len(current.Segments) > 0 {
			parts = append(parts, current)
			current = Part{}
		}
	}
	for _, m := range materials {
		runes := []rune(m.Text)
		for pos := 0; pos < len(runes); {
			room := budget - current.Tokens
			end, tokens := fit(runes, pos, room)
			if end < len(runes) {
				// The rest does not fit. Start a fresh part rather than leave a
				// sliver at the end of a nearly full one.
				if len(current.Segments) > 0 && room < budget/4 {
					flush()
					continue
				}
				end = max(naturalCut(runes, pos, end), pos+1)
				tokens = estimate(runes[pos:end])
			}
			current.Segments = append(current.Segments, Segment{Material: m.Material, From: pos, To: end, Text: string(runes[pos:end])})
			current.Tokens += tokens
			pos = end
			if pos < len(runes) {
				flush()
			}
		}
	}
	flush()
	return parts
}

// halve cuts a part into smaller parts of about half its size, in order, at
// the same places Plan cuts at. A part too small to cut comes back alone.
func halve(p Part) []Part {
	texts := make([]store.MaterialText, len(p.Segments))
	for i, s := range p.Segments {
		texts[i] = store.MaterialText{Material: s.Material, Text: s.Text}
	}
	parts := Plan(texts, max(p.Tokens/2, 1))
	// Plan counts from the start of each segment's text; a part holds at most
	// one stretch of each material, so the material says where that is.
	from := make(map[int64]int, len(p.Segments))
	for _, s := range p.Segments {
		from[s.Material.ID] = s.From
	}
	for _, part := range parts {
		for i := range part.Segments {
			s := &part.Segments[i]
			s.From += from[s.Material.ID]
			s.To += from[s.Material.ID]
		}
	}
	return parts
}

// Token estimates count in fifths: an ASCII character is 2, any other 5. This
// is llm.EstimateTokens without rounding at every step.
func weight(r rune) int {
	if r < 0x80 {
		return 2
	}
	return 5
}

func estimate(runes []rune) int {
	units := 0
	for _, r := range runes {
		units += weight(r)
	}
	return (units + 4) / 5
}

// fit returns the furthest end such that runes[pos:end] is at most room
// tokens, and the tokens of that stretch.
func fit(runes []rune, pos, room int) (end, tokens int) {
	units := 0
	for end = pos; end < len(runes); end++ {
		if w := weight(runes[end]); (units+w+4)/5 > room {
			break
		} else {
			units += w
		}
	}
	return end, (units + 4) / 5
}

const pageMarker = "--- page "

// naturalCut moves a cut at end back to the nearest good place in the last
// seventh of runes[pos:end]: before a page marker, else after a blank line,
// else after a line, else after a space. Without any, the cut stays at end.
func naturalCut(runes []rune, pos, end int) int {
	from := max(pos+1, end-(end-pos)/7)
	page, paragraph, line, word := -1, -1, -1, -1
	marker := []rune(pageMarker)
	for i := from; i <= end && i < len(runes); i++ {
		switch {
		case runes[i-1] == '\n' && hasPrefix(runes[i:], marker):
			page = i
		case runes[i-1] == '\n' && i >= 2 && runes[i-2] == '\n':
			paragraph = i
		case runes[i-1] == '\n':
			line = i
		case runes[i-1] == ' ':
			word = i
		}
	}
	for _, cut := range []int{page, paragraph, line, word} {
		if cut > 0 {
			return cut
		}
	}
	return end
}

func hasPrefix(runes, prefix []rune) bool {
	if len(runes) < len(prefix) {
		return false
	}
	for i, r := range prefix {
		if runes[i] != r {
			return false
		}
	}
	return true
}
