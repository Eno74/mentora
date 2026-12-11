package transcript

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// A class recording often starts with the roll call: the professor reads the
// names of the students and each answers. Those names are other people's
// personal data and are never stored. HideNames finds such stretches by their
// shape (Korean names one after another, most of them followed by an answer
// such as 네 or 여기요), takes them out, and masks the same names, and names
// addressed as "OOO 학생" or "OOO 씨", wherever else they come up.
//
// Without a list of the class it cannot know a name for sure: the rules are
// made to catch the roll call and a student addressed by name, at the price of
// sometimes masking a word that only looks like a name.

// Mask replaces a hidden name.
const Mask = "○○○"

// NameReport says what HideNames did, without the names.
type NameReport struct {
	Stretches int `json:"stretches"` // roll-call stretches taken out
	Names     int `json:"names"`     // distinct names found in them
	Masked    int `json:"masked"`    // names masked elsewhere in the text
}

// Common Korean family names: one syllable, and the two-syllable ones.
var (
	surnames  = runeSet("김이박최정강조윤장임한오서신권황안송류유전홍고문양손배백허남심노하곽성차주우구민나진지엄채원천방공현함변염여추도소석선설마길연위표명기반라왕금옥육인맹제모탁국어은편용예경봉사부가복태목형계피두감음빈동온호범좌팽승간상시갈단견당")
	surnames2 = map[string]bool{"남궁": true, "제갈": true, "선우": true, "독고": true, "황보": true, "사공": true, "서문": true}
	// Last syllables of words that are almost never the end of a given name:
	// particles and verb endings, so "정리를" or "이렇게" is not taken for one.
	notNameEnd = runeSet("를을에게면다요까만로의데고며냐죠해가이는도랑와과께터듯니네야래려들적것점쪽번개분때중후")
	// Words shaped like names that come up in class all the time.
	notNames = map[string]bool{"여러분": true, "선생님": true, "교수님": true, "조교님": true, "오늘은": true, "지금은": true, "이것은": true, "이건": true}
	// What a student answers when called.
	answers = map[string]bool{
		"네": true, "예": true, "넵": true, "넷": true, "옙": true, "네네": true, "네에": true, "예에": true, "응": true,
		"여기요": true, "여기": true, "여기있어요": true, "여기있습니다": true, "저요": true, "왔어요": true, "왔습니다": true,
		"있어요": true, "있습니다": true, "출석": true, "출석이요": true,
	}
	// How a student is addressed: separate, or stuck to the name.
	honorifics = []string{"학생", "씨", "님"}
)

func runeSet(s string) map[rune]bool {
	m := map[rune]bool{}
	for _, r := range s {
		m[r] = true
	}
	return m
}

func hangul(r rune) bool { return r >= 0xAC00 && r <= 0xD7A3 }

// nameLike reports whether a word has the shape of a Korean full name: a
// family name and a one- or two-syllable given name, all Hangul.
func nameLike(word string) bool {
	if notNames[word] {
		return false
	}
	runes := []rune(word)
	for _, r := range runes {
		if !hangul(r) {
			return false
		}
	}
	switch len(runes) {
	case 3:
		return surnames[runes[0]] && !notNameEnd[runes[2]]
	case 4:
		return surnames2[string(runes[:2])] && !notNameEnd[runes[3]]
	}
	return false
}

// token is a word of a segment and where it is in the segment's text.
type token struct {
	seg        int
	start, end int // bytes of the segment's text
	word       string
	name       string // the name it holds, honorific taken off; "" when none
	honorific  bool   // the word is or ends with an honorific
	answer     bool
}

func tokenize(segments []Segment) []token {
	var out []token
	for i, s := range segments {
		start := -1
		flush := func(end int) {
			if start >= 0 {
				out = append(out, newToken(i, start, end, s.Text[start:end]))
				start = -1
			}
		}
		for at, r := range s.Text {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				if start < 0 {
					start = at
				}
				continue
			}
			flush(at)
		}
		flush(len(s.Text))
	}
	return out
}

func newToken(seg, start, end int, word string) token {
	t := token{seg: seg, start: start, end: end, word: word, answer: answers[word]}
	for _, h := range honorifics {
		if word == h {
			t.honorific = true
			return t
		}
	}
	if nameLike(word) {
		t.name = word
		return t
	}
	for _, h := range honorifics {
		if base, ok := strings.CutSuffix(word, h); ok && nameLike(base) {
			t.name, t.honorific = base, true
			return t
		}
	}
	return t
}

// Shape of a roll call.
const (
	minCalls = 3 // names answered, for a stretch to count as a roll call
	callGap  = 3 // words between one call and the next at most
	minRun   = 4 // names in a row with no answer
)

