package study

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/queue"
	"harness/internal/study/search"
	"harness/internal/study/store"
)

// Expected questions ("예상 문제"): the student asks for a set for the coming
// exam, of a scope (weeks, materials), a number of questions, a mix of kinds
// and a difficulty, and a model writes it with the student's key from what the
// course has:
//
//   - its past exams: how many questions of each kind, the points, the topics
//     asked most, and sample questions for the professor's way of asking;
//   - the materials of the scope: their text, their lecture notes and what the
//     class transcripts say on their pages, the pages a search of the past
//     exams' topics finds first and then spread over each material (the search
//     of "과목 전체 참고", store.SearchScope and store.ScopePages);
//   - what the professor said in class that the materials do not have;
//   - the student's exam memories.
//
// Each question comes with its model answer and explanation, the pages it is
// based on ("자료 p.N") and the past questions it is most like. The set is a
// past exam of origin 'generated' (033_past_predict.sql): it waits in the
// same line as the reading of uploaded exams (pastexam_wait.go), runs on the
// server whether the page is open or not, and is solved, marked and kept in
// the record like any other set.

// Bounds of a generated set.
const (
	// MaxPredictQuestions is how many questions one set may ask for.
	MaxPredictQuestions = 40
	// maxPredictMaterials is how many materials a scope may have.
	maxPredictMaterials = 60
	// predictBatch is how many questions one run writes; a larger set is
	// written in runs, each told what the runs before it wrote.
	predictBatch = 10
	// What a run is given, in estimated tokens: past questions with their
	// summary, excerpts of the scope (each at most predictExcerpt), and the
	// professor's remarks.
	predictPastTokens    = 6_000
	predictSampleTokens  = 450
	predictExcerptTokens = 16_000
	predictExcerpt       = 600
	predictRemarkTokens  = 3_000
	// predictCandidates is how many pages the search of the past exams'
	// topics returns, best first.
	predictCandidates = 120
	// predictJobTokens caps what writing one set may spend, input and output
	// over all its runs.
	predictJobTokens = 600_000
	// predictSimilar is how many past questions one question names at most.
	predictSimilar = 2
)

// predictGroups are the kinds of question the student picks the mix of; a
// group takes the kinds of predictGroupKinds.
var predictGroups = []string{"choice", "ox", "short", "essay", "code"}

var predictGroupKinds = map[string][]string{
	"choice": {"choice"},
	"ox":     {"ox"},
	"short":  {"short", "blank"},
	"essay":  {"essay"},
	"code":   {"code_output", "code"},
}

// predictGroupOf is the group of a kind of question.
func predictGroupOf(kind string) string {
	for g, kinds := range predictGroupKinds {
		if slices.Contains(kinds, kind) {
			return g
		}
	}
	return ""
}

// predictDefaultMix is the mix of a course without past exams.
var predictDefaultMix = map[string]int{"choice": 4, "ox": 2, "short": 2, "essay": 2}

var predictDifficulties = []string{"easy", "similar", "hard"}

// PredictPlan is what the student asked of a generated set, kept with it as
// JSON (PastExam.Plan).
type PredictPlan struct {
	// Weeks are the weeks the student picked; MaterialIDs the materials of
	// the scope, those weeks' and any picked one by one, in course order.
	Weeks       []int   `json:"weeks"`
	MaterialIDs []int64 `json:"material_ids"`
	Count       int     `json:"count"`
	// Mix is how many questions of each group (predictGroups); FollowPast
	// says it follows the course's past exams.
	Mix        map[string]int `json:"mix"`
	FollowPast bool           `json:"follow_past"`
	Difficulty string         `json:"difficulty"` // easy, similar or hard
	// Weak asks for more questions on the concepts the student's memory says
	// they know poorly and on their usual mistakes.
	Weak bool `json:"weak"`
}

// PredictInput is a generated set as the student asks for it.
type PredictInput struct {
	Provider    string
	Kind        string // of the exam: midterm, final, quiz or other
	Weeks       []int
	MaterialIDs []int64
	Count       int
	// Weights is the share of each group (predictGroups); none, or all 0:
	// as the course's past exams have them.
	Weights    map[string]int
	Difficulty string
	// Weak: more questions on the concepts the student knows poorly
	// (their memory, memory.go).
	Weak bool
}

