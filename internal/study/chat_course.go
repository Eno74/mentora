package study

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"harness/internal/llm"
	"harness/internal/study/search"
	"harness/internal/study/store"
)

// "과목 전체 참고": with a question, the model also gets a few excerpts of the
// course's other materials, the pages a search of the question finds in their
// text, their lecture notes and what the class transcripts say on them
// (internal/study/search, store.SearchCourse). The material on screen comes
// first and is given as before; the excerpts only add to it, within
// courseTokens, so a question costs at most that much more. An answer cites
// an excerpt as [#ID p.N]; only excerpts the model was given count as cited.
//
// The questions of the course's past exams are searched too, as they are
// (a course has a few hundred at most): one that has the question's words is
// given as an excerpt [#Q<question id>] within courseExamTokens, so a question
// on a lecture finds how the exams asked about it, and a past exam question
// asked about in its tab finds the others like it.

// Bounds of the excerpts given with a question.
const (
	courseTokens     = 3_000 // all excerpts with their markers, at most
	courseExcerpts   = 6     // excerpts, at most
	excerptTokens    = 800   // one excerpt, at most
	excerptsPerItem  = 3     // excerpts of one material, at most
	courseCandidates = 30    // pages the search returns, best first
	// Past exam questions given with a question, at most, and the share of
	// courseTokens they may take.
	courseExamExcerpts = 2
	courseExamTokens   = 1_000
	examExcerptTokens  = 500
	questionTerms      = 24 // words of the question searched for
	// pageTerms are the words of the page on screen searched for when the
	// question names too little by itself ("이 쪽 설명해 줘").
	pageTerms = 16
	// A page whose bm25 score is less than this share of the best page's is
	// too weak a match to give.
	minScoreShare = 0.3
)

var excerptSources = map[string]string{
	store.SearchMaterial:   "its text",
	store.SearchNote:       "its lecture note",
	store.SearchTranscript: "what the professor said on it in class (transcript)",
	store.SearchExam:       "a question of the course's past exams",
}

// RunSearchIndex indexes the materials whose search pages are out of date
// (store.StaleSearches): every material once after 026_course_search.sql,
// then those that changed. It runs now and every five minutes until ctx
// ends. A search indexes the marked materials of its course itself; this
// keeps that short.
func (s *Service) RunSearchIndex(ctx context.Context) {
	const batch = 100
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	rounds:
		for {
			stale, err := s.Store.StaleSearches(ctx, batch)
			if err != nil {
				log.Printf("study: search index: %v", err)
				break
			}
			for _, m := range stale {
				if ctx.Err() != nil {
					return
				}
				// A material that fails keeps its mark; the next round tries again.
				if err := s.Store.ForUser(m.UserID).IndexMaterial(ctx, m.MaterialID); err != nil {
					log.Printf("study: search index of a material: %v", err)
					break rounds
				}
			}
			if len(stale) < batch {
				break
			}
		}
		timer.Reset(5 * time.Minute)
	}
}

// courseExcerpts searches the user's course, but not the material m on
// screen, for the question, and returns the excerpts as the model reads them
// and what they are. page is the text of the page on screen, asked for only
// when the question names too little to search by. Materials that changed
// since they were last indexed are indexed first.
func (s *Service) courseExcerpts(ctx context.Context, us *store.UserStore, courseID int64, m store.Material, question store.ChatMessage,
	page func() string) (string, []store.ChatRef, error) {
	asked := question.Text
	for _, a := range question.Attachments {
		if a.Kind == "text" {
			asked += "\n" + a.Text
		}
	}
	terms := search.Terms(asked, questionTerms)
	if len(terms) < 2 {
		for _, t := range search.Terms(page(), pageTerms) {
			if !containsTerm(terms, t) {
				terms = append(terms, t)
			}
		}
	}
	if len(terms) == 0 {
		return "", nil, nil
	}
	if err := us.IndexCourse(ctx, courseID); err != nil {
		return "", nil, err
	}
	hits, err := us.SearchCourse(ctx, courseID, m.ID, search.Match(terms), courseCandidates)
	if err != nil {
		return "", nil, err
	}
	past, err := us.PastStandings(ctx, courseID)
	if err != nil {
		return "", nil, err
	}
	var quoted strings.Builder
	for _, a := range question.Attachments {
		if a.Kind == "text" && a.Source == "exam" {
			quoted.WriteString(a.Text)
		}
	}
	exams, examRefs := examExcerpts(past, terms, quoted.String(), courseExamTokens)
	block, refs := excerpts(hits, terms, courseTokens-llm.EstimateTokens(exams))
	if exams == "" {
		return block, refs, nil
	}
	if block == "" {
		block = strings.TrimSuffix(excerptsHead, "\n")
	}
	return block + "\n\n" + exams, append(refs, examRefs...), nil
}

