package study

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"harness/internal/study/store"
	"harness/internal/study/transcript"
)

// A professor hands out a lecture note in one week and may teach it over
// several: the class transcripts of weeks 3 and 4 then both go with the note
// of week 3. So a transcript goes with the notes its words cover, not with
// the PDFs of its week's row: the candidates are the notes of its week and of
// the noteLookBack weeks before (inboxCourse.noteCandidates), and a note is
// chosen when enough paragraphs are placed on its pages by their words. One
// class may end one note and start the next: both are chosen, in the order
// of the course. The notes themselves stay whole in the week they came in.

// noteChoice is which lecture notes a class transcript's words cover, in the
// order of the course. Sure: the words matched clearly enough to choose them
// without the student; otherwise IDs is only a suggestion.
type noteChoice struct {
	IDs    []int64
	Sure   bool
	Reason string
}

// chooseNotes reads which of notes (candidates, in the order of the course)
// the paragraphs of a class are about. A note counts when at least two
// paragraphs, and a tenth of all placed by their words, are on its pages;
// the choice is sure when the words placed at least three paragraphs and a
// tenth of them.
func chooseNotes(notes []store.MaterialText, paragraphs []transcript.Paragraph) noteChoice {
	if len(notes) == 0 || len(paragraphs) == 0 {
		return noteChoice{}
	}
	var pages []string
	var owner []int
	for i, m := range notes {
		split := transcript.SplitPages(m.Text, m.Pages)
		pages = append(pages, split...)
		for range split {
			owner = append(owner, i)
		}
	}
	if len(pages) == 0 || len(pages) > transcript.MaxPages {
		return noteChoice{}
	}
	counts := make([]int, len(notes))
	total := 0
	for _, p := range transcript.Match(pages, paragraphs) {
		if p.Decided == transcript.ByText && p.Page >= 1 && p.Page <= len(owner) {
			counts[owner[p.Page-1]]++
			total++
		}
	}
	need := max(2, total/10)
	var out noteChoice
	var said []string
	sum := 0
	for i, n := range counts {
		if n < need || len(out.IDs) >= MaxTranscriptMaterials || sum+notes[i].Pages > MaxTranscriptPages {
			continue
		}
		out.IDs = append(out.IDs, notes[i].ID)
		said = append(said, fmt.Sprintf("%s %d개", notes[i].Name, n))
		sum += notes[i].Pages
	}
	if len(out.IDs) == 0 {
		out.Reason = "강의노트와 낱말이 맞는 문단이 거의 없음"
		return out
	}
	out.Sure = total >= max(3, len(paragraphs)/10)
	out.Reason = "강의노트와 낱말이 맞는 문단: " + strings.Join(said, ", ")
	return out
}

// noteChoiceFor reads which notes of course c a class of the week went
// through, from its paragraphs. given are notes already named for it (the
// PDFs of its week), which are candidates too.
func noteChoiceFor(ctx context.Context, us *store.UserStore, c *inboxCourse, week int, given []int64, paragraphs []transcript.Paragraph) (noteChoice, error) {
	cands := c.noteCandidates(week)
	for _, id := range given {
		if !slices.Contains(cands, id) && slices.ContainsFunc(c.view.Materials, func(m InboxMaterial) bool { return m.ID == id }) {
			cands = append(cands, id)
		}
	}
	if len(cands) == 0 {
		return noteChoice{}, nil
	}
	texts, err := us.MaterialTexts(ctx, c.ID, cands)
	if err != nil {
		return noteChoice{}, err
	}
	return chooseNotes(texts, paragraphs), nil
}
