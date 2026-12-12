package study

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"harness/internal/agent"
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
// Only when the words do not tell, and only with the student's key on their
// button, a model reads the candidates' names and starts against the start
// and end of the class (askTranscriptNotes).

const (
	// noteStart is how much of the start of each candidate note a model is
	// shown, and classEdge how much of the start and of the end of the class.
	noteStart = 600
	classEdge = 1500
)

// TranscriptNotes reads which lecture notes a class went through, when its
// words matched the notes' pages too little to tell.
var TranscriptNotes = agent.Kind{
	Name: "transcript_notes",
	System: `You tell which lecture notes of a university course a class went through. Call ` + agent.SubmitTool + ` once.

The task is JSON: "notes" are the candidate lecture notes in the order of the course (id, file name, the week they were handed out in, pages, the start of their text); "class" is the class transcript: its file name, its week, the start and the end of what was said (speech recognition: expect misheard words); "clues" is what matching its words against the notes' pages found, which may be weak.

A professor may teach one note over several weeks, and one class may finish one note and start the next.

` + untrusted + `

Answer:
- material_ids: the ids of the notes the class went through, in the order it went through them; [] when what was said tells too little. Give [] rather than a guess.
- reason: one short sentence in Korean on what you went by.`,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"material_ids", "reason"},
		Properties: map[string]agent.Schema{
			"material_ids": {Type: "array", Items: &agent.Schema{Type: "integer"}, MaxItems: MaxTranscriptMaterials},
			"reason":       {Type: "string", MaxLength: 300},
		},
	},
	Limits: agent.Limits{MaxSteps: 2, MaxTokens: 40_000, MaxOutputTokens: 1_000, MaxToolOutput: 1 << 14},
}

// noteChoice is which lecture notes a class transcript's words cover, in the
// order of the course. Sure: the words matched clearly enough to choose them
// without the student, or a model chose them (ByModel); otherwise IDs is
// only a suggestion.
type noteChoice struct {
	IDs     []int64
	Sure    bool
	ByModel bool
	Reason  string
}

// notesBy is what chose the notes, for the screens: "model", "words", or
// "" when nothing did.
func (n noteChoice) notesBy() string {
	switch {
	case n.ByModel:
		return "model"
	case n.Sure:
		return "words"
	}
	return ""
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
	texts, err := candidateTexts(ctx, us, c, week, given)
	if err != nil {
		return noteChoice{}, err
	}
	return chooseNotes(texts, paragraphs), nil
}

// candidateTexts are the notes a class of course c in the week may have gone
// through, with their text: those of noteCandidates and given.
func candidateTexts(ctx context.Context, us *store.UserStore, c *inboxCourse, week int, given []int64) ([]store.MaterialText, error) {
	cands := c.noteCandidates(week)
	for _, id := range given {
		if !slices.Contains(cands, id) && slices.ContainsFunc(c.view.Materials, func(m InboxMaterial) bool { return m.ID == id }) {
			cands = append(cands, id)
		}
	}
	if len(cands) == 0 {
		return nil, nil
	}
	return us.MaterialTexts(ctx, c.ID, cands)
}

// classNotes is noteChoiceFor that, with a provider, asks its model with the
// student's key when the words do not tell. name is the transcript's.
func (s *Service) classNotes(ctx context.Context, us *store.UserStore, c *inboxCourse, week int, given []int64, name string, paragraphs []transcript.Paragraph, provider string) (noteChoice, error) {
	texts, err := candidateTexts(ctx, us, c, week, given)
	if err != nil {
		return noteChoice{}, storeError(err)
	}
	choice := chooseNotes(texts, paragraphs)
	if provider == "" || choice.Sure || len(texts) == 0 || len(paragraphs) == 0 {
		return choice, nil
	}
	asked, err := s.askTranscriptNotes(ctx, us, provider, c, week, name, texts, paragraphs, choice)
	if err != nil {
		return noteChoice{}, err
	}
	if len(asked.IDs) == 0 {
		choice.Reason += " · " + asked.Reason
		return choice, nil
	}
	return asked, nil
}

// askTranscriptNotes asks the model with provider's key which of the notes
// (candidates, in the order of the course) a class of the week went
// through. It is shown each note's name and start and the start and end of
// the class, not all of either. No notes is no answer, with the model's
// reason.
func (s *Service) askTranscriptNotes(ctx context.Context, us *store.UserStore, provider string, c *inboxCourse, week int, name string, notes []store.MaterialText, paragraphs []transcript.Paragraph, rule noteChoice) (noteChoice, error) {
	send, err := s.modelNow(ctx, us, "transcript notes", provider)
	if err != nil {
		return noteChoice{}, err
	}
	type taskNote struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Week  int    `json:"week,omitempty"`
		Pages int    `json:"pages"`
		Start string `json:"start_of_text"`
	}
	task := struct {
		Notes []taskNote `json:"notes"`
		Class struct {
			Name  string `json:"name"`
			Week  int    `json:"week"`
			Start string `json:"start_of_text"`
			End   string `json:"end_of_text"`
		} `json:"class"`
		Clues string `json:"clues,omitempty"`
	}{Notes: make([]taskNote, 0, len(notes)), Clues: rule.Reason}
	for _, m := range notes {
		task.Notes = append(task.Notes, taskNote{m.ID, m.Name, c.weekOf[m.ID], m.Pages, clip(m.Text, noteStart, false)})
	}
	said := make([]string, len(paragraphs))
	for i, p := range paragraphs {
		said[i] = p.Text
	}
	all := strings.Join(said, "\n")
	task.Class.Name, task.Class.Week = name, week
	task.Class.Start = clip(all, classEdge, false)
	if len([]rune(all)) > classEdge {
		task.Class.End = clip(all, classEdge, true)
	}
	raw, _ := json.Marshal(task)
	value, err := askGuess(ctx, send(agent.Input{Kind: TranscriptNotes, Task: string(raw)}))
	if err != nil {
		return noteChoice{}, err
	}
	var answer struct {
		MaterialIDs []int64 `json:"material_ids"`
		Reason      string  `json:"reason"`
	}
	if err := json.Unmarshal(value, &answer); err != nil {
		return noteChoice{}, fmt.Errorf("study: transcript notes result: %w", err)
	}
	out := noteChoice{Reason: "AI: " + cleanName(answer.Reason, 200)}
	// The notes it named of the candidates, once each, as many as a
	// transcript may cover.
	sum := 0
	for _, id := range answer.MaterialIDs {
		i := slices.IndexFunc(notes, func(m store.MaterialText) bool { return m.ID == id })
		if i < 0 || slices.Contains(out.IDs, id) || len(out.IDs) >= MaxTranscriptMaterials || sum+notes[i].Pages > MaxTranscriptPages {
			continue
		}
		out.IDs = append(out.IDs, id)
		sum += notes[i].Pages
	}
	out.Sure, out.ByModel = len(out.IDs) > 0, len(out.IDs) > 0
	return out, nil
}

// clip is the first n characters of s, or with end its last n, its spaces
// run together.
func clip(s string, n int, end bool) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	if end {
		return string(r[len(r)-n:])
	}
	return string(r[:n])
}
