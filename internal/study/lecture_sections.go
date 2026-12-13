package study

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"harness/internal/agent"
	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/study/store"
)

// A lecture note of store.NoteFormatSections explains a handout instead of
// copying it (정리 노트 B안): in Korean with the original terms, section by
// section, each section a run of consecutive pages and one block of the note,
// so the note keeps its pages like any other. A first run reads the whole
// handout and plans the sections (NoteOutline); it also writes the overview,
// the note's first block, and the page to review before the exam, its last.
// Then the sections are written in runs of a few (SectionNote), with what the
// class transcripts say on their pages. Every fact ends with a chip of the
// page it comes from ([p.N]), which the lecture screen opens and follows, and
// the questions to test oneself have their answers folded (‖…‖).
//
// Versions made before stay as they were written (LectureNote), and are
// resumed and retried that way.

// Bounds of a lecture note written by sections.
const (
	// noteOutlineTokens caps the handout's text the planning run reads
	// (estimated); longer pages are shortened to fit.
	noteOutlineTokens = 60_000
	// noteRemarkTokens caps what a run is given of the class transcripts
	// (estimated), noteStressTokens what the planning run is given of what the
	// professor stressed, and noteRemarkChars one paragraph of them.
	noteRemarkTokens = 4_000
	noteStressTokens = 2_000
	noteRemarkChars  = 800
)

// Headings of the first and the last block.
const (
	overviewHeading = "### 이 강의 한눈에"
	closingHeading  = "### 시험 직전 한 장"
)

// sectionRules are the rules of SectionNote and NoteOutline on what a note
// written by sections may say and how.
const sectionRules = `Language: write in Korean, whatever the language of the handout. The first time an original term appears in a block, keep it in parentheses: 분해 시간(broken-down time). Never translate names of functions, types, commands, code or formulas. For a key definition the handout gives in another language, also keep its original sentence as a short quote: the exam may ask it in that language. Formulas between $ signs ($x^2$; $$…$$ on a line of its own), exact.

Page chips: end every sentence, list item or table cell that states something from the handout with the page it comes from, as [p.N] for one page or [p.N–M] for a stretch. The chip is how the student opens that page, so it must be the page that says it.

Faithful: write only what the handout and the professor say. Where a short standard fact the handout leaves out is needed to understand it, add it and mark it "(자료 밖 보충)". Never invent numbers, outputs, dates or facts about the exam. Leave out what is not content: logos, watermarks, a window's title bar, page numbers, the lecturer's contact line.

Bold: **bold** in the page text marks text that is bold in the original, which students treat as a sign of what the exam asks. Use ** only for such text, as it is bold in the original; never for your own words, labels or headings.

Folded answers: a question to test oneself is followed by its answer between ‖ and ‖, which the student sees only when they open it: "2026년의 tm_year 값은? ‖126‖". Prefer short answers, blanks to fill and predicting what code prints over yes/no.

No HTML. No images or links to them.`

// sectionMemoryRule is how a note written by sections follows the memory.
const sectionMemoryRule = memoryRule + ` The memory decides how this note is written wherever it speaks. A note rule (the language, the length, what to add or leave out, the form of the questions) replaces the rules above on that point. An exam memory says how the course's exam is made: shape 시험 포인트, 스스로 묻기 and 셀프 테스트 to it; when it names forms of questions (true or false, what code prints, why code does not compile, blanks in code), every section with such material asks at least one question in each of those forms. Only the rules on bold, covered text, page chips, blocks and writing only what the handout says always hold.`

// memoryReminder ends a task that comes with the student's memory.
const memoryReminder = "Remember the student's memory at the top of this message: its note rules decide how this note is written, and its exam memory the form of the questions.\n"

