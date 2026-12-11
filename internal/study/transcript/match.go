package transcript

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Kind is what a paragraph is to the slides.
type Kind string

const (
	Explain Kind = "explain" // explains what the page says
	Extra   Kind = "extra"   // says what is not in the slides
	Exam    Kind = "exam"    // says something about the exam
)

// Decided says how a paragraph's page and kind were found.
type Decided string

const (
	ByText  Decided = "text"    // its words are those of the page
	ByOrder Decided = "order"   // it comes between paragraphs placed on the same page
	ByModel Decided = "model"   // a model read it
	Pending Decided = "pending" // left for a model
)

// Placement is where Match put a paragraph.
type Placement struct {
	Page    int // the page it was said at; a guess while Pending
	Kind    Kind
	Decided Decided
	// Candidates are the pages a model may choose from for a Pending
	// paragraph: From to To.
	From, To int
}

// SplitPages cuts the stored text of a PDF material into its pages, at the
// "--- page N ---" lines text extraction puts before each page. pages is the
// material's page count; a page with no text is "".
func SplitPages(text string, pages int) []string {
	out := make([]string, pages)
	current := -1
	var b strings.Builder
	keep := func() {
		if current >= 0 && current < pages {
			out[current] = strings.TrimSpace(b.String())
		}
		b.Reset()
	}
	for line := range strings.SplitSeq(text, "\n") {
		if n, ok := pageMarker(line); ok {
			keep()
			current = n - 1
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	keep()
	return out
}

func pageMarker(line string) (int, bool) {
	rest, ok := strings.CutPrefix(line, "--- page ")
	if !ok {
		return 0, false
	}
	number, ok := strings.CutSuffix(rest, " ---")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(number)
	return n, err == nil && n >= 1
}

// examTalk is how a professor talks about the exam.
var examTalk = regexp.MustCompile(`시험|중간고사|기말고사|출제|기출|퀴즈|외워|외우세요|외울|암기|(?i:\bexams?\b|\bquiz|\bmidterms?\b)`)

// ExamTalk reports whether a paragraph talks about the exam.
func ExamTalk(text string) bool { return examTalk.MatchString(text) }

// Thresholds of the text comparison (cosine of tf-idf vectors, 0 to 1).
const (
	strongScore   = 0.15 // a paragraph this close to a page is about it
	strongSupport = 3    // with at least this many distinct shared terms
	offScore      = 0.05 // a paragraph below this for every page is not in the slides
	// The path through the pages: staying costs nothing, moving on a page
	// costs forward, each page skipped skip more; going back costs back.
	forwardCost = 0.05
	skipCost    = 0.02
	backCost    = 0.15
	// Candidate pages a model chooses from, at most.
	maxCandidates = 8
)

// Match places paragraphs, in the order they were said, on the pages of the
// slides. A paragraph whose words are those of a page goes to that page; the
// rest follow the order of the lecture (slides go forward and rarely back).
// What the text and the order settle is decided here; the rest is Pending,
// with the pages a model should choose from.
func Match(pages []string, paragraphs []Paragraph) []Placement {
	out := make([]Placement, len(paragraphs))
	if len(paragraphs) == 0 {
		return out
	}
	if len(pages) == 0 {
		for i := range out {
			out[i] = Placement{Page: 1, Kind: Extra, Decided: Pending, From: 1, To: 1}
		}
		return out
	}
	idx := newIndex(pages)
	scores := make([][]float64, len(paragraphs))
	support := make([][]int, len(paragraphs))
	for i, p := range paragraphs {
		scores[i], support[i] = idx.score(p.Text)
	}
	path := bestPath(scores)

	strong := make([]bool, len(paragraphs))
	for i, page := range path {
		best := 0.0
		for _, s := range scores[i] {
			best = max(best, s)
		}
		strong[i] = scores[i][page] >= strongScore && support[i][page] >= strongSupport && scores[i][page] >= 0.8*best
	}
	for i, page := range path {
		p := &out[i]
		p.Page = page + 1
		exam := ExamTalk(paragraphs[i].Text)
		if strong[i] {
			p.Decided, p.Kind = ByText, Explain
			if exam {
				p.Kind = Exam
			}
			continue
		}
		// The pages around: those of the nearest paragraphs placed by their text.
		before, after := -1, -1
		for j := i - 1; j >= 0; j-- {
			if strong[j] {
				before = path[j]
				break
			}
		}
		for j := i + 1; j < len(path); j++ {
			if strong[j] {
				after = path[j]
				break
			}
		}
		best := 0.0
		for _, s := range scores[i] {
			best = max(best, s)
		}
		settled := (before == page || before < 0) && (after == page || after < 0) && (before >= 0 || after >= 0)
		switch {
		case settled && exam:
			p.Decided, p.Kind = ByOrder, Exam
		case settled && best < offScore:
			p.Decided, p.Kind = ByOrder, Extra
		default:
			p.Decided = Pending
			p.Kind = Extra
			if exam {
				p.Kind = Exam
			} else if best >= offScore {
				p.Kind = Explain
			}
			from, to := page, page
			if before >= 0 {
				from = min(from, before)
			}
			if after >= 0 {
				to = max(to, after)
			}
			if before < 0 || after < 0 || from == to {
				from, to = max(from-1, 0), min(to+1, len(pages)-1)
			}
			// Too wide a range is narrowed around the guess.
			if to-from+1 > maxCandidates {
				from = max(min(page-maxCandidates/2, to-maxCandidates+1), from)
				to = from + maxCandidates - 1
			}
			p.From, p.To = from+1, to+1
		}
	}
	return out
}

// bestPath picks a page for every paragraph: the path that matches the
// paragraphs' text best, less the cost of moving between pages. Moving is
// priced by direction and distance only, so each step is linear in the pages.
func bestPath(scores [][]float64) []int {
	n := len(scores[0])
	value := make([]float64, n)
	for p := range n {
		value[p] = scores[0][p] - skipCost*float64(p)/2 // a lecture usually starts at the start
	}
	from := make([][]int32, len(scores))
	from[0] = make([]int32, n)
	next := make([]float64, n)
	for i := 1; i < len(scores); i++ {
		from[i] = make([]int32, n)
		// Best arrival from a page before p: value[q] - forward - skip*(p-1-q).
		fwd, fwdAt := math.Inf(-1), -1
		for p := range n {
			best, at := value[p], p
			if fwdAt >= 0 {
				if v := fwd - forwardCost - skipCost*float64(p-1); v > best {
					best, at = v, fwdAt
				}
			}
			next[p], from[i][p] = best, int32(at)
			if v := value[p] + skipCost*float64(p); v > fwd {
				fwd, fwdAt = v, p
			}
		}
		// From a page after p: value[q] - back - skip*(q-p).
		bwd, bwdAt := math.Inf(-1), -1
		for p := n - 1; p >= 0; p-- {
			if bwdAt >= 0 {
				if v := bwd - backCost + skipCost*float64(p); v > next[p] {
					next[p], from[i][p] = v, int32(bwdAt)
				}
			}
			if v := value[p] - skipCost*float64(p); v > bwd {
				bwd, bwdAt = v, p
			}
		}
		for p := range n {
			value[p] = next[p] + scores[i][p]
		}
	}
	end := 0
	for p := range n {
		if value[p] > value[end] {
			end = p
		}
	}
	path := make([]int, len(scores))
	path[len(path)-1] = end
	for i := len(scores) - 1; i > 0; i-- {
		path[i-1] = int(from[i][path[i]])
	}
	return path
}

// index holds the tf-idf vectors of the pages.
type index struct {
	pages    int
	idf      map[string]float64
	otherIDF float64              // weight of a term no page has: the mean of the pages' terms
	postings map[string][]posting // term → pages that have it, with its normalized weight there
}

type posting struct {
	page   int
	weight float64
}

func newIndex(pages []string) *index {
	idx := &index{pages: len(pages), idf: map[string]float64{}, postings: map[string][]posting{}}
	counts := make([]map[string]int, len(pages))
	df := map[string]int{}
	for i, text := range pages {
		counts[i] = terms(text)
		for t := range counts[i] {
			df[t]++
		}
	}
	for t, n := range df {
		idf := math.Log((float64(len(pages)) + 1) / (float64(n) + 0.5))
		idx.idf[t] = idf
		idx.otherIDF += idf
	}
	if len(df) > 0 {
		idx.otherIDF /= float64(len(df))
	}
	for i, c := range counts {
		norm := 0.0
		weights := make(map[string]float64, len(c))
		for t, n := range c {
			w := (1 + math.Log(float64(n))) * idx.idf[t]
			weights[t] = w
			norm += w * w
		}
		if norm == 0 {
			continue
		}
		norm = math.Sqrt(norm)
		for t, w := range weights {
			idx.postings[t] = append(idx.postings[t], posting{page: i, weight: w / norm})
		}
	}
	return idx
}

// score is the cosine between a paragraph and every page, and how many
// distinct terms it shares with each page. Words no page has count at an
// average weight: a paragraph mostly about something else scores low. A page
// that shares fewer than strongSupport terms scores less, so one common word
// does not place a paragraph.
func (idx *index) score(text string) ([]float64, []int) {
	scores := make([]float64, idx.pages)
	shared := make([]int, idx.pages)
	norm := 0.0
	for t, n := range terms(text) {
		idf, ok := idx.idf[t]
		if !ok {
			idf = idx.otherIDF
		}
		w := (1 + math.Log(float64(n))) * idf
		norm += w * w
		for _, p := range idx.postings[t] {
			scores[p.page] += w * p.weight
			shared[p.page]++
		}
	}
	if norm > 0 {
		norm = math.Sqrt(norm)
		for i := range scores {
			scores[i] *= min(1, float64(shared[i])/strongSupport) / norm
		}
	}
	return scores, shared
}

// terms are what texts are compared by: pairs of adjacent syllables of Korean
// words, which match across particles and spacing, and whole words of other
// scripts (lowercase, two letters or more).
func terms(text string) map[string]int {
	out := map[string]int{}
	var word []rune
	flush := func() {
		switch {
		case len(word) == 0:
		case hangul(word[0]):
			for i := 0; i+1 < len(word); i++ {
				out[string(word[i:i+2])]++
			}
		case len(word) >= 2 && hasLetter(word):
			out[string(word)]++
		}
		word = word[:0]
	}
	for _, r := range text {
		r = unicode.ToLower(r)
		switch {
		case hangul(r):
			if len(word) > 0 && !hangul(word[0]) {
				flush()
			}
			word = append(word, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if len(word) > 0 && hangul(word[0]) {
				flush()
			}
			word = append(word, r)
		default:
			flush()
		}
	}
	flush()
	return out
}

func hasLetter(word []rune) bool {
	for _, r := range word {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}
