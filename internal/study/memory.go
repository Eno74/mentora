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

// Memory is what the student wants the models to keep in mind, one short
// sentence at a time, for every course or for one: how lecture notes are
// written (note_rule), how the exam is made (exam: "자료 밖 내용도 시험에
// 나옴"), any other preference (other). The memories that are on go with
// every lecture note, transcript placement, chat answer and syllabus reading
// of their course; a course's own come first and win over those for every
// course.
//
// The app also proposes memories: what the student asks a chat to keep in
// mind, what a professor says in a transcript about off-material questions
// (both found by their words, without a model), and what a model notices in a
// lecture note or transcript job that runs anyway. A proposal is a suggestion
// until the student accepts it; nothing is remembered on its own.

// Bounds of memories.
const (
	MaxMemoryText = 500 // characters of one memory

	memoryPromptChars    = 6_000 // characters of memory given to a model at most
	maxSuggestionText    = 300
	transcriptSuggestion = 2 // suggestions found by words in one transcript at most
)

// Kinds of memory.
var memoryKinds = []string{"note_rule", "exam", "other"}

var memoryLabels = map[string]string{"note_rule": "note rule", "exam": "exam", "other": "preference"}

// The block a model is given its memory in.
const (
	memoryStart = "=== memory ==="
	memoryEnd   = "=== end of memory ==="
)

// memoryRule tells a model what the memory block is.
const memoryRule = `The student's memory may come with the task, between "` + memoryStart + `" and "` + memoryEnd + `": what the student asked to keep in mind, in their own words, for this course and for every course. Where the two disagree, this course's memory wins.`

// MemoryInput is a memory as the student writes or changes it.
type MemoryInput struct {
	CourseID int64 // 0: every course
	Kind     string
	Text     string
	Enabled  bool
}

func checkMemory(in MemoryInput) (store.Memory, error) {
	text := strings.Join(strings.Fields(cleanText(in.Text, MaxMemoryText+1)), " ")
	switch {
	case !slices.Contains(memoryKinds, in.Kind):
		return store.Memory{}, problem(http.StatusBadRequest, "invalid_memory", "A memory is a note rule, about the exam, or another preference.")
	case text == "":
		return store.Memory{}, problem(http.StatusBadRequest, "empty_memory", "Write the memory.")
	case utf8.RuneCountInString(text) > MaxMemoryText:
		return store.Memory{}, problem(http.StatusBadRequest, "memory_too_long", "A memory may be at most %d characters.", MaxMemoryText)
	}
	return store.Memory{CourseID: in.CourseID, Kind: in.Kind, Text: text, Enabled: in.Enabled}, nil
}

