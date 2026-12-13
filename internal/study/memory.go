package study

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"harness/internal/study/store"
)

// Memory is what the models are given about the student, one short sentence
// at a time, for every course or for one (migrations/032_memory_auto.sql):
// for every course who they are (profile), how they like explanations
// (style) and how they study (habit); for a course how well they know each
// concept (concept, with a level), what they keep getting wrong (mistake) and
// how the professor sets the exam (exam); for either how lecture notes are
// written (note_rule) and anything else (other). The memories that are on go
// with every chat answer, lecture note, past exam marking, transcript
// placement and syllabus reading of their course, the course's own first, up
// to a length; a course's own win over those for every course.
//
// The student writes and changes memories themselves, and locks the ones the
// AI must leave alone. The AI keeps the rest by itself (memory_auto.go):
// after a conversation with the tutor ends and after past exam answers are
// marked, in the background, and at once when the student asks a chat to
// remember or forget something. The student can turn that off.

// Bounds of memories.
const (
	MaxMemoryText    = 500 // characters of one memory
	maxMemoryConcept = 80  // characters of a concept's name

	memoryPromptChars = 6_000 // characters of memory given to a lecture note, transcript or syllabus model at most
	chatMemoryChars   = 2_500 // given with a chat answer
	gradeMemoryChars  = 1_500 // given with a past exam marking

	// transcriptRemarks is how many remarks found by words in one transcript
	// become memories at most.
	transcriptRemarks = 2
	maxRemarkText     = 300
)

// Kinds of memory, those for every course first; each says what it holds.
var memoryKinds = []string{"profile", "style", "habit", "note_rule", "other", "concept", "mistake", "exam"}

// courseKinds are the kinds that are about one course only.
var courseKinds = []string{"concept", "mistake", "exam"}

// memoryLevels are how well a concept is understood.
var memoryLevels = []string{"known", "confused", "unknown"}

var memoryLabels = map[string]string{
	"profile": "profile", "style": "explanations", "habit": "study habit", "note_rule": "note rule", "other": "preference",
	"concept": "concept", "mistake": "mistake", "exam": "exam",
}

// The block a model is given its memory in.
const (
	memoryStart = "=== memory ==="
	memoryEnd   = "=== end of memory ==="
)

// memoryRule tells a model what the memory block is.
const memoryRule = `The student's memory may come with the task, between "` + memoryStart + `" and "` + memoryEnd + `": what the app knows about the student and what they asked to keep in mind, for this course and for every course: who they are, how they like explanations, how they study, and for this course how well they know each concept (known, confused or unknown), the mistakes they keep making and how the exam is set. Where the two disagree, this course's memory wins.`

// MemoryInput is a memory as the student writes or changes it.
type MemoryInput struct {
	CourseID int64 // 0: every course
	Kind     string
	Concept  string
	Level    string
	Text     string
	Enabled  bool
	Locked   bool
}

var errInvalidMemory = problem(http.StatusBadRequest, "invalid_memory", "Pick what the memory is about.")

// checkMemory cleans a memory and refuses one that cannot be kept: a kind
// that is not one, a course kind for every course, a level of anything but a
// concept, no text or too long a text.
func checkMemory(in MemoryInput) (store.Memory, error) {
	text := oneLine(cleanText(in.Text, MaxMemoryText+1))
	concept := oneLine(cleanText(in.Concept, maxMemoryConcept))
	switch {
	case !slices.Contains(memoryKinds, in.Kind), in.CourseID == 0 && slices.Contains(courseKinds, in.Kind):
		return store.Memory{}, errInvalidMemory
	case in.Level != "" && (in.Kind != "concept" || !slices.Contains(memoryLevels, in.Level)):
		return store.Memory{}, errInvalidMemory
	case text == "":
		return store.Memory{}, problem(http.StatusBadRequest, "empty_memory", "Write the memory.")
	case utf8.RuneCountInString(text) > MaxMemoryText:
		return store.Memory{}, problem(http.StatusBadRequest, "memory_too_long", "A memory may be at most %d characters.", MaxMemoryText)
	}
	if in.Kind != "concept" && in.Kind != "mistake" {
		concept = ""
	}
	return store.Memory{CourseID: in.CourseID, Kind: in.Kind, Concept: concept, Level: in.Level, Text: text, Enabled: in.Enabled, Locked: in.Locked}, nil
}

// MemoryView is the memory of every course (courseID 0) or of one course as
// its page shows it: the memories, whether the AI keeps them by itself, and
// its latest changes.
type MemoryView struct {
	Memories []store.Memory
	Auto     bool
	Recent   []store.MemoryChange
}

// memoryRecent is how many of the AI's latest changes the memory page shows.
const memoryRecent = 30

