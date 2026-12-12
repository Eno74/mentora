// Package pagesplit works out which pages of a lecture PDF each week of a
// course went through, when one file serves several weeks and the class does
// not keep to the syllabus. It is plain arithmetic on clues the caller
// gathers: the pages the class transcript of a week was placed on, the first
// page that matches a title the LMS lists in a week, a model's word, the
// first page that matches the topic of a week. No model is called here.
package pagesplit

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// What a week's pages were worked out from, strongest first.
const (
	User       = "user"       // the student set them by hand
	Transcript = "transcript" // the pages the week's class transcript was placed on
	LMS        = "lms"        // a title the LMS lists in the week
	Model      = "model"      // a model compared the topics with the pages
	Topic      = "topic"      // estimate: the words of the week's topic
	Even       = "even"       // estimate: the pages shared out evenly
)

// EvenReason is the reason of a week whose pages were shared out evenly.
const EvenReason = "추정: 남은 쪽을 고르게 나눔"

func rank(basis string) int {
	switch basis {
	case User:
		return 0
	case Transcript:
		return 1
	case LMS:
		return 2
	case Model:
		return 3
	case Topic:
		return 4
	}
	return 5
}

// Clue says where a week is in a material. A clue with To set says the week
// went through pages From to To (a transcript, the student); one without says
// only that the week starts at page From.
type Clue struct {
	Week     int
	Basis    string
	From, To int
	Reason   string
}

// Range is the pages a week went through.
type Range struct {
	Week     int
	From, To int
	Basis    string
	Reason   string
}

// Split shares pages 1 to pages of a material out over weeks (in order) by
// the clues. Each week gets the stretch from its start to the page before
// the next week's start; a week whose transcript went further keeps those
// pages too, so two weeks may share pages. The first week starts at page 1.
// The strongest clue of a week counts; a weaker one that would put the weeks
// out of page order is dropped. Weeks without a clue share the pages between
// their neighbours evenly; a week left with no page at all (an exam week the
// pages ran out before) gets no range. A clue of the student's is kept
// exactly.
func Split(pages int, weeks []int, clues []Clue) []Range {
	n := len(weeks)
	if pages < 1 || n == 0 {
		return nil
	}
	at := make(map[int]int, n)
	for i, w := range weeks {
		at[w] = i
	}
	best := make([]*Clue, n)
	for _, c := range clues {
		i, ok := at[c.Week]
		if !ok || c.From < 1 || c.From > pages {
			continue
		}
		if c.To != 0 {
			c.To = min(max(c.To, c.From), pages)
		}
		if b := best[i]; b == nil || rank(c.Basis) < rank(b.Basis) || (rank(c.Basis) == rank(b.Basis) && c.From < b.From) {
			best[i] = &c
		}
	}
	start := make([]int, n) // 0: not known
	hi := make([]int, n)    // the last page a span clue names
	order := make([]int, 0, n)
	for i := range n {
		if best[i] != nil {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return rank(best[a].Basis) - rank(best[b].Basis) })
	for _, i := range order {
		c := best[i]
		if c.Basis != User && !fits(start, hi, i, c) {
			best[i] = nil
			continue
		}
		start[i], hi[i] = c.From, c.To
	}
	if best[0] == nil || best[0].Basis != User {
		start[0] = 1
	}
	filled := make([]bool, n)
	for a := 0; a < n; {
		b := a + 1
		for b < n && start[b] == 0 {
			b++
		}
		// Weeks a+1 to b-1 have no start: they share what lies between a
		// and b, and with a too when all a has is where it starts.
		first, lo := a+1, hi[a]+1
		if hi[a] == 0 {
			first, lo = a, start[a]
		}
		top := pages
		if b < n {
			top = start[b] - 1
		}
		count, room := b-first, top-lo+1
		for j := range count {
			i := first + j
			if i == a {
				continue
			}
			filled[i] = true
			if room > 0 {
				start[i] = lo + j*room/count
			}
		}
		a = b
	}
	// The week after one the student set goes on right after it: the pages
	// between are not left to no week.
	for i := range n {
		if best[i] == nil || best[i].Basis != User || hi[i] >= pages {
			continue
		}
		for j := i + 1; j < n; j++ {
			if start[j] == 0 {
				continue
			}
			if (best[j] == nil || best[j].Basis != User) && start[j] > hi[i]+1 {
				start[j] = hi[i] + 1
			}
			break
		}
	}
	out := make([]Range, 0, n)
	for i := range n {
		if start[i] == 0 {
			continue
		}
		end := pages
		for j := i + 1; j < n; j++ {
			if start[j] > 0 {
				end = start[j] - 1
				break
			}
		}
		r := Range{Week: weeks[i], From: start[i], Basis: Even, Reason: EvenReason}
		switch c := best[i]; {
		case c != nil && c.Basis == User:
			r.To, r.Basis, r.Reason = c.To, User, c.Reason
		case c != nil && !filled[i]:
			r.To, r.Basis, r.Reason = max(end, start[i], hi[i]), c.Basis, c.Reason
		default:
			r.To = max(end, start[i])
		}
		r.To = min(r.To, pages)
		if r.To < r.From {
			r.To = r.From
		}
		out = append(out, r)
	}
	return out
}

// fits says whether week i may start where clue c says, given the starts
// known and the last pages of the spans known: in page order, and a week
// known only by where it starts not inside the span of a week before it.
func fits(start, hi []int, i int, c *Clue) bool {
	for j, s := range start {
		if s == 0 || j == i {
			continue
		}
		if (j < i && (s > c.From || (c.To == 0 && hi[j] > c.From))) || (j > i && s < c.From) {
			return false
		}
	}
	return true
}