// PredictPastExam makes a generated set in the user's course as the student
// asks for it and puts it in their line, where it is written with their key
// for provider when its turn comes.
func (s *Service) PredictPastExam(ctx context.Context, us *store.UserStore, courseID int64, in PredictInput) (store.PastExam, error) {
	bad := func(code, format string, args ...any) (store.PastExam, error) {
		return store.PastExam{}, problem(http.StatusBadRequest, code, format, args...)
	}
	if _, err := us.Course(ctx, courseID); err != nil {
		return store.PastExam{}, storeError(err)
	}
	if in.Count < 1 || in.Count > MaxPredictQuestions {
		return bad("invalid_request", "A set has between 1 and %d questions.", MaxPredictQuestions)
	}
	in.Difficulty = cmp.Or(in.Difficulty, "similar")
	if !slices.Contains(predictDifficulties, in.Difficulty) {
		return bad("invalid_request", "The difficulty is easy, similar or hard.")
	}
	in.Kind = cmp.Or(in.Kind, "other")
	if !slices.Contains(pastKinds, in.Kind) {
		return bad("invalid_request", "The kind is midterm, final, quiz or other.")
	}
	weights := map[string]int{}
	for g, w := range in.Weights {
		if !slices.Contains(predictGroups, g) || w < 0 || w > 100 {
			return bad("invalid_request", "A mix gives each of choice, ox, short, essay and code a share between 0 and 100.")
		}
		if w > 0 {
			weights[g] = w
		}
	}
	if err := s.checkProvider(ctx, us, in.Provider); err != nil {
		return store.PastExam{}, err
	}
	plan := PredictPlan{Weeks: []int{}, Count: in.Count, Difficulty: in.Difficulty, Weak: in.Weak}
	var err error
	if plan.Weeks, plan.MaterialIDs, err = s.predictScope(ctx, us, courseID, in.Weeks, in.MaterialIDs); err != nil {
		return store.PastExam{}, err
	}
	if len(weights) == 0 {
		standings, err := us.PastStandings(ctx, courseID)
		if err != nil {
			return store.PastExam{}, err
		}
		weights, plan.FollowPast = pastMix(standings), true
		if len(weights) == 0 {
			weights, plan.FollowPast = predictDefaultMix, false
		}
	}
	plan.Mix = apportion(in.Count, weights)
	raw, err := json.Marshal(plan)
	if err != nil {
		return store.PastExam{}, err
	}
	// A second set of the same exam and scope is told apart by its number:
	// "기말 · 3~7주 (2)".
	sets, err := us.PastExams(ctx, courseID)
	if err != nil {
		return store.PastExam{}, err
	}
	name := predictName(in.Kind, plan.Weeks, len(plan.MaterialIDs))
	for n, base := 2, name; slices.ContainsFunc(sets, func(e store.PastExam) bool { return e.Origin == store.PastGenerated && e.Name == name }); n++ {
		name = fmt.Sprintf("%s (%d)", base, n)
	}
	exam, err := us.CreatePastExam(ctx, courseID, store.PastExam{Name: name, Kind: in.Kind, Origin: store.PastGenerated, Plan: string(raw)}, nil)
	if err != nil {
		return store.PastExam{}, storeError(err)
	}
	if _, err := us.WaitPastExam(ctx, exam.ID, in.Provider, 0, jobRunning(ctx, s.Queue.ForUser(us.UserID()))); err != nil {
		return store.PastExam{}, storeError(err)
	}
	if err := s.startPastWaits(ctx, us, 0); err != nil {
		return store.PastExam{}, err
	}
	exam, err = us.PastExam(ctx, exam.ID)
	return exam, storeError(err)
}

// predictScope is the scope of a set: the weeks asked for that the course has,
// and the materials of those weeks with those asked for one by one, in the
// order of the course's weeks, then of its list.
func (s *Service) predictScope(ctx context.Context, us *store.UserStore, courseID int64, weeks []int, ids []int64) ([]int, []int64, error) {
	bad := func(format string, args ...any) ([]int, []int64, error) {
		return nil, nil, problem(http.StatusUnprocessableEntity, "invalid_scope", format, args...)
	}
	if len(weeks) > 60 || len(ids) > store.MaxMaterialsPerCourse*4 {
		return bad("The scope is not valid.")
	}
	course, err := us.Weeks(ctx, courseID)
	if err != nil {
		return nil, nil, err
	}
	materials, err := us.Materials(ctx, courseID)
	if err != nil {
		return nil, nil, err
	}
	has := func(id int64) bool {
		return slices.ContainsFunc(materials, func(m store.Material) bool { return m.ID == id })
	}
	picked := []int{}
	var scope []int64
	add := func(id int64) {
		if has(id) && !slices.Contains(scope, id) {
			scope = append(scope, id)
		}
	}
	for _, w := range course {
		if slices.Contains(weeks, w.Week) {
			picked = append(picked, w.Week)
			for _, id := range w.MaterialIDs {
				add(id)
			}
		}
	}
	if len(picked) != len(slices.Compact(slices.Sorted(slices.Values(weeks)))) {
		return bad("A week of the scope is not one of the course's.")
	}
	for _, id := range ids {
		if !has(id) {
			return nil, nil, errNotFound
		}
	}
	for _, m := range materials {
		if slices.Contains(ids, m.ID) {
			add(m.ID)
		}
	}
	if len(scope) == 0 {
		return bad("The scope has no material. Pick weeks with materials, or materials.")
	}
	if len(scope) > maxPredictMaterials {
		return bad("The scope has more than %d materials. Pick fewer.", maxPredictMaterials)
	}
	return picked, scope, nil
}

// pastMix is how many of the course's past questions (not generated ones)
// are of each group.
func pastMix(standings []store.PastStanding) map[string]int {
	out := map[string]int{}
	for _, st := range standings {
		if st.Exam.Origin != store.PastGenerated {
			if g := predictGroupOf(st.Kind); g != "" {
				out[g]++
			}
		}
	}
	return out
}

