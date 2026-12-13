// Package search finds the pages of a course's texts that a question is
// about, with the full-text index (FTS5) of the study database: no model and
// no service outside the server.
//
// The texts are Korean and English mixed, which none of SQLite's tokenizers
// handles alone. unicode61 keeps a Korean word with its particle as one token
// ("스택에서"), so a question about "스택" finds it only by prefix and never a
// word inside a compound ("자료구조" for "구조"). trigram finds words inside
// others but nothing shorter than three characters, and many Korean nouns
// have two (스택, 정렬, 함수, 행렬). So the server cuts the text before SQLite
// sees it: a run of Hangul, Han or kana becomes its overlapping pairs of
// characters (bigrams, as search engines do for CJK), everything else stays a
// word. The index's unicode61 tokenizer then only splits on the spaces, and
// porter folds English endings (pointers → pointer).
package search

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"harness/internal/llm"
)

// maxToken drops longer runs of letters, which are not words (encoded data,
// long identifiers).
const maxToken = 40

func cjk(r rune) bool {
	return unicode.Is(unicode.Hangul, r) || unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r)
}

// each hands the tokens of text to yield in order: a run of Hangul, Han or
// kana as its pairs of characters (a single character alone), another run of
// letters and digits as one lower-case word.
func each(text string, yield func(token string, single bool)) {
	var run []rune
	inCJK := false
	flush := func() {
		switch {
		case len(run) == 0:
		case inCJK && len(run) == 1:
			yield(string(run), true)
		case inCJK:
			for i := 0; i+1 < len(run); i++ {
				yield(string(run[i:i+2]), false)
			}
		case len(run) <= maxToken:
			yield(strings.ToLower(string(run)), false)
		}
		run = run[:0]
	}
	for _, r := range text {
		switch {
		case cjk(r):
			if !inCJK {
				flush()
				inCJK = true
			}
			run = append(run, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if inCJK {
				flush()
				inCJK = false
			}
			run = append(run, r)
		default:
			flush()
		}
	}
	flush()
}

// Tokens is text as the index stores it: its tokens, separated by spaces.
func Tokens(text string) string {
	var b strings.Builder
	b.Grow(len(text) * 2)
	each(text, func(token string, _ bool) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(token)
	})
	return b.String()
}

// filler are tokens of how a question is asked, not of what it is about.
var filler = map[string]bool{}

func init() {
	for _, t := range strings.Fields(`
		a an the is are was were be been to of in on at for and or not it its this that these those what why how which who when where
		do does did can could would should will me my i you your we please explain tell show about with from by as than so if
		설명 명해 해줘 해주 주세 세요 알려 려줘 려주 정리 리해 뭐야 뭔가 뭐지 무엇 엇인 엇이 인가 인지 가요 어떻 떻게 이거 이게 이건
		그거 그게 그건 저거 거야 거예 예요 무슨 뜻이 이야 는지 해서 대해 에서 으로 하는 하고 이다 니다 습니 합니 나요 까요 을까
		할까 쉽게 예시 함께 만한 부분 내용 관련 자세 세히 알고 고싶 싶어 궁금 금해 왜요 쪽에 쪽을 쪽의 쪽은 쪽이 쪽부 지금
		여기 줘요 줄래 해봐 보여 여줘 같이 같은 있는 없는 있어 있나 되는 된다 한다 하면 해야 에게 에는 에도 까지 부터 처럼
		보다 이랑 랑은 그럼 그러 러면 그리 리고 그래 래서 다시 한번 번더 좀더 나올 올만 하나 인데 는데 은데
		왜 뭐 좀 이 그 저 것 수 쪽 줘 를 을 은 는 가 의 에 도 와 과 로 다 요 해 거 게 걸 건 등 및 더 또 잘 꼭 한 할 된 될 때`) {
		filler[t] = true
	}
}

// maxTerms bounds the words a search looks for.
const maxTerms = 32

// Term is a word a search looks for. Prefix is set for a single Hangul, Han
// or kana character, which the index stores alone only where it stood
// alone: as a prefix it also finds it with a particle after it (큐 → 큐가).
type Term struct {
	Text   string
	Prefix bool
}

// Terms are the words of text worth searching for, each once, in the order
// they first come: not the words of how a question is asked ("설명해 줘",
// "what is"), not short numbers (page numbers). At most limit, and at most
// maxTerms.
func Terms(text string, limit int) []Term {
	limit = min(limit, maxTerms)
	var out []Term
	seen := map[string]bool{}
	each(text, func(token string, single bool) {
		if len(out) >= limit || seen[token] || filler[token] || shortNumber(token) || (!single && utf8.RuneCountInString(token) == 1) {
			return
		}
		seen[token] = true
		out = append(out, Term{Text: token, Prefix: single})
	})
	return out
}

func shortNumber(token string) bool {
	_, err := strconv.Atoi(token)
	return err == nil && len(token) < 3
}