// Span is the stretch of a material a class went through, from the pages its
// transcript's paragraphs were placed on: the lowest to the highest, without
// a tenth of the paragraphs at each end once there are ten or more (a look
// back at last week's pages, a look ahead at next week's).
func Span(pages []int) (from, to int) {
	if len(pages) == 0 {
		return 0, 0
	}
	sorted := slices.Clone(pages)
	slices.Sort(sorted)
	cut := 0
	if len(sorted) >= 10 {
		cut = len(sorted) / 10
	}
	return sorted[cut], sorted[len(sorted)-1-cut]
}

// Title is a text a week is known by: its topic in the week table, or the
// title of something the LMS lists in it.
type Title struct {
	Week   int
	Text   string
	Basis  string // LMS or Topic
	Reason string
}

var wordRe = regexp.MustCompile(`[\p{L}\p{N}]+`)

var stopWords = map[string]bool{
	"주차": true, "강의": true, "수업": true, "영상": true, "동영상": true, "자료": true, "강의자료": true, "강의노트": true,
	"week": true, "lecture": true, "chapter": true, "part": true, "the": true, "and": true, "for": true, "with": true,
	"from": true, "of": true, "to": true, "in": true, "on": true, "an": true,
}

// particles are endings a Korean word takes that a page may not repeat.
var particles = []string{"에서", "으로", "와", "과", "의", "및", "을", "를", "은", "는", "이", "가", "에", "로", "도"}

// term is a word of a title worth looking for in a page, lower case. A
// word that ends with a particle is looked for without it. A word of two
// syllables whose second may be a particle ("힙과", but also "정의") is
// looked for whole, and without the particle in a heading only: "힙" alone
// says little further down a page.
type term struct{ word, head string }

func (t term) heads(head string) bool {
	return strings.Contains(head, t.word) || (t.head != "" && strings.Contains(head, t.head))
}

func terms(text string) []term {
	var out []term
	for _, w := range wordRe.FindAllString(strings.ToLower(text), -1) {
		t := term{word: w}
		for _, p := range particles {
			if !strings.HasSuffix(w, p) {
				continue
			}
			switch n, np := utf8.RuneCountInString(w), utf8.RuneCountInString(p); {
			case n > np+1:
				t.word = strings.TrimSuffix(w, p)
			case n == np+1:
				t.head = strings.TrimSuffix(w, p)
			}
			break
		}
		if utf8.RuneCountInString(t.word) < 2 || stopWords[t.word] || strings.Trim(t.word, "0123456789") == "" ||
			slices.ContainsFunc(out, func(o term) bool { return o.word == t.word }) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// headLines is how many lines at the top of a page are read as its heading:
// the title of a slide.
const headLines = 1

type page struct{ head, body string }

func readPages(texts []string) []page {
	out := make([]page, len(texts))
	for i, t := range texts {
		lines := 0
		var head strings.Builder
		rest := strings.ToLower(t)
		for lines < headLines && rest != "" {
			line, after, _ := strings.Cut(rest, "\n")
			rest = after
			if strings.TrimSpace(line) == "" {
				continue
			}
			head.WriteString(line)
			head.WriteByte('\n')
			lines++
		}
		out[i] = page{head: head.String(), body: strings.ToLower(t)}
	}
	return out
}

// score is how well page p matches the terms, 0 to 1: a term in the
// heading counts twice what one further down does. A title of one word
// matches only in a heading.
func (p page) score(ts []term) float64 {
	got := 0
	for _, t := range ts {
		switch {
		case t.heads(p.head):
			got += 2
		case strings.Contains(p.body, t.word):
			got++
		}
	}
	s := float64(got) / float64(2*len(ts))
	if len(ts) == 1 && s < 1 {
		return 0
	}
	return s
}

// titled says whether the heading of page p holds one of the terms.
func (p page) titled(ts []term) bool {
	return slices.ContainsFunc(ts, func(t term) bool { return t.heads(p.head) })
}

// matchShare is the least share of a title's words a page must hold.
const matchShare = 0.5

// tocTitles: a page that matches this many weeks' titles is a table of
// contents or a summary, not where any of them starts.
const tocTitles = 3

// Anchors finds where the weeks of the titles start in a material, from the
// text of its pages: the page that matches a title best, the first of those
// that match it equally. A week with several titles starts at the earliest
// page one of them points at (Split keeps the earliest of equal clues).
func Anchors(pageTexts []string, titles []Title) []Clue {
	pages := readPages(pageTexts)
	termsOf := make([][]term, len(titles))
	weeksAt := make([]map[int]bool, len(pages))
	for i, t := range titles {
		termsOf[i] = terms(t.Text)
		if len(termsOf[i]) == 0 {
			continue
		}
		for j, p := range pages {
			if p.score(termsOf[i]) >= matchShare {
				if weeksAt[j] == nil {
					weeksAt[j] = map[int]bool{}
				}
				weeksAt[j][t.Week] = true
			}
		}
	}
	var out []Clue
	for i, t := range titles {
		if len(termsOf[i]) == 0 {
			continue
		}
		best, at := 0.0, 0
		for j, p := range pages {
			if len(weeksAt[j]) >= tocTitles {
				continue
			}
			if s := p.score(termsOf[i]); s >= matchShare && s > best {
				best, at = s, j+1
			}
		}
		// The slides that lead up to it under titles with the title's words
		// ("트리", "이진 트리" before "이진 탐색 트리") are the week's too.
		for at > 1 && len(weeksAt[at-2]) < tocTitles && pages[at-2].titled(termsOf[i]) {
			at--
		}
		if at > 0 {
			out = append(out, Clue{Week: t.Week, Basis: t.Basis, From: at, Reason: t.Reason})
		}
	}
	return out
}