// apportion shares count among the groups by their weights, the largest
// remainders first (and the order of predictGroups between equal ones).
func apportion(count int, weights map[string]int) map[string]int {
	total := 0
	for _, g := range predictGroups {
		total += weights[g]
	}
	out := map[string]int{}
	if total == 0 {
		return out
	}
	type share struct {
		group string
		rest  int
	}
	var rests []share
	given := 0
	for _, g := range predictGroups {
		if weights[g] == 0 {
			continue
		}
		n := count * weights[g] / total
		out[g] = n
		given += n
		rests = append(rests, share{g, count * weights[g] % total})
	}
	slices.SortStableFunc(rests, func(a, b share) int { return b.rest - a.rest })
	for i := 0; given < count; i++ {
		out[rests[i%len(rests)].group]++
		given++
	}
	for g, n := range out {
		if n == 0 {
			delete(out, g)
		}
	}
	return out
}

// predictName is the name a generated set is given: the exam and the scope,
// "기말 · 3~7주". PastLabel marks it as expected.
func predictName(kind string, weeks []int, materials int) string {
	var parts []string
	if word := map[string]string{"midterm": "중간", "final": "기말", "quiz": "퀴즈"}[kind]; word != "" {
		parts = append(parts, word)
	}
	switch {
	case len(weeks) == 0:
		parts = append(parts, fmt.Sprintf("자료 %d개", materials))
	case len(weeks) > 1 && weeks[len(weeks)-1]-weeks[0] == len(weeks)-1:
		parts = append(parts, fmt.Sprintf("%d~%d주", weeks[0], weeks[len(weeks)-1]))
	default:
		list := make([]string, len(weeks))
		for i, w := range weeks {
			list[i] = strconv.Itoa(w)
		}
		parts = append(parts, strings.Join(list, "·")+"주")
	}
	return strings.Join(parts, " · ")
}

// predictQuestionSchema is a question a run writes.
var predictQuestionSchema = agent.Schema{
	Type:     "object",
	Required: []string{"kind", "topic", "points", "body", "choices", "answer", "explanation", "refs", "similar"},
	Properties: map[string]agent.Schema{
		"kind": {Type: "string", Enum: pastQuestionKinds, Description: "choice: pick among listed choices. ox: true or false. short: a word, a number or a phrase. " +
			"blank: fill in blanks marked ⟦(A)⟧, ⟦(B)⟧ in the body. essay: explain or describe in sentences. code_output: say what a program prints. code: write code."},
		"topic":  {Type: "string", Description: "What it tests, in a few words: one of the course's topics when one fits.", MaxLength: 160},
		"points": {Type: "number", Description: "Its points, as the past exams give a question like it; 0 when they do not say."},
		"body": {Type: "string", Description: "The question as Markdown: its instruction, passage, code in a fenced block, tables; blanks as ⟦(A)⟧. Without its number, its choices and its answer.",
			MaxLength: maxPastBody},
		"choices": {Type: "array", Description: "The choices of a choice question, in order, each without its mark. Empty otherwise.",
			Items: &agent.Schema{Type: "string", MaxLength: maxPastChoice}, MaxItems: maxPastChoices},
		"answer": {Type: "string", Description: "The model answer. choice: the number of the right choice (1 for the first; \"2,4\" for several). ox: O or X. " +
			"short: the word or value, other accepted forms after \" | \". blank: each blank's answer, \"(A) …, (B) …\". code_output: exactly what is printed. " +
			"essay and code: an answer that earns full marks.", MaxLength: maxPastAnswer},
		"explanation": {Type: "string", Description: "Why the answer is right and the others are not, citing the excerpts it is based on as [#ID p.N].", MaxLength: maxPastExplain},
		"refs": {Type: "array", Description: "The excerpts the question is based on, as they are marked: \"[#12 p.3]\". At least one when excerpts were given.",
			Items: &agent.Schema{Type: "string", MaxLength: 40}, MaxItems: 6},
		"similar": {Type: "array", Description: "The past questions it is most like, as they are marked: \"P31\". At most two; empty when none is.",
			Items: &agent.Schema{Type: "string", MaxLength: 20}, MaxItems: predictSimilar},
	},
}