// Match is the FTS5 query that finds text with any of terms. Every term is
// quoted: it is letters and digits only, so nothing in it is query syntax.
func Match(terms []Term) string {
	parts := make([]string, len(terms))
	for i, t := range terms {
		parts[i] = `"` + t.Text + `"`
		if t.Prefix {
			parts[i] += "*"
		}
	}
	return strings.Join(parts, " OR ")
}

// matches reports whether token is term or, for a prefix term, starts with it.
func (t Term) matches(token string) bool {
	if t.Prefix {
		return strings.HasPrefix(token, t.Text)
	}
	return token == t.Text
}

// hits counts the distinct terms text has. English words are compared as
// written, so this undercounts where only porter's stemming matched.
func hits(text string, terms []Term) int {
	found := make([]bool, len(terms))
	n := 0
	each(text, func(token string, _ bool) {
		for i, t := range terms {
			if !found[i] && t.matches(token) {
				found[i] = true
				n++
			}
		}
	})
	return n
}

// Covers counts the distinct terms text has.
func Covers(text string, terms []Term) int { return hits(text, terms) }

// Excerpt is text cut to at most budget tokens (llm.EstimateTokens) around
// where terms are thickest: the run of whole lines with the most terms, or,
// when one line is longer than budget, the part of it from its first term.
// A cut is marked with "…".
func Excerpt(text string, terms []Term, budget int) string {
	text = strings.TrimSpace(text)
	if llm.EstimateTokens(text) <= budget {
		return text
	}
	budget -= 4 // the marks of the cuts
	lines := strings.Split(text, "\n")
	score := make([]int, len(lines))
	cost := make([]int, len(lines))
	for i, l := range lines {
		score[i] = hits(l, terms)
		cost[i] = llm.EstimateTokens(l) + 1
	}
	// The window of lines [from, to) with the highest score that fits.
	from, to, best := 0, 0, -1
	start, used, got := 0, 0, 0
	for end := range lines {
		used += cost[end]
		got += score[end]
		for used > budget && start <= end {
			used -= cost[start]
			got -= score[start]
			start++
		}
		if start <= end && got > best {
			from, to, best = start, end+1, got
		}
	}
	// A line longer than budget with more terms than any window that fits
	// (or every line longer than budget): a cut of that line.
	top := 0
	for i := range lines {
		if score[i] > score[top] {
			top = i
		}
	}
	if best < 0 || (cost[top] > budget && score[top] > best) {
		return cutLine(lines[top], terms, budget)
	}
	out := strings.Join(lines[from:to], "\n")
	if from > 0 {
		out = "…\n" + out
	}
	if to < len(lines) {
		out += "\n…"
	}
	return out
}

// cutLine is about budget tokens of line, from a little before its first term.
func cutLine(line string, terms []Term, budget int) string {
	lower := strings.ToLower(line)
	first := -1
	for _, t := range terms {
		if i := strings.Index(lower, t.Text); i >= 0 && (first < 0 || i < first) {
			first = i
		}
	}
	runes := []rune(line)
	// Lower case keeps the characters of Hangul and ASCII where they were.
	at := 0
	if first > 0 {
		at = max(0, min(utf8.RuneCountInString(lower[:first]), len(runes))-40)
	}
	// Counted as llm.EstimateTokens counts, a character at a time.
	end, ascii, other := at, 0, 0
	for end < len(runes) {
		a, o := ascii, other
		if runes[end] < 0x80 {
			a++
		} else {
			o++
		}
		if (a*2+4)/5+o > budget {
			break
		}
		ascii, other = a, o
		end++
	}
	out := string(runes[at:end])
	if at > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	return out
}

// Page is one page of a material's text.
type Page struct {
	N    int
	Text string
}

var pageMarker = regexp.MustCompile(`(?m)^--- page (\d+) ---$`)

// Pages splits a material's text at its "--- page N ---" lines, which text
// extraction puts before each page. A text without them (a text file) has no
// pages: nil.
func Pages(text string) []Page {
	marks := pageMarker.FindAllStringSubmatchIndex(text, -1)
	if len(marks) == 0 {
		return nil
	}
	out := make([]Page, 0, len(marks))
	for i, mk := range marks {
		n, _ := strconv.Atoi(text[mk[2]:mk[3]])
		end := len(text)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		out = append(out, Page{N: n, Text: strings.TrimSpace(text[mk[1]:end])})
	}
	return out
}

// Chunks cuts a text without pages into pieces of about size characters,
// between paragraphs where it can, else between lines, else anywhere.
func Chunks(text string, size int) []string {
	var out []string
	var b strings.Builder
	n := 0
	flush := func() {
		if s := strings.TrimSpace(b.String()); s != "" {
			out = append(out, s)
		}
		b.Reset()
		n = 0
	}
	for _, line := range strings.Split(text, "\n") {
		runes := []rune(line)
		for len(runes) > size {
			flush()
			out = append(out, string(runes[:size]))
			runes = runes[size:]
		}
		if n+len(runes) > size || (strings.TrimSpace(line) == "" && n > size/2) {
			flush()
		}
		b.WriteString(string(runes))
		b.WriteByte('\n')
		n += len(runes) + 1
	}
	flush()
	return out
}
