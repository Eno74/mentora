package study

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"harness/internal/agent"
	"harness/internal/study/sorting"
	"harness/internal/study/store"
	"harness/internal/study/transcript"
)

// A class transcript goes with the lecture notes its words cover, of the
// week it is of and the weeks before (transcript_notes.go). Which week that
// is, is guessed by rules (sorting.MatchTranscriptWeek): a week in
// its name, an LMS online lecture of the same name, the day of the class
// against the week table or the semester's calendar, the topics of the week
// table. Only when the rules are unsure, and only on the student's button, a
// model reads the start of the class against the week table. A guess the
// rules are unsure of is shown as an estimate and chooses nothing.

const (
	// GuessBytes is how much of a transcript the upload form sends to have
	// its week guessed: its start.
	GuessBytes = 256 << 10
	// transcriptKeywords are the words said most often a model is shown,
	// and transcriptStart the characters of the start of the class.
	transcriptKeywords = 20
	transcriptStart    = 2000
	// guessTimeout bounds the model's answer the student waits for.
	guessTimeout = 90 * time.Second
)

// TranscriptWeek reads which week of a course a class transcript is of, when
// the rules could not tell.
var TranscriptWeek = agent.Kind{
	Name: "transcript_week",
	System: `You tell which week of a university course a class transcript is of. Call ` + agent.SubmitTool + ` once.

The task is JSON: "weeks" is the course's week table (week, date of its first class, topic); "transcript" is the class: its file name, when it was recorded where known, the start of what was said (speech recognition: expect misheard words) and the words said most often; "clues" is what its name and dates suggested, which may be wrong.

` + untrusted + `

Answer:
- week: the week whose topic the class is about, or 0 when the transcript says too little to tell. Give 0 rather than a guess.
- confidence: "high", "medium" or "low".
- reason: one short sentence in Korean on what you went by.`,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"week", "confidence", "reason"},
		Properties: map[string]agent.Schema{
			"week":       {Type: "integer", Description: "The week, or 0."},
			"confidence": {Type: "string", Enum: []string{"high", "medium", "low"}},
			"reason":     {Type: "string", MaxLength: 300},
		},
	},
	Limits: agent.Limits{MaxSteps: 2, MaxTokens: 40_000, MaxOutputTokens: 1_000, MaxToolOutput: 1 << 14},
}

// TranscriptGuess is the week a transcript seems to be of and the notes the
// class went through, in order. Estimated: the clues are too weak to choose
// the notes for the student. By is what told the week, "rule" or "model";
// NotesBy what chose the notes: "words", "model", or "" (those of the week).
type TranscriptGuess struct {
	Week        int     `json:"week"` // 0: no idea
	Confidence  float64 `json:"confidence"`
	Estimated   bool    `json:"estimated"`
	By          string  `json:"by"`
	NotesBy     string  `json:"notes_by"`
	Reason      string  `json:"reason"`
	MaterialIDs []int64 `json:"material_ids"`
	TakenAt     string  `json:"taken_at"` // when it was recorded, "YYYY-MM-DD" (and " HH:MM"), or ""
}