// Memories reads the memory for every course (courseID 0) or of one of the
// user's courses.
func (s *Service) Memories(ctx context.Context, us *store.UserStore, courseID int64) (MemoryView, error) {
	memories, err := us.Memories(ctx, courseID)
	if err != nil {
		return MemoryView{}, storeError(err)
	}
	state, err := us.MemoryState(ctx)
	if err != nil {
		return MemoryView{}, err
	}
	recent, err := us.MemoryLog(ctx, courseID, memoryRecent)
	if err != nil {
		return MemoryView{}, storeError(err)
	}
	return MemoryView{Memories: memories, Auto: state.Auto, Recent: recent}, nil
}

// AddMemory keeps a memory the student wrote.
func (s *Service) AddMemory(ctx context.Context, us *store.UserStore, in MemoryInput) (store.Memory, error) {
	m, err := checkMemory(in)
	if err != nil {
		return store.Memory{}, err
	}
	m.Source = "user"
	m, err = us.AddMemory(ctx, m)
	return m, storeError(err)
}

// UpdateMemory changes one of the user's memories.
func (s *Service) UpdateMemory(ctx context.Context, us *store.UserStore, id int64, in MemoryInput) (store.Memory, error) {
	m, err := checkMemory(in)
	if err != nil {
		return store.Memory{}, err
	}
	m, err = us.UpdateMemory(ctx, id, m)
	return m, storeError(err)
}

// DeleteMemory removes one of the user's memories.
func (s *Service) DeleteMemory(ctx context.Context, us *store.UserStore, id int64) error {
	return storeError(us.DeleteMemory(ctx, id))
}

// SetMemoryAuto turns the AI's keeping of the user's memory on or off. A
// request in a chat to remember or forget is done either way.
func (s *Service) SetMemoryAuto(ctx context.Context, us *store.UserStore, on bool) error {
	return us.SetMemoryAuto(ctx, on)
}

// memory returns the memories of kinds that are on for a course as a model is
// given them, up to budget characters, or "" when there are none. focus is
// what the model reads with it: the concepts and mistakes it names come
// before the others.
func (s *Service) memory(ctx context.Context, us *store.UserStore, courseID int64, focus string, budget int, kinds ...string) (string, error) {
	list, err := us.ActiveMemories(ctx, courseID)
	if err != nil {
		return "", err
	}
	return memoryBlock(list, kinds, focus, budget), nil
}

// memoryRank orders memories for a model: the course's own rules and
// facts, then the concepts and mistakes the focus names, then those for every
// course, then the course's other mistakes and concepts it does not know,
// then the concepts it knows.
func memoryRank(m store.Memory, focus string) int {
	switch {
	case m.Kind != "concept" && m.Kind != "mistake":
		if m.CourseID != 0 {
			return 0
		}
		return 2
	case focus != "" && mentions(focus, m.Concept):
		return 1
	case m.Level == "known":
		return 4
	}
	return 3
}

// mentions reports whether text (lower case) names a concept: its name, or
// the other name it gives in brackets ("가상 함수 (virtual function)").
func mentions(text, concept string) bool {
	concept = strings.ToLower(concept)
	names := []string{concept}
	if open := strings.IndexAny(concept, "(（"); open > 0 {
		inner := strings.TrimRight(concept[open:], ")） ")
		inner = strings.TrimLeft(inner, "(（ ")
		names = []string{concept[:open], inner}
	}
	for _, n := range names {
		if n = strings.Join(strings.Fields(n), " "); utf8.RuneCountInString(n) >= 2 && strings.Contains(text, n) {
			return true
		}
	}
	return false
}

// memoryLine is one memory as a model reads it.
func memoryLine(m store.Memory) string {
	label := memoryLabels[m.Kind]
	switch {
	case m.Concept != "" && m.Level != "":
		label += ": " + m.Concept + " — " + m.Level
	case m.Concept != "":
		label += ": " + m.Concept
	}
	return fmt.Sprintf("- [%s] %s\n", label, m.Text)
}

// memoryBlock writes the memories of kinds in list (a course's first, as
// ActiveMemories gives them) for a model, as many as budget characters hold,
// in memoryRank's order: the course's own and those for every course apart.
func memoryBlock(list []store.Memory, kinds []string, focus string, budget int) string {
	focus = strings.Join(strings.Fields(strings.ToLower(focus)), " ")
	var chosen []store.Memory
	for _, m := range list {
		if slices.Contains(kinds, m.Kind) {
			chosen = append(chosen, m)
		}
	}
	// Stable: in a rank, the order of list (oldest first), but the concepts
	// and mistakes last seen first.
	slices.SortStableFunc(chosen, func(a, b store.Memory) int {
		ra, rb := memoryRank(a, focus), memoryRank(b, focus)
		if ra != rb {
			return ra - rb
		}
		if ra >= 1 && ra != 2 && a.UpdatedAt != b.UpdatedAt {
			if a.UpdatedAt > b.UpdatedAt {
				return -1
			}
			return 1
		}
		return 0
	})
	var course, every strings.Builder
	used, left := 0, 0
	for _, m := range chosen {
		line := memoryLine(m)
		if used+utf8.RuneCountInString(line) > budget {
			left++
			continue
		}
		used += utf8.RuneCountInString(line)
		if m.CourseID == 0 {
			every.WriteString(line)
		} else {
			course.WriteString(line)
		}
	}
	if course.Len()+every.Len() == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(memoryStart + "\n")
	if course.Len() > 0 {
		b.WriteString("This course:\n" + course.String())
	}
	if every.Len() > 0 {
		b.WriteString("Every course:\n" + every.String())
	}
	if left > 0 {
		fmt.Fprintf(&b, "(%d more memories are not given here.)\n", left)
	}
	return b.String() + memoryEnd
}