// SectionNote writes the sections of one part of a lecture handout. It has no
// tools: the part's pages, pictures and transcript are in the first message.
var SectionNote = agent.Kind{
	Name: "lecture_note_sections",
	System: `You write a study note of a lecture handout for a Korean university student, section by section. The student reads it next to the handout to understand the handout and to test themself; it explains, it does not copy.

The pages of this run are in the message, each between "=== page N ===" and "=== end of page N ===", with the pictures the pages show attached. The sections these pages were planned into may come before them, and what the professor said in class on them after them. Write the note for these pages and call ` + agent.SubmitTool + ` once.

` + untrusted + `

Blocks:
- One block per planned section, from and to its pages, in page order. Split a section into two blocks only where it covers two topics. Without a plan, a block is a run of consecutive pages on one topic.
- Every page of this run is in a block or, only if it holds nothing to study (a blank page, a closing "thank you" page, a cover or an agenda that only lists the topics), in skipped with the reason.

A block has these parts, in this order. Leave out a part that has nothing to say; never write a heading with nothing under it.
1. "### " and the section's title in Korean.
2. A table "| 단서 | 정리 |". Each row: on the left a short question a student asks about one point of these pages; on the right the answer, explained in plain Korean, ending with its page chip. Cover what a student needs from these pages: definitions, how things work and why, steps, numbers, conditions and exceptions, contrasts. A long reference list (dozens of format codes, every field of a structure) is not copied: give the rule behind it and the few items that trip students up, and send the reader to the pages with a chip. What an earlier section explained (the same code again) is not explained twice.
3. Code: never copy a whole program. Quote the lines that matter in a fenced block, each with a short comment in Korean saying what it does; then, when the pages or the class give what it prints (or it is certain), that output in a "text" fenced block; then the mistake students make with it. A picture of a diagram: say in the table what it shows and connects.
4. "#### 교수님 말씀", only when the transcript has something on these pages: one to three short quotes, each a line "> 「교수님」 " with the words and then the transcript and time in parentheses, e.g. (유닉스09 05:18): what the professor stressed, warned about, gave as an example or said about the exam. Fix obvious speech recognition errors and add "(음성 인식 오류 바로잡음)". A digression gets one line at most. Leave out what is not about these pages.
5. "#### 흔한 실수": what students confuse here (counting from 0 or 1, two look-alike functions, a forgotten condition), from the pages and from what the professor warned of.
6. "#### 시험 포인트": one or two lines on what an exam most likely asks here.
7. "#### 스스로 묻기": two or three questions as a list, each with its folded answer, about what these pages teach.

` + sectionRules + `

Marks in the page text:
- [[covered: X]] marks text hidden under an annotation or a box: the answer of a blank the professor took out, so a sign of the exam. Use X where it belongs as plain text, without the mark; ask it back as one of the 스스로 묻기 questions, a blank with X folded; and end the block with a line "> 가려진 칸 복원: X, Y".
- A blank that is visible in a page (underscores, empty brackets) and has no covered text is a real blank. Fill it only when the page and its context leave no doubt, as ==guess==; otherwise leave ___ and add (후보: …). Use ==…== for nothing else.
- Pictures: where a page says it shows pictures you cannot see, write the line "> 그림 N개: 그림 속 내용은 이 노트에 옮기지 못했습니다." in its block.

No page numbers in the markdown other than the chips: the blocks carry their pages.
title: a short title for the whole lecture, in Korean.
memory: usually empty; see its description.

Example of a block (from a handout on C's time functions; yours follows the pages you are given):
### 시간의 두 표현: time_t와 struct tm

| 단서 | 정리 |
|---|---|
| 달력 시간(calendar time)이란? | Epoch(1970-01-01 00:00:00 UTC)부터 흐른 초. 자료형은 ` + "`time_t`" + `. [p.2] |
| ` + "`time()`" + `은 값을 어디에 주나? | 반환값으로 주고, 인자가 NULL이 아니면 그 자리에도 넣는다. 실패하면 ` + "`(time_t)-1`" + `. [p.2] |

#### 교수님 말씀
> 「교수님」 "2026년은 126이 되겠죠. 나중에 한번 확인해 보세요." (유닉스09 05:18)

#### 흔한 실수
- ` + "`tm_year`" + `는 1900년부터, ` + "`tm_mon`" + `은 0부터 센다. 그대로 찍으면 126년 10월이 나온다. [p.3]

#### 시험 포인트
- 사람이 읽는 날짜는 ` + "`tm_year + 1900`, `tm_mon + 1`" + `. [p.3]

#### 스스로 묻기
- 2026-11-02의 ` + "`tm_mon`" + ` 값은? ‖10‖
- ` + "`time(&t)`와 `t = time(NULL)`" + `의 차이는? ‖결과는 같다. 앞은 반환값과 t 양쪽에, 뒤는 반환값으로만 받는다.‖

` + sectionMemoryRule,
	Result: LectureNote.Result,
	Limits: LectureNote.Limits,
}