// PastPredict writes questions for the coming exam of a course. It has no
// tools: the plan, the past exams, the excerpts and the remarks are in the
// first message.
var PastPredict = agent.Kind{
	Name: "past_predict",
	System: `You write practice questions for the coming exam of a university course: the questions most likely to be asked, as this course's professor asks them. Call ` + agent.SubmitTool + ` once with them.

The task gives:
- the plan: how many questions of each kind to write now, how hard, which exam and which weeks;
- the course's past exams: a summary (how many questions of each kind, their points, the topics asked most) and sample questions, each marked [P<id>]. They show how this professor asks: wording, format, points, what is asked about;
- excerpts of the materials of the exam's scope, each between "=== excerpt [#ID p.N]: ... ===" and "=== end of excerpt ===": the materials' text, their lecture notes, and what the professor said on that page in class;
- what the professor said in class that is not in the materials;
- questions written already for this set, not to be repeated.

` + untrusted + `
` + memoryRule + `

- Write exactly the questions the plan asks for, of those kinds. Each tests something the excerpts or the professor's remarks have; spread them over the scope. Favour what the past exams ask often, what the professor stressed or said would be on the exam, and what the materials give weight to.
- Ask as the past exams ask: their language, their wording, their choices, code and points. A course without past exams is asked as a university exam of its subject would be. Korean when the past exams are in Korean or there are none.
- Never copy a past question. One like it tests the same idea with other values, other code or other words.
- Difficulty: easy is a little easier than the past exams (definitions, direct facts); similar is as hard as they are; hard is harder (applying, combining, tracing longer code).
- With weak_concepts_first, the memory names how well the student knows each concept and the mistakes they keep making: give about half of the questions to the concepts of the scope they know poorly (confused, unknown) and to those mistakes, the rest as usual. Never say so in a question.
- Each question stands alone: everything it needs is in its body. No figures or pictures: write what a figure would show as text, a table or code.
- choice: four or five choices, exactly one right unless the body asks for all that apply. ox: a statement that is plainly true or false by the materials. short: one word, value or short phrase, so an answer can be compared. code_output: a short complete program whose output is certain.
- answer and explanation: correct by the materials. The explanation is in Korean (a term in Korean with the English in parentheses the first time; code and identifiers as they are), says why, and cites the excerpts it rests on as [#ID p.N].
- refs: only marks of excerpts you were given. similar: only marks of past questions you were given.`,
	Result: agent.Schema{
		Type:       "object",
		Required:   []string{"questions"},
		Properties: map[string]agent.Schema{"questions": {Type: "array", Items: &predictQuestionSchema, MaxItems: predictBatch * 2}},
	},
	Limits: agent.Limits{
		// submit, and room for corrections.
		MaxSteps: 3,
		// What a run is given, sent once per step, and the questions it writes.
		MaxTokens:     200_000,
		MaxToolOutput: 1 << 16,
	},
}

// predictWritten is a question a run writes (predictQuestionSchema).
type predictWritten struct {
	Kind        string   `json:"kind"`
	Topic       string   `json:"topic"`
	Points      float64  `json:"points"`
	Body        string   `json:"body"`
	Choices     []string `json:"choices"`
	Answer      string   `json:"answer"`
	Explanation string   `json:"explanation"`
	Refs        []string `json:"refs"`
	Similar     []string `json:"similar"`
}

// predictSources is what every run of a set is given.
type predictSources struct {
	text string // the parts of the task before the plan
	// refs are the excerpts given; past the past questions given, by mark.
	refs []store.ChatRef
	past map[string]store.PastSimilar
}

// runPastPredict writes the questions of a generated set, a batch a run, and
// puts them in the place of those it had (but for those the student changed).
func (s *Service) runPastPredict(ctx context.Context, job queue.Job) (json.RawMessage, error) {
	var in JobInput
	if err := json.Unmarshal(job.Payload, &in); err != nil {
		return nil, fmt.Errorf("study: job payload: %w", err)
	}
	gone := &queue.Failure{Code: "past_exam_missing", Message: "The past exam no longer exists."}
	us := s.Store.ForUser(job.UserID)
	defer s.afterPastReading(ctx, us, job.ID)
	exam, err := us.PastExam(ctx, in.ExamID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, gone
	}
	if err != nil {
		return nil, err
	}
	var plan PredictPlan
	if err := json.Unmarshal([]byte(exam.Plan), &plan); err != nil || plan.Count == 0 {
		return nil, &queue.Failure{Code: "past_plan_missing", Message: "This set has no plan to write it by."}
	}
	m, err := s.jobModel(ctx, us, fmt.Sprintf("job %d", job.ID), in.Provider)
	if err != nil {
		return nil, err
	}
	src, err := s.predictSources(ctx, us, exam, plan)
	if errors.Is(err, store.ErrNotFound) {
		return nil, gone
	}
	if err != nil {
		return nil, err
	}

	out := JobOutput{Title: exam.Name, Provider: in.Provider, Model: m.model}
	var written []store.PastQuestion
	batches := predictBatches(plan.Mix, predictBatch)
	for len(batches) > 0 {
		batch := batches[0]
		kind := PastPredict
		kind.Limits.MaxTokens = min(kind.Limits.MaxTokens, predictJobTokens-out.InputTokens-out.OutputTokens)
		if kind.Limits.MaxTokens <= 0 {
			return nil, failure(job, &agent.StopError{Reason: agent.ReasonTokens})
		}
		res, err := agent.Run(ctx, m.input(agent.Input{Kind: kind, Task: src.text + predictAsk(batch, written), Check: func(raw json.RawMessage) error {
			var got struct{ Questions []predictWritten }
			if err := json.Unmarshal(raw, &got); err != nil {
				return err
			}
			return checkPredicted(got.Questions, batch)
		}}))
		if res != nil {
			out.InputTokens += res.Usage.InputTokens
			out.OutputTokens += res.Usage.OutputTokens
		}
		// A batch whose questions do not fit one answer is written as two.
		if agent.TooLong(err) {
			if halves := halveBatch(batch); len(halves) > 1 {
				batches = append(halves, batches[1:]...)
				continue
			}
		}
		if err != nil {
			return nil, failure(job, err)
		}
		var got struct{ Questions []predictWritten }
		if err := json.Unmarshal(res.Value, &got); err != nil {
			return nil, fmt.Errorf("study: predicted questions: %w", err)
		}
		for _, w := range got.Questions {
			if q, ok := src.question(w, len(written)+1); ok {
				written = append(written, q)
			}
		}
		out.Parts++
		batches = batches[1:]
	}
	if len(written) == 0 {
		return nil, &queue.Failure{Code: "no_questions", Message: "No question could be written."}
	}
	// A set written again keeps only what the student changed or added.
	never := func(string, string) bool { return false }
	if err := us.ReplacePastQuestions(ctx, exam.ID, written, never); errors.Is(err, store.ErrNotFound) {
		return nil, gone
	} else if err != nil {
		return nil, err
	}
	out.Questions = len(written)
	return json.Marshal(out)
}