// courseOf is the course of the list, or nil.
func courseOf(courses []*inboxCourse, id int64) *inboxCourse {
	for _, c := range courses {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func plainCourses(courses []*inboxCourse) []sorting.Course {
	out := make([]sorting.Course, len(courses))
	for i, c := range courses {
		out[i] = c.Course
	}
	return out
}

func takenText(t sorting.Stamp) string {
	if t.Date != "" && t.Minute >= 0 {
		return fmt.Sprintf("%s %02d:%02d", t.Date, t.Minute/60, t.Minute%60)
	}
	return t.Date
}

// GuessTranscript guesses which week of the user's course a transcript about
// to be uploaded is of, from its name, modified (the file's time on the
// student's computer, "YYYY-MM-DDTHH:MM", or "") and its start, read from
// upload. With a provider, and only when the rules are unsure, a model is
// asked with the user's key.
func (s *Service) GuessTranscript(ctx context.Context, us *store.UserStore, courseID int64, filename, modified string, upload io.Reader, provider string) (TranscriptGuess, error) {
	if _, err := us.Course(ctx, courseID); err != nil {
		return TranscriptGuess{}, storeError(err)
	}
	data, err := io.ReadAll(io.LimitReader(upload, GuessBytes+1))
	if err != nil {
		return TranscriptGuess{}, problem(http.StatusBadRequest, "upload_failed", "The upload did not arrive completely.")
	}
	if len(data) >= GuessBytes {
		// The start of a longer file: up to its last whole line.
		data = data[:GuessBytes]
		if i := bytes.LastIndexByte(data, '\n'); i > 0 {
			data = data[:i+1]
		}
	}
	text := ""
	var paragraphs []transcript.Paragraph
	switch _, segments, err := transcript.Parse(bytes.NewReader(data)); {
	case err == nil:
		text = transcriptExcerpt(segments)
		paragraphs = transcript.Paragraphs(segments)
	case errors.Is(err, transcript.ErrNotUTF8):
		return TranscriptGuess{}, problem(http.StatusUnprocessableEntity, "not_utf8", "The text file is not UTF-8. Save it as UTF-8 and upload it again.")
	}
	courses, err := inboxCourses(ctx, us)
	if err != nil {
		return TranscriptGuess{}, err
	}
	c := courseOf(courses, courseID)
	name := displayName(filename)
	f := sorting.File{Name: name, Kind: sorting.Transcript, Text: text, Taken: sorting.TakenAt(name, text, modified, time.Now().Year())}
	g := sorting.MatchTranscriptWeek(c.Course, f, sorting.TermOf(f.Taken.Date, plainCourses(courses)))
	out := TranscriptGuess{Week: g.Week, Confidence: g.Score, By: "rule", Reason: g.Reason, MaterialIDs: []int64{}, TakenAt: takenText(f.Taken)}
	if provider != "" && g.Score < sorting.Sure && len(c.Weeks) > 0 {
		m, err := s.askTranscriptWeek(ctx, us, provider, c, f, g)
		if err != nil {
			return TranscriptGuess{}, err
		}
		if m.Week != 0 {
			out.Week, out.Confidence, out.By, out.Reason = m.Week, m.Score, "model", m.Reason
		} else {
			out.Reason += " · AI: " + m.Reason
		}
	}
	out.Estimated = out.Confidence < sorting.Sure
	if out.Week > 0 {
		// The notes its words cover, of its week and the weeks before; when
		// the words do not tell, the notes a model chose with a provider,
		// else the notes of its week.
		choice, err := s.classNotes(ctx, us, c, out.Week, nil, name, paragraphs, provider)
		if err != nil {
			return TranscriptGuess{}, err
		}
		pdfs := c.weekNotes(out.Week)
		if choice.Sure {
			pdfs = choice.IDs
		}
		out.NotesBy = choice.notesBy()
		if choice.Reason != "" {
			out.Reason += " · " + choice.Reason
		}
		out.MaterialIDs = append(out.MaterialIDs, pdfs[:min(len(pdfs), MaxTranscriptMaterials)]...)
	}
	return out, nil
}

// askTranscriptWeek asks the model with provider's key which week of c the
// transcript f is of; rule is what the rules thought. A week of 0 is no
// answer, with the model's reason.
func (s *Service) askTranscriptWeek(ctx context.Context, us *store.UserStore, provider string, c *inboxCourse, f sorting.File, rule sorting.Guess) (sorting.Guess, error) {
	send, err := s.modelNow(ctx, us, "transcript week", provider)
	if err != nil {
		return sorting.Guess{}, err
	}
	type taskWeek struct {
		Week  int    `json:"week"`
		Date  string `json:"date,omitempty"`
		Topic string `json:"topic"`
	}
	task := struct {
		Weeks      []taskWeek `json:"weeks"`
		Transcript struct {
			Name     string   `json:"name"`
			Recorded string   `json:"recorded,omitempty"`
			Start    string   `json:"start_of_text"`
			Keywords []string `json:"keywords"`
		} `json:"transcript"`
		Clues string `json:"clues,omitempty"`
	}{Weeks: []taskWeek{}, Clues: rule.Reason}
	for _, w := range c.Weeks {
		task.Weeks = append(task.Weeks, taskWeek{w.Week, w.Date, w.Topic})
	}
	start := []rune(f.Text)
	task.Transcript.Name, task.Transcript.Recorded = f.Name, takenText(f.Taken)
	task.Transcript.Start = string(start[:min(len(start), transcriptStart)])
	task.Transcript.Keywords = sorting.Keywords(f.Text, transcriptKeywords)
	raw, _ := json.Marshal(task)
	value, err := askGuess(ctx, send(agent.Input{Kind: TranscriptWeek, Task: string(raw)}))
	if err != nil {
		return sorting.Guess{}, err
	}
	var answer struct {
		Week       int    `json:"week"`
		Confidence string `json:"confidence"`
		Reason     string `json:"reason"`
	}
	if err := json.Unmarshal(value, &answer); err != nil {
		return sorting.Guess{}, fmt.Errorf("study: transcript week result: %w", err)
	}
	reason := cleanName(answer.Reason, 200)
	if !c.hasWeek(answer.Week) {
		return sorting.Guess{Reason: reason}, nil
	}
	return sorting.Guess{Week: answer.Week, Score: confidences[answer.Confidence], Reason: "AI: " + reason}, nil
}

// askGuess runs a short model call the student waits for and returns its
// answer; a model that fails or takes too long is a problem to show.
func askGuess(ctx context.Context, in agent.Input) (json.RawMessage, error) {
	run, cancel := context.WithTimeout(ctx, guessTimeout)
	defer cancel()
	res, err := agent.Run(run, in)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, problem(http.StatusGatewayTimeout, "model_timeout", "The model did not answer in time.")
		}
		code, message := agent.Describe(err)
		if code == "internal" {
			return nil, err
		}
		return nil, problem(http.StatusBadGateway, code, "%s", message)
	}
	return res.Value, nil
}