// examExcerpts picks the questions of the course's past exams that have the
// most of the terms, at least two of them, the newest exam first among equal
// ones: courseExamExcerpts at most, within budget tokens with their markers.
// A question quoted (its text in quoted, the question asked about in a past
// exam's tab) is left out: it is given already.
func examExcerpts(standings []store.PastStanding, terms []search.Term, quoted string, budget int) (string, []store.ChatRef) {
	need := min(2, len(terms))
	type found struct {
		st     store.PastStanding
		text   string
		covers int
	}
	var list []found
	for _, st := range standings {
		if st.Exam.Origin == store.PastGenerated {
			continue
		}
		var b strings.Builder
		b.WriteString(st.Body)
		for i, c := range st.Choices {
			fmt.Fprintf(&b, "\n(%d) %s", i+1, c)
		}
		if st.Answer != "" {
			fmt.Fprintf(&b, "\nanswer: %s", st.Answer)
		}
		text := b.String()
		body := []rune(strings.TrimSpace(st.Body))
		if quoted != "" && len(body) > 0 && strings.Contains(quoted, string(body[:min(len(body), 60)])) {
			continue
		}
		if c := search.Covers(st.Topic+"\n"+text, terms); c >= need && c > 0 {
			list = append(list, found{st, text, c})
		}
	}
	slices.SortStableFunc(list, func(a, b found) int { return b.covers - a.covers })
	var out strings.Builder
	var refs []store.ChatRef
	used := 0
	for _, f := range list {
		if len(refs) == courseExamExcerpts {
			break
		}
		number := cmp.Or(f.st.Number, strconv.Itoa(f.st.Position))
		ref := store.ChatRef{Name: fmt.Sprintf("%s %s번", PastLabel(f.st.Exam), number), Source: store.SearchExam, ExamID: f.st.Exam.ID, QuestionID: f.st.ID}
		open := fmt.Sprintf("=== excerpt %s: past exam question %q (%s) ===\n", refMark(ref), ref.Name, f.st.Kind)
		const end = "\n=== end of excerpt ===\n\n"
		frame := llm.EstimateTokens(open) + llm.EstimateTokens(end)
		room := min(examExcerptTokens, budget-used-frame)
		if room < 80 {
			break
		}
		text := search.Excerpt(f.text, terms, room)
		out.WriteString(open)
		out.WriteString(text)
		out.WriteString(end)
		used += frame + llm.EstimateTokens(text)
		refs = append(refs, ref)
	}
	return strings.TrimSuffix(out.String(), "\n\n"), refs
}

func containsTerm(list []search.Term, t search.Term) bool {
	for _, x := range list {
		if x.Text == t.Text {
			return true
		}
	}
	return false
}

// excerpts picks from hits, best first, the pages to give and cuts each to
// where the terms are: one per page of a material (its text, note or
// transcript, whichever matched best), at most excerptsPerItem of a material,
// courseExcerpts in all, within budget tokens with their markers. A page that
// matches far worse than the best, or has fewer than two of the terms, is
// left out.
func excerpts(hits []store.SearchHit, terms []search.Term, budget int) (string, []store.ChatRef) {
	return excerptsUnder(excerptsHead, hits, terms, budget)
}

const excerptsHead = "Excerpts of the course's other materials and past exam questions, found by searching the student's question. The lecture's pages above come first; these only add to them.\n\n"