// predictBatches cuts a mix into the batches its runs write, at most size
// questions each, the groups spread evenly over them.
func predictBatches(mix map[string]int, size int) []map[string]int {
	all := total(mix)
	if all == 0 {
		return nil
	}
	out := make([]map[string]int, (all+size-1)/size)
	for i := range out {
		out[i] = map[string]int{}
	}
	// Dealt in turn, group after group: the runs differ by one question at
	// most, and each group by one at most between runs.
	k := 0
	for _, g := range predictGroups {
		for range mix[g] {
			out[k%len(out)][g]++
			k++
		}
	}
	return out
}

func total(m map[string]int) int {
	n := 0
	for _, g := range predictGroups {
		n += m[g]
	}
	return n
}

// halveBatch cuts a batch in two, by its questions.
func halveBatch(batch map[string]int) []map[string]int {
	if total(batch) < 2 {
		return nil
	}
	first, second := map[string]int{}, map[string]int{}
	i := 0
	for _, g := range predictGroups {
		for range batch[g] {
			if i%2 == 0 {
				first[g]++
			} else {
				second[g]++
			}
			i++
		}
	}
	return []map[string]int{first, second}
}

// groupWords names a group's kinds to the model.
var groupWords = map[string]string{
	"choice": "choice",
	"ox":     "ox (true or false)",
	"short":  "short or blank",
	"essay":  "essay",
	"code":   "code_output or code",
}

// predictAsk is the plan of one run: what to write, and what was written.
func predictAsk(batch map[string]int, written []store.PastQuestion) string {
	var b strings.Builder
	b.WriteString("=== write now ===\n")
	fmt.Fprintf(&b, "Write exactly %d questions:", total(batch))
	for _, g := range predictGroups {
		if batch[g] > 0 {
			fmt.Fprintf(&b, " %d %s;", batch[g], groupWords[g])
		}
	}
	b.WriteString("\n")
	if len(written) > 0 {
		b.WriteString("Written already for this set (test other points):\n")
		for i, q := range written {
			body := strings.Join(strings.Fields(q.Body), " ")
			if utf8.RuneCountInString(body) > 120 {
				body = string([]rune(body)[:120]) + "…"
			}
			fmt.Fprintf(&b, "%d. [%s] %s: %s\n", i+1, q.Kind, q.Topic, body)
		}
	}
	b.WriteString("=== end of write now ===")
	return b.String()
}

// checkPredicted tells a run what is wrong with the questions it wrote: their
// number or kinds against the batch, a choice question whose answer names no
// choice, a true-or-false one answered neither O nor X.
func checkPredicted(list []predictWritten, batch map[string]int) error {
	got := map[string]int{}
	for i, q := range list {
		got[predictGroupOf(q.Kind)]++
		switch {
		case strings.TrimSpace(q.Body) == "" || strings.TrimSpace(q.Answer) == "":
			return fmt.Errorf("question %d has no body or no answer", i+1)
		case q.Kind == "choice" && len(q.Choices) < 2:
			return fmt.Errorf("question %d is a choice question with fewer than two choices", i+1)
		case q.Kind == "choice":
			if _, ok := choiceSet(q.Answer, q.Choices); !ok {
				return fmt.Errorf("the answer of question %d does not name its choices by number", i+1)
			}
		case q.Kind == "ox" && oxOf(q.Answer) == 0:
			return fmt.Errorf("the answer of question %d is neither O nor X", i+1)
		}
	}
	for _, g := range predictGroups {
		if got[g] != batch[g] {
			return fmt.Errorf("the plan asks for %d %s questions and you wrote %d; write exactly what the plan asks for", batch[g], groupWords[g], got[g])
		}
	}
	return nil
}