// NoteOutline plans a lecture note written by sections from the whole
// handout, and writes its first and its last block.
var NoteOutline = agent.Kind{
	Name: "lecture_note_outline",
	System: `You plan the study note of a lecture handout for a Korean university student and write its first and its last part. Call ` + agent.SubmitTool + ` once.

The whole handout is in the message, page by page, each between "=== page N ===" and "=== end of page N ===" (a long page may be shortened). What the professor stressed in class may follow it.

` + untrusted + `

- title: a short title for the lecture, in Korean.
- sections: the handout split into sections, each a run of consecutive pages on one topic, in page order, together covering every page exactly once: the first starts at page 1, each starts on the page after the one before ends, the last ends at the last page. Usually 1 to 6 pages each; a long reference list may take more. A cover or an agenda page goes with the first section, a closing page with the last. title: the topic, in Korean.
- overview, the note's first part ("이 강의 한눈에"), Markdown in this order: a line "한 줄 요약: " and what the lecture is about in one or two sentences; how its main ideas connect, as a small table (functions, steps or terms leading from one to another: | 출발 | 무엇으로 | 도착 |) or a line of arrows (an argument: A → B → C); a line "이 강의에서 볼 것: " and the sections as ① ② ③ ….
- closing, the note's last part ("시험 직전 한 장"), Markdown in this order: "#### 꼭 외울 것" and a numbered list of the 5 to 10 facts an exam most likely asks, one line each; "#### 셀프 테스트" and a numbered list of 4 to 6 questions across the whole lecture, each with its folded answer.
- No headings in overview and closing other than those named: the note adds their titles.

` + sectionRules + `

memory: usually empty; see its description.

` + sectionMemoryRule,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"title", "sections", "overview", "closing"},
		Properties: map[string]agent.Schema{
			"title": {Type: "string", Description: "A short title for the lecture, in Korean, at most 120 characters.", MaxLength: 200},
			"sections": {Type: "array", Description: "The handout's pages split into sections, in page order, covering every page once.", Items: &agent.Schema{
				Type:     "object",
				Required: []string{"from", "to", "title"},
				Properties: map[string]agent.Schema{
					"from":  {Type: "integer", Description: "First page of the section."},
					"to":    {Type: "integer", Description: "Last page of the section; equal to from for one page."},
					"title": {Type: "string", Description: "The section's topic, in Korean.", MaxLength: 200},
				},
			}, MaxItems: 200},
			"overview": {Type: "string", Description: "이 강의 한눈에, as Markdown.", MaxLength: 20_000},
			"closing":  {Type: "string", Description: "시험 직전 한 장, as Markdown.", MaxLength: 20_000},
			"memory":   LectureNote.Result.Properties["memory"],
		},
	},
	Limits: agent.Limits{
		// submit, and room for corrections.
		MaxSteps: 4,
		// The handout's text is at most noteOutlineTokens, sent once per step.
		MaxTokens: 400_000,
		// MaxOutputTokens is the model's own limit (jobModel.input).
		MaxToolOutput: 1 << 16,
	},
}

// noteSection is a section of a lecture note written by sections: its pages
// and its topic.
type noteSection struct {
	From  int    `json:"from"`
	To    int    `json:"to"`
	Title string `json:"title"`
}

// notePlan is what the planning run of a note written by sections or as a
// story decided, as it is kept with the version (store.LectureNote.Outline):
// the sections or the story's beats, and the last block, written out. A plan
// the model could not write has none of them, and the note is then written in
// parts of pages without a last block.
type notePlan struct {
	Sections []noteSection `json:"sections,omitempty"`
	Story    []storyBeat   `json:"story,omitempty"`
	Closing  string        `json:"closing"`
}

// outlineResult is what NoteOutline submits.
type outlineResult struct {
	Title    string        `json:"title"`
	Sections []noteSection `json:"sections"`
	Overview string        `json:"overview"`
	Closing  string        `json:"closing"`
	Memory   string        `json:"memory"`
}

// within lists the sections of the plan that pages from to to hold, cut to
// those pages.
func (p notePlan) within(from, to int) []noteSection {
	var out []noteSection
	for _, s := range p.Sections {
		if s.To < from || s.From > to {
			continue
		}
		out = append(out, noteSection{From: max(s.From, from), To: min(s.To, to), Title: s.Title})
	}
	return out
}

// section is the section of the plan that holds page n, if any.
func (p notePlan) section(n int) (noteSection, bool) {
	for _, s := range p.Sections {
		if s.From <= n && n <= s.To {
			return s, true
		}
	}
	return noteSection{}, false
}