// HideNames takes the roll-call stretches out of the segments and masks the
// names they had, and names addressed with an honorific, everywhere else.
// Segments left with no words are dropped.
func HideNames(segments []Segment) ([]Segment, NameReport) {
	tokens := tokenize(segments)
	var report NameReport
	cut := make([]bool, len(tokens))
	found := map[string]bool{}
	mark := func(from, to int) {
		report.Stretches++
		for k := from; k <= to; k++ {
			cut[k] = true
			if tokens[k].name != "" {
				found[tokens[k].name] = true
			}
		}
	}

	// Calls: a name, maybe "학생", then an answer.
	type call struct{ from, to int }
	var calls []call
	for i := 0; i < len(tokens); i++ {
		if tokens[i].name == "" {
			continue
		}
		j := i + 1
		if j < len(tokens) && tokens[j].honorific && tokens[j].name == "" {
			j++
		}
		if j < len(tokens) && tokens[j].answer {
			calls = append(calls, call{i, j})
			i = j
		}
	}
	for a := 0; a < len(calls); {
		b := a
		for b+1 < len(calls) && calls[b+1].from-calls[b].to-1 <= callGap {
			b++
		}
		if b-a+1 >= minCalls {
			from, to := calls[a].from, calls[b].to
			// Students who did not answer, before the first call and after the last.
			for from > 0 && (tokens[from-1].name != "" || tokens[from-1].answer || tokens[from-1].honorific) {
				from--
			}
			for to+1 < len(tokens) && (tokens[to+1].name != "" || tokens[to+1].answer || tokens[to+1].honorific) {
				to++
			}
			mark(from, to)
		}
		a = b + 1
	}

	// Names read out one after another, nobody answering in between.
	for i := 0; i < len(tokens); {
		if cut[i] || tokens[i].name == "" {
			i++
			continue
		}
		j, names := i, 0
		for j < len(tokens) && !cut[j] && (tokens[j].name != "" || (tokens[j].honorific && j > i)) {
			if tokens[j].name != "" {
				names++
			}
			j++
		}
		if names >= minRun {
			mark(i, j-1)
		}
		i = max(j, i+1)
	}
	report.Names = len(found)

	// Everything else: the names found, and anyone addressed as "OOO 학생".
	mask := make([]bool, len(tokens))
	for i, t := range tokens {
		if cut[i] {
			continue
		}
		addressed := t.name != "" && (t.honorific || (i+1 < len(tokens) && tokens[i+1].seg == t.seg && tokens[i+1].honorific && tokens[i+1].name == ""))
		if addressed || knownName(t.word, found) {
			mask[i] = true
			report.Masked++
		}
	}

	out := make([]Segment, 0, len(segments))
	k := 0
	carry := false // a dropped line started a paragraph; the next kept one does
	for i, s := range segments {
		var b strings.Builder
		last := 0
		for ; k < len(tokens) && tokens[k].seg == i; k++ {
			t := tokens[k]
			switch {
			case cut[k]:
				b.WriteString(s.Text[last:t.start])
			case mask[k]:
				b.WriteString(s.Text[last:t.start])
				b.WriteString(Mask)
				b.WriteString(maskRest(t, found))
			default:
				b.WriteString(s.Text[last:t.end])
			}
			last = t.end
		}
		b.WriteString(s.Text[last:])
		text := tidy(b.String())
		if !hasWord(text) {
			carry = carry || s.Break
			continue
		}
		s.Text = text
		s.Break = (s.Break || carry) && len(out) > 0
		carry = false
		out = append(out, s)
	}
	return out, report
}

// knownName reports whether a word is one of the names, alone or with a
// particle or honorific after it ("김철수는", "김철수학생").
func knownName(word string, names map[string]bool) bool {
	for name := range names {
		if strings.HasPrefix(word, name) {
			return true
		}
	}
	return false
}

// maskRest is what stays of a masked word after the name: its particle or
// honorific.
func maskRest(t token, names map[string]bool) string {
	if t.name != "" {
		return strings.TrimPrefix(t.word, t.name)
	}
	for name := range names {
		if rest, ok := strings.CutPrefix(t.word, name); ok {
			return rest
		}
	}
	return ""
}

// tidy collapses the spaces and stray punctuation a cut leaves behind.
func tidy(s string) string {
	words := strings.Fields(s)
	out := words[:0]
	for _, w := range words {
		if !hasWord(w) && len(out) > 0 && !hasWord(out[len(out)-1]) {
			continue
		}
		out = append(out, w)
	}
	for len(out) > 0 && !hasWord(out[0]) {
		out = out[1:]
	}
	return strings.Join(out, " ")
}

func hasWord(s string) bool {
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
		s = s[size:]
	}
	return false
}