// question turns what a run wrote into a question numbered n: its pages and
// past questions by their marks (only those given), the marks in its
// explanation as the student reads them ("자료명 p.3").
func (src *predictSources) question(w predictWritten, n int) (store.PastQuestion, bool) {
	refs := citedRefs(strings.Join(w.Refs, " ")+" "+w.Explanation, src.refs)
	explanation := refCitation.ReplaceAllStringFunc(w.Explanation, func(mark string) string {
		for _, r := range citedRefs(mark, src.refs) {
			if r.Page == 0 {
				return "(" + r.Name + ")"
			}
			return fmt.Sprintf("(%s p.%d)", r.Name, r.Page)
		}
		return ""
	})
	similar := []store.PastSimilar{}
	for _, tag := range w.Similar {
		if p, ok := src.past[strings.Trim(strings.TrimSpace(tag), "[]")]; ok && !slices.Contains(similar, p) && len(similar) < predictSimilar {
			similar = append(similar, p)
		}
	}
	q, err := cleanPastQuestion(store.PastQuestion{Number: strconv.Itoa(n), Kind: w.Kind, Topic: w.Topic, Points: w.Points, Body: w.Body,
		Choices: w.Choices, Answer: w.Answer, Explanation: explanation}, 0, 0)
	if err != nil {
		return store.PastQuestion{}, false
	}
	q.Refs, q.Similar = refs, similar
	if q.Refs == nil {
		q.Refs = []store.ChatRef{}
	}
	return q, true
}

// predictSources gathers what every run of a set is given.
func (s *Service) predictSources(ctx context.Context, us *store.UserStore, exam store.PastExam, plan PredictPlan) (*predictSources, error) {
	course, err := us.Course(ctx, exam.CourseID)
	if err != nil {
		return nil, err
	}
	weeks, err := us.Weeks(ctx, exam.CourseID)
	if err != nil {
		return nil, err
	}
	materials, err := us.Materials(ctx, exam.CourseID)
	if err != nil {
		return nil, err
	}
	// The scope as it is now: materials deleted since are left out.
	var scope []int64
	for _, id := range plan.MaterialIDs {
		if slices.ContainsFunc(materials, func(m store.Material) bool { return m.ID == id }) {
			scope = append(scope, id)
		}
	}
	if len(scope) == 0 {
		return nil, &queue.Failure{Code: "past_scope_missing", Message: "The materials of this set's scope no longer exist."}
	}
	standings, err := us.PastStandings(ctx, exam.CourseID)
	if err != nil {
		return nil, err
	}
	past := predictPast(standings, predictPastTokens)

	// The search: the topics of the scope's weeks and those the past exams
	// ask most, then the words of their questions.
	var topics []string
	type weekTopic struct {
		Week  int    `json:"week"`
		Topic string `json:"topic"`
	}
	scopeWeeks := []weekTopic{}
	for _, w := range weeks {
		if slices.Contains(plan.Weeks, w.Week) {
			scopeWeeks = append(scopeWeeks, weekTopic{w.Week, cleanName(w.Topic, 80)})
			topics = append(topics, w.Topic)
		}
	}
	topics = append(topics, past.topics...)
	terms := search.Terms(strings.Join(topics, "\n")+"\n"+past.words, 32)
	if err := us.IndexCourse(ctx, exam.CourseID); err != nil {
		return nil, err
	}
	pages, err := us.ScopePages(ctx, exam.CourseID, scope)
	if err != nil {
		return nil, err
	}
	var ranked []store.SearchHit
	if len(terms) > 0 {
		if ranked, err = us.SearchScope(ctx, exam.CourseID, scope, search.Match(terms), predictCandidates); err != nil {
			return nil, err
		}
	}
	excerpts, refs := predictExcerpts(scope, pages, ranked, terms, predictExcerptTokens)
	remarks, err := us.Remarks(ctx, exam.CourseID)
	if err != nil {
		return nil, err
	}
	said, saidRefs := predictRemarks(scope, remarks, predictRemarkTokens)
	for _, r := range saidRefs {
		if !hasRef(refs, r) {
			refs = append(refs, r)
		}
	}
	// How the exam is set always; with Weak, also how well the student knows
	// the concepts and what they keep getting wrong, those of the scope first.
	kinds := []string{"exam", "other"}
	if plan.Weak {
		kinds = append(kinds, "concept", "mistake")
	}
	memory, err := s.memory(ctx, us, exam.CourseID, strings.Join(topics, "\n"), memoryPromptChars, kinds...)
	if err != nil {
		return nil, err
	}

	examWord := map[string]string{"midterm": "midterm (중간고사)", "final": "final (기말고사)", "quiz": "quiz"}[exam.Kind]
	heading, _ := json.Marshal(map[string]any{"course": course.Name, "exam": cmp.Or(examWord, "an exam"), "difficulty": plan.Difficulty,
		"scope_weeks": scopeWeeks, "questions_in_set": plan.Count, "weak_concepts_first": plan.Weak})
	var b strings.Builder
	b.Write(heading)
	b.WriteString("\n\n")
	b.WriteString(past.text)
	b.WriteString("\n\n")
	if excerpts == "" {
		b.WriteString("The materials of the scope have no text to give.")
	} else {
		b.WriteString(excerpts)
	}
	if said != "" {
		b.WriteString("\n\n")
		b.WriteString(said)
	}
	if memory != "" {
		b.WriteString("\n\n")
		b.WriteString(memory)
	}
	b.WriteString("\n\n")
	return &predictSources{text: b.String(), refs: refs, past: past.byMark}, nil
}

// predictPastOf is what a run is given of the course's past exams.
type predictPastOf struct {
	text   string
	byMark map[string]store.PastSimilar // P<question id>
	// topics are the topics asked most, the most first; words the text of
	// the questions given, for the search.
	topics []string
	words  string
}