// Memories lists the memories and the suggestions for every course
// (courseID 0) or for one of the user's courses.
func (s *Service) Memories(ctx context.Context, us *store.UserStore, courseID int64) ([]store.Memory, []store.MemorySuggestion, error) {
	memories, err := us.Memories(ctx, courseID)
	if err != nil {
		return nil, nil, storeError(err)
	}
	suggestions, err := us.Suggestions(ctx, courseID)
	if err != nil {
		return nil, nil, storeError(err)
	}
	return memories, suggestions, nil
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

// AcceptSuggestion makes one of the user's suggestions a memory, as the
// student may have changed it (in.Enabled is ignored: an accepted memory is on).
func (s *Service) AcceptSuggestion(ctx context.Context, us *store.UserStore, id int64, in MemoryInput) (store.Memory, error) {
	in.Enabled = true
	m, err := checkMemory(in)
	if err != nil {
		return store.Memory{}, err
	}
	m, err = us.AcceptSuggestion(ctx, id, m)
	return m, storeError(err)
}

// DismissSuggestion deletes one of the user's suggestions.
func (s *Service) DismissSuggestion(ctx context.Context, us *store.UserStore, id int64) error {
	return storeError(us.DeleteSuggestion(ctx, id))
}

// memory returns the memories of kinds that are on for a course as a model is
// given them, or "" when there are none.
func (s *Service) memory(ctx context.Context, us *store.UserStore, courseID int64, kinds ...string) (string, error) {
	list, err := us.ActiveMemories(ctx, courseID)
	if err != nil {
		return "", err
	}
	return memoryBlock(list, kinds), nil
}

// memoryBlock writes the memories of kinds in list (a course's first, as
// ActiveMemories gives them) for a model, up to memoryPromptChars: the
// course's own are the last to be left out.
func memoryBlock(list []store.Memory, kinds []string) string {
	var b strings.Builder
	heading := ""
	used, left := 0, 0
	for _, m := range list {
		if !slices.Contains(kinds, m.Kind) {
			continue
		}
		line := fmt.Sprintf("- [%s] %s\n", memoryLabels[m.Kind], m.Text)
		if used += utf8.RuneCountInString(line); used > memoryPromptChars {
			left++
			continue
		}
		h := "This course:\n"
		if m.CourseID == 0 {
			h = "Every course:\n"
		}
		if h != heading {
			heading = h
			b.WriteString(h)
		}
		b.WriteString(line)
	}
	if b.Len() == 0 {
		return ""
	}
	if left > 0 {
		fmt.Fprintf(&b, "(%d more memories are not given here.)\n", left)
	}
	return memoryStart + "\n" + b.String() + memoryEnd
}

// suggest keeps a suggestion unless the same is remembered or proposed
// already. A failure is logged and otherwise ignored: a suggestion is never
// worth failing the work it was found in.
func (s *Service) suggest(ctx context.Context, us *store.UserStore, sg store.MemorySuggestion) (store.MemorySuggestion, bool) {
	sg.Text = strings.Join(strings.Fields(cleanText(sg.Text, maxSuggestionText)), " ")
	sg.Origin = cleanName(sg.Origin, 200)
	if sg.Text == "" {
		return store.MemorySuggestion{}, false
	}
	out, added, err := us.AddSuggestion(context.WithoutCancel(ctx), sg)
	if err != nil {
		log.Printf("study: user %d: keep a memory suggestion: %v", us.UserID(), err)
		return store.MemorySuggestion{}, false
	}
	return out, added
}

var (
	sentence = regexp.MustCompile(`[^.!?。\n]+[.!?。]*`)
	// A student asking to keep something in mind: "기억해 줘", "remember", or
	// "앞으로/항상 … 해 줘".
	rememberTalk = regexp.MustCompile(`기억해|기억하고|(?i:\bremember\b|\bfrom now on\b)`)
	fromNowOn    = regexp.MustCompile(`앞으로|항상|매번|언제나|(?i:\balways\b)`)
	requestEnd   = regexp.MustCompile(`(줘|줘요|주세요|줄래|주라|줬으면|마|마세요|말아|말아줘|해라|할\s*것|부탁해|바래|바랍니다)\s*[.!?~]*$`)
	noteTalk     = regexp.MustCompile(`노트|필기`)
	// Talk about the exam.
	examTalk = regexp.MustCompile(`시험|중간고사|기말고사|출제|기출|퀴즈|외워|외우세요|외울|암기|(?i:\bexams?\b|\bquiz|\bmidterms?\b)`)
	// A professor on questions about what the material does not have.
	offMaterialTalk = regexp.MustCompile(`자료\s*밖|(자료|교재|교과서|슬라이드|피피티|(?i:ppt)|강의안|책|프린트)(에|엔|에는|에서는)?\s*(없|안\s*나|나오지\s*않|안\s*들어)|수업\s*(시간)?에\s*(말한|말했던|설명한|얘기한|이야기한|한\s*말|한\s*얘기)|말로\s*(만\s*)?(한|설명한|했던)|필기한`)
)

// memoryKind guesses what a sentence to remember is about.
func memoryKind(text string) string {
	switch {
	case noteTalk.MatchString(text):
		return "note_rule"
	case examTalk.MatchString(text):
		return "exam"
	}
	return "other"
}

// chatRemember returns the sentence of a question in which the student asks
// to keep something in mind, if there is one.
func chatRemember(question string) (string, bool) {
	for _, s := range sentence.FindAllString(question, -1) {
		s = strings.TrimSpace(s)
		if rememberTalk.MatchString(s) || (fromNowOn.MatchString(s) && requestEnd.MatchString(s)) {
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
			s = strings.TrimSpace(around(s, loc, maxSuggestionText/2-20))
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