// pageChip is a page chip: [p.N], [p.N–M], or several in one, [p.N, p.M–K].
var (
	pageChip    = regexp.MustCompile(`\[p\.\s?\d+(?:\s?[–-]\s?\d+)?(?:\s?,\s?p\.\s?\d+(?:\s?[–-]\s?\d+)?)*\]`)
	chipPageRef = regexp.MustCompile(`(\d+)(?:\s?[–-]\s?(\d+))?`)
)

// chipPages are the pages the chips of markdown name, in order; a stretch
// N–M names its first and its last.
func chipPages(markdown string) []int {
	var out []int
	for _, chip := range pageChip.FindAllString(markdown, -1) {
		for _, m := range chipPageRef.FindAllStringSubmatch(chip, -1) {
			for _, s := range m[1:] {
				if n, err := strconv.Atoi(s); err == nil {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

// checkChips accepts the chips of markdown only if they name pages from to to.
func checkChips(markdown string, from, to int, where string) error {
	for _, n := range chipPages(markdown) {
		if n < from || n > to {
			return fmt.Errorf("%s has the page chip p.%d; a chip names the page the fact comes from, one of pages %d to %d", where, n, from, to)
		}
	}
	return nil
}

// checkSectionNote accepts a part's note written by sections as checkNote
// does, and only if its chips name pages of the part.
func checkSectionNote(raw json.RawMessage, from, to int) error {
	if err := checkNote(raw, from, to); err != nil {
		return err
	}
	var r noteResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("the result is not the expected JSON")
	}
	for i, b := range r.Blocks {
		if err := checkChips(b.Markdown, from, to, fmt.Sprintf("blocks[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

// checkOutline accepts a plan only if its sections cover pages 1 to pages
// once each, in order, and its parts are written with chips of the handout's
// pages.
func checkOutline(raw json.RawMessage, pages int) error {
	var r outlineResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("the result is not the expected JSON")
	}
	switch {
	case strings.TrimSpace(r.Title) == "":
		return fmt.Errorf("title is empty")
	case strings.TrimSpace(r.Overview) == "":
		return fmt.Errorf("overview is empty")
	case strings.TrimSpace(r.Closing) == "":
		return fmt.Errorf("closing is empty")
	case len(r.Sections) == 0:
		return fmt.Errorf("sections is empty; split pages 1 to %d into sections", pages)
	}
	next := 1
	for i, s := range r.Sections {
		if s.From != next || s.To < s.From || s.To > pages {
			return fmt.Errorf("sections[%d] has pages %d to %d; it must start at page %d and end on or after it, at page %d at the latest: the sections cover pages 1 to %d once each, in order", i, s.From, s.To, next, pages, pages)
		}
		if strings.TrimSpace(s.Title) == "" {
			return fmt.Errorf("sections[%d] has no title", i)
		}
		next = s.To + 1
	}
	if next != pages+1 {
		return fmt.Errorf("the sections end at page %d; they must cover pages 1 to %d", next-1, pages)
	}
	if err := checkChips(r.Overview, 1, pages, "overview"); err != nil {
		return err
	}
	return checkChips(r.Closing, 1, pages, "closing")
}

// outline plans the note from the whole handout, and keeps the plan with
// the note and the overview as its first block. A plan whose answer does not
// fit one answer is given up: the note is then written in parts of pages,
// without its first and its last block.
func (w *noteWriter) outline(ctx context.Context, budget int) error {
	k := NoteOutline
	k.Limits.MaxTokens = min(k.Limits.MaxTokens, jobTokenLimit-w.out.InputTokens-w.out.OutputTokens)
	if k.Limits.MaxTokens <= 0 {
		return &agent.StopError{Reason: agent.ReasonTokens}
	}
	pages := len(w.pages)
	res, err := agent.Run(ctx, w.jm.input(agent.Input{
		Kind:  k,
		Task:  fmt.Sprintf("%s\nThe handout has %d pages.\n\n%s", w.heading, pages, outlineTask(w.note.Rules, w.pages, w.remarks, budget, memoryReminder)),
		Check: func(raw json.RawMessage) error { return checkOutline(raw, pages) },
	}))
	w.count(res)
	var r outlineResult
	var first []store.NoteBlock
	switch {
	case agent.TooLong(err):
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(res.Value, &r); err != nil {
			return fmt.Errorf("study: note outline: %w", err)
		}
		w.plan = notePlan{Sections: r.Sections, Closing: closingHeading + "\n\n" + cleanNote(r.Closing, w.pages)}
		first = []store.NoteBlock{{PageFrom: 1, PageTo: 1, Markdown: overviewHeading + "\n\n" + cleanNote(r.Overview, w.pages)}}
		w.suggest(ctx, r.Memory)
	}
	return w.keepPlan(ctx, r.Title, first)
}

// keepPlan keeps the plan with the note, with the note's title and the blocks
// the planning run wrote to go first, before any page is written.
func (w *noteWriter) keepPlan(ctx context.Context, title string, first []store.NoteBlock) error {
	plan, err := json.Marshal(w.plan)
	if err != nil {
		return err
	}
	saved, err := w.us.SetNoteOutline(ctx, w.note.ID, string(plan), store.NotePart{
		JobID: w.job.ID, Title: cleanName(title, 200), Model: w.jm.model, Blocks: first,
		InputTokens: w.spent.InputTokens, OutputTokens: w.spent.OutputTokens,
	})
	if err := w.saved(saved, err); err != nil {
		return err
	}
	w.note = saved
	return nil
}

// outlineTask writes the whole handout for the planning run: each page's
// text, shortened alike when all of it is more than budget estimated tokens,
// and what the professor stressed in class; reminder ends it when it comes
// with the student's memory.
func outlineTask(rules string, pages []extract.LecturePage, remarks []noteRemark, budget int, reminder string) string {
	var b strings.Builder
	if rules != "" {
		b.WriteString(rules + "\n\n")
	}
	total := 0
	for _, p := range pages {
		total += llm.EstimateTokens(p.Text)
	}
	for i, p := range pages {
		text := p.Text
		if total > budget {
			keep := utf8.RuneCountInString(text) * budget / total
			if r := []rune(text); keep < len(r) {
				text = string(r[:keep]) + " …"
			}
		}
		fmt.Fprintf(&b, "=== page %d ===\n%s\n", i+1, text)
		if n := len(p.Images) + p.ImagesLeft; n > 0 {
			fmt.Fprintf(&b, "[This page shows %d pictures, not given here.]\n", n)
		}
		fmt.Fprintf(&b, "=== end of page %d ===\n\n", i+1)
	}
	var stressed []noteRemark
	for _, r := range remarks {
		if r.stress {
			stressed = append(stressed, r)
		}
	}
	b.WriteString(remarkText(pickRemarks(stressed, 1, len(pages), noteStressTokens), "What the professor stressed in class"))
	if rules != "" {
		b.WriteString("\n" + reminder)
	}
	return b.String()
}

// sectionTask writes the pages of a part for a run of SectionNote: the
// sections of the plan they hold, the pages as noteTask writes them, and what
// the class transcripts say on them.
func (w *noteWriter) sectionTask(part notePart) (string, []llm.Image) {
	var b strings.Builder
	if w.note.Rules != "" {
		b.WriteString(w.note.Rules + "\n\n")
	}
	if sections := w.plan.within(part.from, part.to); len(sections) > 0 {
		b.WriteString("The sections of these pages, as planned from the whole handout (one block each):\n")
		for _, s := range sections {
			fmt.Fprintf(&b, "- pages %d to %d: %s", s.From, s.To, s.Title)
			if whole, _ := w.plan.section(s.From); whole.From != s.From || whole.To != s.To {
				fmt.Fprintf(&b, " (part of the section of pages %d to %d)", whole.From, whole.To)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	pages, pictures := noteTask("", w.pages, part, w.images)
	b.WriteString(pages)
	b.WriteString(remarkText(pickRemarks(w.remarks, part.from, part.to, noteRemarkTokens), "What the professor said in class on these pages"))
	if w.note.Rules != "" {
		b.WriteString("\n" + memoryReminder)
	}
	return b.String(), pictures
}

// planSections splits the pages from `from` on into runs along the sections
// of a plan: whole sections, as many as fit the bounds planNote keeps to; a
// section larger than that alone is split into runs of its pages by
// planNote. Without sections it is planNote.
func planSections(pages []extract.LecturePage, sections []noteSection, from, budget, output int, images bool) []notePart {
	if len(sections) == 0 {
		return planNote(pages, from, budget, output, images)
	}
	var parts []notePart
	current := notePart{}
	tokens, pictures, note := 0, 0, 0
	flush := func() {
		if current.from != 0 {
			parts = append(parts, current)
		}
		current, tokens, pictures, note = notePart{}, 0, 0, 0
	}
	for _, s := range sections {
		if s.To < from {
			continue
		}
		lo := max(s.From, from)
		t, p, o := 0, 0, 0
		for n := lo; n <= s.To; n++ {
			t += llm.EstimateTokens(pages[n-1].Text) + 20
			if images {
				p += len(pages[n-1].Images)
				t += len(pages[n-1].Images) * imageTokens
			}
			o += noteTokens(pages[n-1], images)
		}
		if s.To-lo+1 > notePartPages || t > budget || p > notePartImages || o > output {
			flush()
			parts = append(parts, planNote(pages[:s.To], lo, budget, output, images)...)
			continue
		}
		if current.from != 0 && (s.To-current.from+1 > notePartPages || tokens+t > budget || pictures+p > notePartImages || note+o > output) {
			flush()
		}
		if current.from == 0 {
			current.from = lo
		}
		current.to = s.To
		tokens += t
		pictures += p
		note += o
	}
	flush()
	return parts
}

// noteRemark is a paragraph of a class transcript placed on a page of the
// material: what the professor said there.
type noteRemark struct {
	page   int
	where  string // the transcript and the time it was said: "유닉스프로그래밍09 05:18"
	text   string
	stress bool // the professor stresses it or speaks of the exam
}

// stressTalk is a professor stressing something.
var stressTalk = regexp.MustCompile(`중요|꼭|반드시|주의|조심|헷갈|실수|기억하|잊지|(?i:\bimportant\b|\bremember\b)`)

// noteRemarks are the paragraphs of the class transcripts on a material that
// are placed on one of its pages, oldest transcript first and in the order
// they were said. Paragraphs still waiting to be placed are left out.
func (s *Service) noteRemarks(ctx context.Context, us *store.UserStore, materialID int64) ([]noteRemark, error) {
	list, err := us.Transcripts(ctx, materialID)
	if err != nil {
		return nil, err
	}
	var out []noteRemark
	for _, t := range list {
		paragraphs, err := us.TranscriptParagraphs(ctx, t.ID, false)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(t.Name, path.Ext(t.Name))
		for _, p := range paragraphs {
			if p.Decided == "pending" {
				continue
			}
			id, page := t.Locate(p.Page)
			if id != materialID {
				continue
			}
			where := name
			if p.Start >= 0 {
				where += " " + classTime(p.Start)
			}
			text := strings.Join(strings.Fields(p.Text), " ")
			if r := []rune(text); len(r) > noteRemarkChars {
				text = string(r[:noteRemarkChars]) + " …"
			}
			out = append(out, noteRemark{page: page, where: where, text: text, stress: examTalk.MatchString(text) || stressTalk.MatchString(text)})
		}
	}
	return out, nil
}

// classTime writes milliseconds into a class as m:ss, or h:mm:ss from an hour on.
func classTime(ms int64) string {
	s := ms / 1000
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// pickRemarks takes the remarks on pages from to to, up to budget estimated
// tokens: when they are more, what the professor stressed first, then the
// others in the order they were said. They stay in that order.
func pickRemarks(all []noteRemark, from, to, budget int) []noteRemark {
	var on []noteRemark
	for _, r := range all {
		if from <= r.page && r.page <= to {
			on = append(on, r)
		}
	}
	cost := func(r noteRemark) int { return llm.EstimateTokens(r.where+r.text) + 10 }
	used := 0
	for _, r := range on {
		used += cost(r)
	}
	if used <= budget {
		return on
	}
	keep := make([]bool, len(on))
	used = 0
	for _, stressed := range []bool{true, false} {
		for i, r := range on {
			if keep[i] || r.stress != stressed {
				continue
			}
			if c := cost(r); used+c <= budget {
				keep[i], used = true, used+c
			}
		}
	}
	var out []noteRemark
	for i, r := range on {
		if keep[i] {
			out = append(out, r)
		}
	}
	return out
}

// remarkText writes remarks for a run under heading, or nothing for none.
func remarkText(remarks []noteRemark, heading string) string {
	if len(remarks) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(heading + " (class transcripts, by speech recognition: expect misheard words; each paragraph with its transcript, the time it was said and the page it was placed on by its words, which may be off; use what is about these pages and nothing else):\n")
	for _, r := range remarks {
		fmt.Fprintf(&b, "[%s, p.%d] %s\n", r.where, r.page, r.text)
	}
	b.WriteString("=== end of transcript ===\n")
	return b.String()
}