// predictPast writes the course's past exams (not generated sets) for a run:
// a summary of all their questions, then sample questions within budget
// tokens, one of each set in turn, the newest set first.
func predictPast(standings []store.PastStanding, budget int) predictPastOf {
	out := predictPastOf{byMark: map[string]store.PastSimilar{}}
	var bySet [][]store.PastStanding
	at := map[int64]int{}
	kinds := map[string]int{}
	points := map[string][]float64{}
	topicCount := map[string]int{}
	questions := 0
	for _, st := range standings {
		if st.Exam.Origin == store.PastGenerated {
			continue
		}
		i, ok := at[st.Exam.ID]
		if !ok {
			i = len(bySet)
			at[st.Exam.ID] = i
			bySet = append(bySet, nil)
		}
		bySet[i] = append(bySet[i], st)
		questions++
		kinds[st.Kind]++
		if st.Points > 0 {
			points[st.Kind] = append(points[st.Kind], st.Points)
		}
		if t := strings.TrimSpace(st.Topic); t != "" {
			topicCount[t]++
		}
	}
	if questions == 0 {
		out.text = "=== past exams ===\nThe course has no past exams yet.\n=== end of past exams ==="
		return out
	}
	var b strings.Builder
	fmt.Fprintf(&b, "=== past exams ===\n%d past exams, %d questions.\nKinds:", len(bySet), questions)
	for _, k := range pastQuestionKinds {
		if kinds[k] == 0 {
			continue
		}
		fmt.Fprintf(&b, " %s %d (%d%%)", k, kinds[k], kinds[k]*100/questions)
		if p := points[k]; len(p) > 0 {
			slices.Sort(p)
			fmt.Fprintf(&b, " usually %g points", p[len(p)/2])
		}
		b.WriteString(";")
	}
	for t := range topicCount {
		out.topics = append(out.topics, t)
	}
	slices.SortFunc(out.topics, func(a, b string) int { return cmp.Or(topicCount[b]-topicCount[a], strings.Compare(a, b)) })
	if len(out.topics) > 0 {
		b.WriteString("\nTopics asked most:")
		for _, t := range out.topics[:min(15, len(out.topics))] {
			fmt.Fprintf(&b, " %s (%d);", t, topicCount[t])
		}
	}
	b.WriteString("\n\nSample questions:\n")
	used := llm.EstimateTokens(b.String())
	var words strings.Builder
	for round := 0; ; round++ {
		more := false
		for _, set := range bySet {
			if round >= len(set) {
				continue
			}
			more = true
			st := set[round]
			label := PastLabel(st.Exam)
			mark := fmt.Sprintf("P%d", st.ID)
			var q strings.Builder
			fmt.Fprintf(&q, "[%s] %s %s번 · %s", mark, label, cmp.Or(st.Number, strconv.Itoa(st.Position)), st.Kind)
			if st.Points > 0 {
				fmt.Fprintf(&q, " · %g점", st.Points)
			}
			if st.Topic != "" {
				fmt.Fprintf(&q, " · %s", st.Topic)
			}
			q.WriteString("\n")
			q.WriteString(cutTokens(st.Body, predictSampleTokens))
			for i, c := range st.Choices {
				fmt.Fprintf(&q, "\n(%d) %s", i+1, cutTokens(c, 60))
			}
			if st.Answer != "" {
				fmt.Fprintf(&q, "\nanswer: %s", cutTokens(st.Answer, 80))
			}
			q.WriteString("\n\n")
			cost := llm.EstimateTokens(q.String())
			if used+cost > budget {
				continue
			}
			used += cost
			b.WriteString(q.String())
			words.WriteString(st.Body + "\n")
			out.byMark[mark] = store.PastSimilar{ExamID: st.Exam.ID, QuestionID: st.ID, Label: label, Number: cmp.Or(st.Number, strconv.Itoa(st.Position))}
		}
		if !more {
			break
		}
	}
	b.WriteString("=== end of past exams ===")
	out.text, out.words = b.String(), words.String()
	return out
}

// cutTokens is text cut to about budget estimated tokens, marked "…" where
// it was cut.
func cutTokens(text string, budget int) string {
	text = strings.TrimSpace(text)
	tokens := llm.EstimateTokens(text)
	if tokens <= budget {
		return text
	}
	runes := []rune(text)
	return strings.TrimSpace(string(runes[:len(runes)*budget/tokens])) + "…"
}

// sourceRank is the order of the sources of a page among the excerpts.
var sourceRank = map[string]int{store.SearchMaterial: 0, store.SearchNote: 1, store.SearchTranscript: 2}