// TranscriptProposal is which PDFs "자동 정리" would have a transcript cover:
// those of the week its clues point at, in the order of the week's row.
// Locked: the student picked its PDFs by hand, so it is shown but left out
// unless they tick it. Estimated: the clues are weak.
type TranscriptProposal struct {
	TranscriptID  int64           `json:"transcript_id"`
	Name          string          `json:"name"`
	CourseID      int64           `json:"course_id"`
	FromMaterials []InboxMaterial `json:"from_materials"`
	Week          int             `json:"week"`
	MaterialIDs   []int64         `json:"material_ids"`
	Reason        string          `json:"reason"`
	Confidence    float64         `json:"confidence"`
	Locked        bool            `json:"locked"`
	Estimated     bool            `json:"estimated"`
}

// organizeTranscripts proposes, for every transcript of the course, the
// lecture notes its words cover (transcriptNotes) where those differ from
// the notes it covers now. A transcript a job is placing now is left alone.
func (s *Service) organizeTranscripts(ctx context.Context, us *store.UserStore, c *inboxCourse, all []sorting.Course) ([]TranscriptProposal, error) {
	list, err := us.CourseTranscripts(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	jobs := s.Queue.ForUser(us.UserID())
	out := []TranscriptProposal{}
	for _, t := range list {
		if t.FinishedAt == 0 && t.JobID != 0 && jobActive(ctx, jobs, t.JobID) {
			continue
		}
		p, err := s.transcriptNotes(ctx, us, c, all, t, "")
		if err != nil {
			return nil, err
		}
		if len(p.choice.IDs) == 0 || slices.Equal(p.choice.IDs, transcriptMaterialIDs(t)) {
			continue
		}
		from := make([]InboxMaterial, len(t.Materials))
		for i, m := range t.Materials {
			from[i] = InboxMaterial{ID: m.ID, Name: m.Name, Week: c.weekOf[m.ID]}
		}
		confidence := p.score
		if !p.choice.Sure {
			confidence = min(confidence, 0.3)
		}
		out = append(out, TranscriptProposal{
			TranscriptID: t.ID, Name: t.Name, CourseID: c.ID, FromMaterials: from, Week: p.week,
			MaterialIDs: p.choice.IDs, Reason: strings.TrimPrefix(p.reason+" · "+p.choice.Reason, " · "), Confidence: round2(confidence),
			Locked: t.MaterialsBy == "user", Estimated: !p.choice.Sure || p.score < sorting.Sure,
		})
	}
	return out, nil
}

// TranscriptRelink is one transcript of "자동 정리" the student applies: the
// PDFs it is to cover, in order.
type TranscriptRelink struct {
	TranscriptID int64   `json:"transcript_id"`
	MaterialIDs  []int64 `json:"material_ids"`
}

// relinkPlan places the paragraphs of the user's transcript on the PDFs of
// r again, by their words and order; what those leave open is for a model
// again, in a job the student starts.
func (s *Service) relinkPlan(ctx context.Context, us *store.UserStore, r TranscriptRelink) (store.TranscriptLink, error) {
	ids := r.MaterialIDs
	if len(ids) == 0 || len(ids) > MaxTranscriptMaterials || len(compact(ids)) != len(ids) {
		return store.TranscriptLink{}, problem(http.StatusBadRequest, "invalid_transcript_materials", "Select between 1 and %d PDF materials, each once.", MaxTranscriptMaterials)
	}
	t, err := us.Transcript(ctx, r.TranscriptID)
	if err != nil {
		return store.TranscriptLink{}, storeError(err)
	}
	materials, err := us.MaterialTexts(ctx, t.CourseID, ids)
	if err != nil {
		return store.TranscriptLink{}, storeError(err)
	}
	total := 0
	for _, m := range materials {
		if m.Pages == 0 {
			return store.TranscriptLink{}, problem(http.StatusBadRequest, "not_pdf", "Transcripts are paired with PDF or HWP materials.")
		}
		total += m.Pages
	}
	if total > MaxTranscriptPages {
		return store.TranscriptLink{}, problem(http.StatusUnprocessableEntity, "transcript_too_many_pages", "The materials of one transcript may have at most %d pages together.", MaxTranscriptPages)
	}
	stored, err := us.TranscriptParagraphs(ctx, t.ID, false)
	if err != nil {
		return store.TranscriptLink{}, storeError(err)
	}
	paragraphs := make([]transcript.Paragraph, len(stored))
	for i, p := range stored {
		paragraphs[i] = transcript.Paragraph{Start: p.Start, End: p.End, Text: p.Text}
	}
	placed := transcript.Match(materialPages(materials), paragraphs)
	l := store.TranscriptLink{ID: t.ID, Materials: ids, MaterialsBy: t.MaterialsBy, FinishedAt: time.Now().UnixMilli(), Placements: make([]store.Placement, len(stored))}
	for i, p := range stored {
		at := placed[i]
		from, to := at.From, at.To
		if at.Decided == transcript.Pending {
			l.FinishedAt = 0
		} else {
			from, to = at.Page, at.Page
		}
		l.Placements[i] = store.Placement{Seq: p.Seq, Page: at.Page, Kind: string(at.Kind), Decided: string(at.Decided), From: from, To: to}
	}
	return l, nil
}