// excerptsUnder is excerpts with the sentence that introduces them to the
// model: what they are excerpts of, and what they are for.
func excerptsUnder(head string, hits []store.SearchHit, terms []search.Term, budget int) (string, []store.ChatRef) {
	if len(hits) == 0 {
		return "", nil
	}
	var b strings.Builder
	var refs []store.ChatRef
	used := llm.EstimateTokens(head)
	perMaterial := map[int64]int{}
	need := min(2, len(terms))
	for _, h := range hits {
		if len(refs) == courseExcerpts {
			break
		}
		ref := store.ChatRef{MaterialID: h.MaterialID, Name: h.Material, Page: h.Page, Source: h.Source}
		if h.Score > hits[0].Score*minScoreShare || perMaterial[h.MaterialID] == excerptsPerItem || hasRef(refs, ref) ||
			search.Covers(h.Text, terms) < need {
			continue
		}
		open := fmt.Sprintf("=== excerpt %s: %q, %s, %s ===\n", refMark(ref), h.Material, pageWords(h.Page), excerptSources[h.Source])
		const end = "\n=== end of excerpt ===\n\n"
		frame := llm.EstimateTokens(open) + llm.EstimateTokens(end)
		room := min(excerptTokens, budget-used-frame)
		if room < 100 {
			continue
		}
		text := search.Excerpt(h.Text, terms, room)
		b.WriteString(open)
		b.WriteString(text)
		b.WriteString(end)
		used += frame + llm.EstimateTokens(text)
		refs = append(refs, ref)
		perMaterial[h.MaterialID]++
	}
	if len(refs) == 0 {
		return "", nil
	}
	return head + strings.TrimSuffix(b.String(), "\n"), refs
}

func pageWords(page int) string {
	if page == 0 {
		return "a part of the text file"
	}
	return fmt.Sprintf("page %d", page)
}

// refMark is how the model cites an excerpt: [#12 p.3], or [#12] for a part
// of a text file, or [#Q34] for a past exam question.
func refMark(r store.ChatRef) string {
	if r.QuestionID != 0 {
		return fmt.Sprintf("[#Q%d]", r.QuestionID)
	}
	if r.Page == 0 {
		return fmt.Sprintf("[#%d]", r.MaterialID)
	}
	return fmt.Sprintf("[#%d p.%d]", r.MaterialID, r.Page)
}

// hasRef reports whether list has an excerpt of the same page of the same
// material: the page an answer's citation opens.
func hasRef(list []store.ChatRef, r store.ChatRef) bool {
	for _, x := range list {
		if x.MaterialID == r.MaterialID && x.Page == r.Page && x.QuestionID == r.QuestionID {
			return true
		}
	}
	return false
}

var refCitation = regexp.MustCompile(`\[#(Q?)(\d{1,15})(?:,?\s*p\.\s?(\d{1,4}))?\]`)

// citedRefs returns the excerpts an answer cites, in the order it first cites
// them, keeping only excerpts that were given to the model.
func citedRefs(text string, given []store.ChatRef) []store.ChatRef {
	var out []store.ChatRef
	for _, m := range refCitation.FindAllStringSubmatch(text, -1) {
		id, _ := strconv.ParseInt(m[2], 10, 64)
		page, _ := strconv.Atoi(m[3])
		for _, r := range given {
			cited := r.QuestionID == 0 && r.MaterialID == id && r.Page == page
			if m[1] == "Q" {
				cited = r.QuestionID == id
			}
			if cited && !hasRef(out, r) {
				out = append(out, r)
			}
		}
	}
	return out
}

// namedCitations writes the marks in text that cite excerpts given to the
// model as the student reads them, "(자료명 p.3)"; a mark of nothing given
// goes.
func namedCitations(text string, given []store.ChatRef) string {
	return refCitation.ReplaceAllStringFunc(text, func(mark string) string {
		for _, r := range citedRefs(mark, given) {
			if r.Page == 0 {
				return "(" + r.Name + ")"
			}
			return fmt.Sprintf("(%s p.%d)", r.Name, r.Page)
		}
		return ""
	})
}