// predictExcerpts picks the excerpts of the scope's materials a run is
// given, within budget tokens with their markers: of each material in turn,
// the pages the search ranked first, then what the professor said on its
// pages, its lecture note and its text, each spread over the material. They
// are written in the order of scope, by page.
func predictExcerpts(scope []int64, pages, ranked []store.SearchHit, terms []search.Term, budget int) (string, []store.ChatRef) {
	type key struct {
		material int64
		source   string
		page     int
	}
	text := map[key]store.SearchHit{}
	for _, p := range pages {
		k := key{p.MaterialID, p.Source, p.Page}
		if h, ok := text[k]; ok {
			// A text file's pieces share page 0.
			h.Text += "\n" + p.Text
			text[k] = h
			continue
		}
		text[k] = p
	}
	queue := map[int64][]key{}
	seen := map[key]bool{}
	push := func(k key) {
		if _, ok := text[k]; ok && !seen[k] {
			seen[k] = true
			queue[k.material] = append(queue[k.material], k)
		}
	}
	for _, h := range ranked {
		push(key{h.MaterialID, h.Source, h.Page})
	}
	for _, source := range []string{store.SearchTranscript, store.SearchNote, store.SearchMaterial} {
		for _, id := range scope {
			var of []key
			for _, p := range pages {
				if p.MaterialID == id && p.Source == source {
					of = append(of, key{id, source, p.Page})
				}
			}
			for _, i := range spread(len(of)) {
				push(of[i])
			}
		}
	}

	const head = "Excerpts of the materials of the exam's scope:\n\n"
	const end = "\n=== end of excerpt ===\n\n"
	used := llm.EstimateTokens(head)
	type chosen struct {
		k    key
		open string
		text string
	}
	var picked []chosen
	for more := true; more && used < budget; {
		more = false
		for _, id := range scope {
			if len(queue[id]) == 0 {
				continue
			}
			k := queue[id][0]
			queue[id] = queue[id][1:]
			more = true
			h := text[k]
			ref := store.ChatRef{MaterialID: h.MaterialID, Name: h.Material, Page: h.Page, Source: h.Source}
			open := fmt.Sprintf("=== excerpt %s: %q, %s, %s ===\n", refMark(ref), h.Material, pageWords(h.Page), excerptSources[h.Source])
			room := min(predictExcerpt, budget-used-llm.EstimateTokens(open)-llm.EstimateTokens(end))
			if room < 80 {
				continue
			}
			body := search.Excerpt(h.Text, terms, room)
			if strings.TrimSpace(body) == "" {
				continue
			}
			used += llm.EstimateTokens(open) + llm.EstimateTokens(body) + llm.EstimateTokens(end)
			picked = append(picked, chosen{k, open, body})
		}
	}
	if len(picked) == 0 {
		return "", nil
	}
	slices.SortStableFunc(picked, func(a, b chosen) int {
		return cmp.Or(slices.Index(scope, a.k.material)-slices.Index(scope, b.k.material), a.k.page-b.k.page, sourceRank[a.k.source]-sourceRank[b.k.source])
	})
	var b strings.Builder
	b.WriteString(head)
	var refs []store.ChatRef
	for _, c := range picked {
		b.WriteString(c.open)
		b.WriteString(c.text)
		b.WriteString(end)
		h := text[c.k]
		if ref := (store.ChatRef{MaterialID: h.MaterialID, Name: h.Material, Page: h.Page, Source: h.Source}); !hasRef(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return strings.TrimSuffix(b.String(), "\n"), refs
}

// spread is the indexes 0 to n-1 in an order that covers the range evenly
// early: 0, n/2, n/4, 3n/4, ...
func spread(n int) []int {
	out := make([]int, 0, n)
	seen := make([]bool, n)
	for step := max(n, 1); ; step /= 2 {
		for i := 0; i < n; i += step {
			if !seen[i] {
				seen[i] = true
				out = append(out, i)
			}
		}
		if step == 1 {
			return out
		}
	}
}

// stressed is what a professor says of what matters for the exam.
var stressed = regexp.MustCompile(`중요|시험|꼭|반드시|외우|외워|기억|나온다|나와요|나옵니다|출제|강조|주의`)

// predictRemarks writes what the professor said in class on the scope's
// pages that the materials do not have, within budget tokens: what they
// stressed first, then the rest in order, each marked with its page.
func predictRemarks(scope []int64, remarks []store.Remark, budget int) (string, []store.ChatRef) {
	var on []store.Remark
	for _, r := range remarks {
		if slices.Contains(scope, r.MaterialID) && strings.TrimSpace(r.Text) != "" {
			on = append(on, r)
		}
	}
	slices.SortStableFunc(on, func(a, b store.Remark) int {
		sa, sb := stressed.MatchString(a.Text), stressed.MatchString(b.Text)
		switch {
		case sa && !sb:
			return -1
		case sb && !sa:
			return 1
		}
		return 0
	})
	const head = "=== the professor in class, not in the materials ===\n"
	const end = "=== end of the professor in class ==="
	used := llm.EstimateTokens(head + end)
	var b strings.Builder
	var refs []store.ChatRef
	for _, r := range on {
		ref := store.ChatRef{MaterialID: r.MaterialID, Name: r.MaterialName, Page: r.Page, Source: store.SearchTranscript}
		line := refMark(ref) + " " + cutTokens(r.Text, 200) + "\n"
		cost := llm.EstimateTokens(line)
		if used+cost > budget {
			continue
		}
		used += cost
		b.WriteString(line)
		if !hasRef(refs, ref) {
			refs = append(refs, ref)
		}
	}
	if b.Len() == 0 {
		return "", nil
	}
	return head + b.String() + end, refs
}