// noticeMemory keeps what a lecture note or transcript job found about the
// course's exam as a memory of the course, when the AI keeps the memory and
// no memory says the same. A failure is logged and otherwise ignored: it is
// never worth failing the work it was found in.
func (s *Service) noticeMemory(ctx context.Context, us *store.UserStore, courseID int64, source, text string) {
	text = oneLine(cleanText(text, maxRemarkText))
	if text == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	state, err := us.MemoryState(ctx)
	if err == nil && !state.Auto {
		return
	}
	if err == nil {
		_, err = us.ApplyMemory(ctx, courseID, []store.MemoryOp{{Op: "add", Memory: store.Memory{CourseID: courseID, Kind: "exam", Text: text, Source: source, Enabled: true}, From: store.MemoryFrom{Source: source}}})
	}
	if err != nil {
		log.Printf("study: user %d: keep what a %s job found about the exam: %v", us.UserID(), source, err)
	}
}

var (
	sentence = regexp.MustCompile(`[^.!?。\n]+[.!?。]*`)
	// A student asking to keep something in mind: "기억해 줘", "remember", or
	// "앞으로/항상 … 해 줘"; or to forget it.
	rememberTalk = regexp.MustCompile(`기억해|기억하고|(?i:\bremember\b|\bfrom now on\b)`)
	forgetTalk   = regexp.MustCompile(`잊어|잊고|잊어버려|기억에서\s*(지워|빼)|메모리에서\s*(지워|빼)|(?i:\bforget\b)`)
	fromNowOn    = regexp.MustCompile(`앞으로|항상|매번|언제나|(?i:\balways\b)`)
	requestEnd   = regexp.MustCompile(`(줘|줘요|주세요|줄래|주라|줬으면|마|마세요|말아|말아줘|해라|할\s*것|부탁해|바래|바랍니다)\s*[.!?~]*$`)
	// Talk about the exam.
	examTalk = regexp.MustCompile(`시험|중간고사|기말고사|출제|기출|퀴즈|외워|외우세요|외울|암기|(?i:\bexams?\b|\bquiz|\bmidterms?\b)`)
	// A professor on questions about what the material does not have.
	offMaterialTalk = regexp.MustCompile(`자료\s*밖|(자료|교재|교과서|슬라이드|피피티|(?i:ppt)|강의안|책|프린트)(에|엔|에는|에서는)?\s*(없|안\s*나|나오지\s*않|안\s*들어)|수업\s*(시간)?에\s*(말한|말했던|설명한|얘기한|이야기한|한\s*말|한\s*얘기)|말로\s*(만\s*)?(한|설명한|했던)|필기한`)
)

// memoryRequest returns the sentence of a question in which the student asks
// to keep something in mind or to forget it, if there is one.
func memoryRequest(question string) (string, bool) {
	for _, s := range sentence.FindAllString(question, -1) {
		s = strings.TrimSpace(s)
		if rememberTalk.MatchString(s) || forgetTalk.MatchString(s) || (fromNowOn.MatchString(s) && requestEnd.MatchString(s)) {
			return s, true
		}
	}
	return "", false
}

// offMaterialRemarks returns what paragraphs say about the exam asking what
// the material does not have: the sentence, or the words around it where
// speech recognition left no sentences. At most limit, in order.
func offMaterialRemarks(paragraphs []string, limit int) []string {
	var out []string
	for _, p := range paragraphs {
		for _, s := range sentence.FindAllString(p, -1) {
			loc := offMaterialTalk.FindStringIndex(s)
			if loc == nil || !examTalk.MatchString(s) {
				continue
			}
			s = strings.TrimSpace(around(s, loc, maxRemarkText/2-20))
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
			if len(out) == limit {
				return out
			}
		}
	}
	return out
}

// around cuts s to at most width characters before and after the bytes loc.
func around(s string, loc []int, width int) string {
	before, match, after := []rune(s[:loc[0]]), s[loc[0]:loc[1]], []rune(s[loc[1]:])
	cut := ""
	if len(before) > width {
		before, cut = before[len(before)-width:], "… "
	}
	tail := ""
	if len(after) > width {
		after, tail = after[:width], " …"
	}
	return cut + string(before) + match + string(after) + tail
}
