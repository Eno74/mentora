package study

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"harness/internal/agent"
	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/study/store"
)

// A lecture note of store.NoteFormatStory (정리 노트 C안) is a story of the
// lecture and then every page of the handout explained, one block per page,
// so that the note and the handout go along page by page. A first run reads
// the whole handout and writes the story (StoryOutline): what the lecture
// answers, and its steps (beats), each a run of pages from a problem to its
// answer, its cost and what leads on to the next; it also writes the page to
// review before the exam, the note's last block. Then the pages are written
// in runs of a few (PageNote): each page gets a title, an explanation in
// Korean, a tag saying what it is to the lecture (store.TagCore, …; the
// lecture screen folds background and meta pages), what the professor said
// on it in class, or that the class did not explain it, and what neither the
// handout nor the class says, kept apart as 보충.
//
// Versions made before stay as they were written, and are resumed and
// retried in their own format.

// Headings of the story and the last block.
const (
	storyHeading = "### 이 강의의 흐름"
)

// Lengths of a page's explanation, in characters outside code blocks and
// tables: what the instructions ask for (pageChars), and what is sent back
// to be written shorter (pageCharsMax).
var (
	pageChars    = map[string]int{store.TagCore: 800, store.TagSupport: 400, store.TagBackground: 160, store.TagMeta: 80}
	pageCharsMax = map[string]int{store.TagCore: 1200, store.TagSupport: 600, store.TagBackground: 300, store.TagMeta: 150}
)

// storyOutputShare is how much more of the model's answer a page explained
// is expected to take than a page copied (noteTokens): the whole of its code
// and tables, the explanation besides, and the model's reasoning, which a
// part of ten pages made run past a 32K answer.
const storyOutputShare = 3

// storyBeatsMax is how many steps a story has at most, storyBeatsMin at
// least (fewer for a handout of fewer pages).
const (
	storyBeatsMin = 3
	storyBeatsMax = 7
)

// storyRules are the rules of StoryOutline and PageNote on what the note may
// say and how.
const storyRules = `Voice: Korean, in a plain and even 반말 explaining style: "` + "`time()`" + `은 Epoch부터 흐른 초를 돌려줘.", "그래서 실제 연도는 ` + "`tm_year + 1900`" + `이야." No character or persona, never address the reader by a name or a title, no greetings, cheering, exclamation marks or emoji. Titles are short noun phrases without a sentence ending.

Terms: the first time a term the handout gives in another language (usually English) appears, write it as the handout does with its Korean meaning in parentheses: broken-down time (분해 시간); afterwards the term alone. Keep this one way through the whole note. A Korean handout's terms stay as it writes them. Never translate names of functions, types, commands, code or formulas.

Code and formulas: names of functions, types, fields, constants and any piece of code always between backticks (` + "`time()`, `struct tm`, `tm_year + 1900`" + `), never between $ signs. $ signs are for mathematics only ($x^2$; $$…$$ on a line of its own), exact.

Faithful: write only what the handout and the professor in the class transcript say. Never invent numbers, outputs, dates or facts about the exam. Leave out what is not content: logos, watermarks, a window's title bar, page numbers, the lecturer's contact line.

The exam: never say on your own that something is on the exam, likely asked, important or to be memorised. Only what the professor says about the exam in the transcript is said, as the professor's words with the transcript and the time.

Bold: **bold** in the page text marks text that is bold in the original, which students treat as a sign of what the exam asks. Use ** only for such text, as it is bold in the original; never for your own words, labels or headings.

No HTML. No images or links to them.`

// storyMemoryRule is how a note of a story and pages follows the memory.
const storyMemoryRule = memoryRule + ` The memory decides how this note is written wherever it speaks: a note rule (the language, the voice, the length, what to add or leave out) replaces the rules above on that point. An exam memory says what the course's exam asks: where the handout has such material, give it its room (when the exam asks what code prints, the output of every example program; when it asks definitions in English, their original sentences), but never claim what the exam will ask. Only the rules on bold, covered text, tags, pages and writing only what the handout and the class say always hold.`

// storyReminder ends a task that comes with the student's memory.
const storyReminder = "Remember the student's memory at the top of this message: its note rules decide how this note is written, and its exam memory what to give room to.\n"

// PageNote writes one part of a lecture note of a story and pages: every page
// of the part explained. It has no tools: the part's pages, pictures and
// transcript are in the first message.
var PageNote = agent.Kind{
	Name: "lecture_note_pages",
	System: `You write the study note of a lecture handout for a Korean university student, page by page: for every page, what it says and what that means, so that the student understands the handout reading the note next to it. It explains; it copies only what is said below.

The pages of this run are in the message, each between "=== page N ===" and "=== end of page N ===", with the pictures the pages show attached. The story of the lecture, planned from the whole handout, may come before them, and what the professor said in class on them after them. Write the note of these pages and call ` + agent.SubmitTool + ` once.

` + untrusted + `

pages: every page of this run, once each, in page order, nothing left out (a cover or a closing page too). For each:
- page: its number.
- tag, what the page is to the lecture:
  - core: a definition, concept, rule, mechanism, function, comparison, formula or worked result the lecture teaches. The first example of a syntax or a function is core.
  - support: what shows or practises a core page: further examples, exercises, steps of a lab, a list of applications.
  - background: history, motivation, products and vendors, a general introduction, how the course is run. A page on how the exam or the grade is made is background, and its explanation says exactly what the page says.
  - meta: a cover, an agenda, a section divider, Q&A, a closing "thank you" page.
- title: what the page says, one line in Korean, at most 60 characters.
- explain: the page explained, in Markdown (below).
- remarks: what the professor said in class on this page, from the transcript given with this run: one to three items, each one line in Korean: the point the professor made (what was stressed, explained, warned about, given as an example or an analogy, said about the exam, asked to be tried), in a few words or as a short quote in "…", ending with the transcript and the time as given, e.g. (유닉스09 05:18). Fix obvious speech recognition errors and add "(음성 인식 오류 바로잡음)". Use the paragraphs that are about this page, whatever page they were placed on. Empty when the transcript says nothing on this page, and always empty when no transcript is given.
- untaught: true when a transcript is given with this run and none of it is about this page: the class did not explain it. Otherwise false.
- extra: what a student needs to understand this page and neither the handout nor the class says: a short standard fact you are sure of, one to three sentences. Usually empty. Such a fact never goes into explain.

explain:
- Mostly bullets; a short paragraph where the reasoning needs one. What the page says and what it means: definitions, how it works and why, conditions and exceptions, how it follows from the pages before. Every item of the page (each list entry, table cell, value, label, caption) is there: a table stays a table, each row explained in a few words.
- A key definition the handout gives in English, which the exam may ask in English: its original sentence as one line "> …", explained in Korean below it. At most one such quote per page.
- Length, in characters outside code blocks and tables: core about 300 to 800, support 150 to 400, background one or two sentences (at most 160), meta one sentence (at most 80). Say each point once.
- Headings only as "#### " (for one function or one example on a page that has several). The note adds the page's title as its heading.
- No page numbers: the blocks carry their pages.

Code:
- A function the page introduces: its synopsis in a fenced code block (the #include lines and the prototype, as the page gives them); then bullets on what it does and on each argument; then its return values as a table "| 반환값 | 뜻 |" (on success, on failure, errno, as the page says). Several functions on one page: their synopses in one block, then a table comparing them (| 함수 | 입력 → 출력 | 비고 |).
- An example program: the whole code as the page gives it, in a fenced block with its language (` + "```c" + ` for C, ` + "```cpp" + ` for C++, and so on). Then "실행 결과" and what it prints, in a "text" fenced block, when the page or the class gives it or it is certain from the code; when it depends on when or where it runs, show the form of one run and say so. Then a few bullets on what the program does, step by step. Code, its comments and the strings it prints stay as they are.

Marks in the page text:
- [[covered: X]] marks text hidden under an annotation or a box, read from the file itself: the answer of a blank the professor took out, certain. Use X where it belongs as plain text, without the mark, and end explain with a line "> 가려진 칸 복원: X, Y". A page without such marks has no such line.
- A blank that is visible in a page (underscores, empty brackets) and has no covered text is a real blank, and anything put in it is a guess. Fill it only when the page and its context leave no doubt, as ==guess==, and end explain with a line "> 추정으로 채운 빈칸: guess" (only on a page with such a guess); otherwise leave ___ and add (후보: …). Use ==…== for nothing else.
- Pictures: the note holds no pictures, so what a picture says goes into explain as text. A picture with facts, numbers, names, labels or captions: every one of them, in sentences, a list or a table. A picture that is only a structure (a diagram): say in words what it shows and how its parts connect. A photo of a real person, a stock photo or a news capture: only what its caption says. Where a page says it shows pictures you cannot see, write the line "> 그림 N개: 그림 속 내용은 이 노트에 옮기지 못했어." in its explain.
- Every page is checked: its values, restored blanks and bold terms are looked for in its explain, and what is missing is sent back.

` + storyRules + `

title: a short title for the whole lecture, in Korean.
memory: usually empty; see its description.

Example of one page (from a handout on C's time functions; yours follows the pages you are given):
- page 4, tag core, title "UTC와 지역 시간으로 나누기: gmtime과 localtime", remarks ["둘 다 정적 영역을 가리키는 포인터를 돌려줘서 다음 호출이 앞 결과를 덮는다고 짚음 (유닉스09 12:40)"], untaught false, extra "",
- explain:
` + "```c" + `
#include <time.h>
struct tm *gmtime(const time_t *timep);
struct tm *localtime(const time_t *timep);
` + "```" + `
- 둘 다 calendar time (달력 시간)인 ` + "`time_t`" + `를 broken-down time (분해 시간)인 ` + "`struct tm`" + `으로 바꿔.
- ` + "`gmtime()`" + `은 UTC 기준, ` + "`localtime()`" + `은 사용자가 정한 time zone (시간대) 기준이야.

| 반환값 | 뜻 |
|---|---|
| ` + "`struct tm *`" + ` | 성공: 바꾼 결과 |
| ` + "`NULL`" + ` | 실패 |

` + storyMemoryRule,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"title", "pages"},
		Properties: map[string]agent.Schema{
			"title": {Type: "string", Description: "A short title for the lecture, in Korean, at most 120 characters.", MaxLength: 200},
			"pages": {Type: "array", Description: "Every page of this run, in page order.", Items: &agent.Schema{
				Type:     "object",
				Required: []string{"page", "tag", "title", "explain", "remarks", "untaught", "extra"},
				Properties: map[string]agent.Schema{
					"page":     {Type: "integer"},
					"tag":      {Type: "string", Enum: []string{store.TagCore, store.TagSupport, store.TagBackground, store.TagMeta}},
					"title":    {Type: "string", Description: "What the page says, one line in Korean.", MaxLength: 200},
					"explain":  {Type: "string", Description: "The page explained, as Markdown.", MaxLength: 30_000},
					"remarks":  {Type: "array", Description: "What the professor said in class on this page; empty without a transcript.", Items: &agent.Schema{Type: "string", MaxLength: 600}, MaxItems: 5},
					"untaught": {Type: "boolean", Description: "A transcript is given and none of it is about this page."},
					"extra":    {Type: "string", Description: "What neither the handout nor the class says and the page needs; usually empty.", MaxLength: 2_000},
				},
			}, MaxItems: 200},
			"memory": LectureNote.Result.Properties["memory"],
		},
	},
	Limits: LectureNote.Limits,
}

// StoryOutline writes the story of a lecture note of a story and pages from
// the whole handout, and its last block.
var StoryOutline = agent.Kind{
	Name: "lecture_note_story",
	System: `You write the opening and the closing part of the study note of a lecture handout for a Korean university student: the story of the lecture, and the page to review before the exam. Call ` + agent.SubmitTool + ` once.

The whole handout is in the message, page by page, each between "=== page N ===" and "=== end of page N ===" (a long page may be shortened). What the professor stressed in class may follow it.

` + untrusted + `

- title: a short title for the lecture, in Korean.
- question: the question the whole lecture answers, one sentence.
- story: the lecture as a story of 3 to 7 steps (beats): 3 or 4 for a short handout, up to 7 for a long one. A beat is one step from a problem to its answer: what the way before could not do or what became needed, how the concept or technique of these pages answers it, what that costs or where it stops, and what leads on to the next step. In page order, not overlapping; a cover, an agenda or a closing page may stay outside every beat, but every page that teaches something belongs to one.
  - from, to: the first and the last page of the beat.
  - title: the step, as a short noun phrase.
  - problem, answer: one to three sentences each. Where the handout has no problem and solution, problem says why the concept became needed; never make up a conflict.
  - tradeoff: its cost, limit or what it is weighed against, in one or two sentences, only as the handout or the class gives it; otherwise empty.
  - bridge: one sentence from this step to the problem of the next; empty for the last beat unless the handout leads on to the next lecture.
  - Plain sentences: code in backticks, mathematics between $ signs; no lists, tables, code blocks, headings or page numbers.
- closing, the note's last part ("시험 직전 한 장"), Markdown: "#### 핵심 정리" and a numbered list of the 5 to 10 facts of the handout a student has to know cold (definitions, rules, values, return values, contrasts), one line each, each ending with the page it comes from as a chip, [p.N] or [p.N–M]; then, only when the transcript has the professor saying what the exam asks, "#### 교수님이 시험에 대해 한 말" and those words, each with its transcript and time. No questions, no other headings.

` + storyRules + `

memory: usually empty; see its description.

` + storyMemoryRule,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"title", "question", "story", "closing"},
		Properties: map[string]agent.Schema{
			"title":    {Type: "string", Description: "A short title for the lecture, in Korean, at most 120 characters.", MaxLength: 200},
			"question": {Type: "string", Description: "The question the whole lecture answers, one sentence.", MaxLength: 400},
			"story": {Type: "array", Description: "The beats of the lecture's story, in page order, not overlapping.", Items: &agent.Schema{
				Type:     "object",
				Required: []string{"from", "to", "title", "problem", "answer", "tradeoff", "bridge"},
				Properties: map[string]agent.Schema{
					"from":     {Type: "integer", Description: "First page of the beat."},
					"to":       {Type: "integer", Description: "Last page of the beat; equal to from for one page."},
					"title":    {Type: "string", MaxLength: 200},
					"problem":  {Type: "string", MaxLength: 1_000},
					"answer":   {Type: "string", MaxLength: 1_000},
					"tradeoff": {Type: "string", Description: "Empty when the handout and the class give none.", MaxLength: 1_000},
					"bridge":   {Type: "string", Description: "Empty for the last beat, usually.", MaxLength: 600},
				},
			}, MaxItems: 20},
			"closing": {Type: "string", Description: "시험 직전 한 장, as Markdown.", MaxLength: 20_000},
			"memory":  LectureNote.Result.Properties["memory"],
		},
	},
	Limits: NoteOutline.Limits,
}

// storyBeat is one step of the story of a lecture: its pages and what it
// tells.
type storyBeat struct {
	From     int    `json:"from"`
	To       int    `json:"to"`
	Title    string `json:"title"`
	Problem  string `json:"problem"`
	Answer   string `json:"answer"`
	Tradeoff string `json:"tradeoff"`
	Bridge   string `json:"bridge"`
}

// storyResult is what StoryOutline submits.
type storyResult struct {
	Title    string      `json:"title"`
	Question string      `json:"question"`
	Story    []storyBeat `json:"story"`
	Closing  string      `json:"closing"`
	Memory   string      `json:"memory"`
}

// pageExplained is one page as PageNote submits it.
type pageExplained struct {
	Page     int      `json:"page"`
	Tag      string   `json:"tag"`
	Title    string   `json:"title"`
	Explain  string   `json:"explain"`
	Remarks  []string `json:"remarks"`
	Untaught bool     `json:"untaught"`
	Extra    string   `json:"extra"`
}

// pagesResult is what PageNote submits.
type pagesResult struct {
	Title  string          `json:"title"`
	Pages  []pageExplained `json:"pages"`
	Memory string          `json:"memory"`
}

// checkStory accepts a story only if its beats are in page order without
// overlapping, within pages 1 to pages, as many as a story of that many pages
// has, each with its title, problem and answer, and its last block is written
// with chips of the handout's pages.
func checkStory(raw json.RawMessage, pages int) error {
	var r storyResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("the result is not the expected JSON")
	}
	least := min(storyBeatsMin, pages)
	switch {
	case strings.TrimSpace(r.Title) == "":
		return fmt.Errorf("title is empty")
	case strings.TrimSpace(r.Question) == "":
		return fmt.Errorf("question is empty")
	case strings.TrimSpace(r.Closing) == "":
		return fmt.Errorf("closing is empty")
	case len(r.Story) < least || len(r.Story) > storyBeatsMax:
		return fmt.Errorf("story has %d beats; tell the lecture in %d to %d beats", len(r.Story), least, storyBeatsMax)
	}
	last := 0
	for i, b := range r.Story {
		if b.From <= last || b.To < b.From || b.To > pages {
			return fmt.Errorf("story[%d] has pages %d to %d; beats go in page order without overlapping, each from a page after the one the beat before ends on (%d) to a page on or after its first, at page %d at the latest", i, b.From, b.To, last, pages)
		}
		for name, text := range map[string]string{"title": b.Title, "problem": b.Problem, "answer": b.Answer} {
			if strings.TrimSpace(text) == "" {
				return fmt.Errorf("story[%d] has no %s", i, name)
			}
		}
		last = b.To
	}
	return checkChips(r.Closing, 1, pages, "closing")
}

// prose is the explanation of a page without its code blocks and tables, as
// its length is counted: its characters other than spaces.
func prose(markdown string) int {
	n, code := 0, false
	for _, line := range strings.Split(markdown, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			code = !code
			continue
		}
		if code || strings.HasPrefix(trimmed, "|") {
			continue
		}
		for _, r := range trimmed {
			if !unicode.IsSpace(r) {
				n++
			}
		}
	}
	return n
}

// checkPages accepts a part's note of a story and pages only if it explains
// every page of the part once, in order, each with a known tag, a title and
// an explanation no longer than pageCharsMax, with chips of the part's pages
// only, and what the professor said only when a transcript was given (heard).
func checkPages(raw json.RawMessage, from, to int, heard bool) error {
	var r pagesResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("the result is not the expected JSON")
	}
	if strings.TrimSpace(r.Title) == "" {
		return fmt.Errorf("title is empty")
	}
	if len(r.Pages) != to-from+1 {
		return fmt.Errorf("pages has %d entries; this run covers pages %d to %d: one entry for each, in page order", len(r.Pages), from, to)
	}
	for i, p := range r.Pages {
		where := fmt.Sprintf("pages[%d]", i)
		if want := from + i; p.Page != want {
			return fmt.Errorf("%s is page %d; it must be page %d: one entry for each of pages %d to %d, in page order", where, p.Page, want, from, to)
		}
		limit, ok := pageCharsMax[p.Tag]
		switch {
		case !ok:
			return fmt.Errorf("%s has the tag %q; a tag is core, support, background or meta", where, p.Tag)
		case strings.TrimSpace(p.Title) == "" || strings.Contains(strings.TrimSpace(p.Title), "\n"):
			return fmt.Errorf("%s needs a title of one line", where)
		case strings.TrimSpace(p.Explain) == "":
			return fmt.Errorf("%s has nothing in explain", where)
		case prose(p.Explain) > limit:
			return fmt.Errorf("%s (page %d, %s) explains in %d characters outside code blocks and tables; a %s page takes about %d, at most %d: write it shorter, each point once", where, p.Page, p.Tag, prose(p.Explain), p.Tag, pageChars[p.Tag], limit)
		case !heard && len(nonEmpty(p.Remarks)) > 0:
			return fmt.Errorf("%s has remarks, but no class transcript was given with this run: leave remarks empty", where)
		}
		if err := checkChips(p.Explain+"\n"+p.Extra, from, to, where); err != nil {
			return err
		}
	}
	return nil
}

const (
	// auditItems caps what the audit of a page names as missing.
	auditItems = 10
	// auditBoldChars caps the bold text of a page the audit looks for: a
	// longer one may be explained in other words.
	auditBoldChars = 40
)

// auditNumber is a value of a page: two digits or more, or a decimal.
var auditNumber = regexp.MustCompile(`\d+(?:[.,]\d+)+|\d{2,}`)

// pageItems are what a page's note must have, as the page writes it: the
// text under its covers (the blanks the professor took out), its bold text
// (the signs of what the exam asks) and its values. A line of the page that
// is a number alone (a page number) is not a value of it.
func pageItems(p extract.LecturePage) []string {
	var items []string
	for _, m := range coveredSpan.FindAllStringSubmatch(p.Text, -1) {
		items = append(items, m[1])
	}
	text := coveredSpan.ReplaceAllString(p.Text, "$1")
	for _, m := range boldSpan.FindAllStringSubmatch(text, -1) {
		if utf8.RuneCountInString(strings.TrimSpace(m[1])) <= auditBoldChars {
			items = append(items, m[1])
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.Trim(line, " \t0123456789.") == "" {
			continue
		}
		items = append(items, auditNumber.FindAllString(line, -1)...)
	}
	var out []string
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" && !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}

// repeated are the items (pageItems) that half the pages of a handout of
// four pages or more have alike: a running head or foot (the lecturer's
// name, the course, a date), which the note leaves out.
func repeated(pages []extract.LecturePage) map[string]bool {
	if len(pages) < 4 {
		return nil
	}
	count := map[string]int{}
	for _, p := range pages {
		for _, item := range pageItems(p) {
			count[item]++
		}
	}
	out := map[string]bool{}
	for item, n := range count {
		if 2*n >= len(pages) {
			out[item] = true
		}
	}
	return out
}

// auditPages is the check after the page checklist (checkPages) passed: every
// item of every page (pageItems) is in the note of its page, but for those
// repeated on half the handout's pages. What is missing is named, so the
// model can put it in.
func auditPages(raw json.RawMessage, pages []extract.LecturePage) error {
	var r pagesResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("the result is not the expected JSON")
	}
	skip := repeated(pages)
	var missing []string
	for _, p := range r.Pages {
		if p.Page < 1 || p.Page > len(pages) {
			continue
		}
		note := strings.ToLower(squash(p.Explain + p.Extra + strings.Join(p.Remarks, "")))
		var lost []string
		for _, item := range pageItems(pages[p.Page-1]) {
			if !skip[item] && !strings.Contains(note, strings.ToLower(squash(item))) {
				lost = append(lost, strconv.Quote(item))
			}
		}
		if len(lost) > auditItems {
			lost = append(lost[:auditItems], "…")
		}
		if len(lost) > 0 {
			missing = append(missing, fmt.Sprintf("page %d: %s", p.Page, strings.Join(lost, ", ")))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("these values, restored blanks and terms bold in the original are on the pages but not in their explanation: %s. Put each into the explanation of its page as the page writes it (a value in its table or sentence, a restored blank where it belongs, a bold term with its meaning), keeping the length, and submit the whole result again; leave out only a page number or what is not content", strings.Join(missing, "; "))
}

// nonEmpty are the items of list that say something.
func nonEmpty(list []string) []string {
	var out []string
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// oneLine joins the lines of text into one.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// circled numbers the beats of a story.
var circled = []string{"①", "②", "③", "④", "⑤", "⑥", "⑦", "⑧", "⑨"}

// chip is the page chip of pages from to to.
func chip(from, to int) string {
	if from == to {
		return fmt.Sprintf("[p.%d]", from)
	}
	return fmt.Sprintf("[p.%d–%d]", from, to)
}

// storyMarkdown writes the story as the note's first block: the question,
// then each beat under a heading with the chip of its pages, which the
// lecture screen makes a button to that part of the note.
func storyMarkdown(r storyResult) string {
	var b strings.Builder
	b.WriteString(storyHeading + "\n\n")
	if q := oneLine(r.Question); q != "" {
		b.WriteString("이 강의가 답하는 질문: " + q + "\n\n")
	}
	for i, beat := range r.Story {
		fmt.Fprintf(&b, "#### %s %s %s\n\n", circled[i%len(circled)], oneLine(beat.Title), chip(beat.From, beat.To))
		fmt.Fprintf(&b, "- 문제: %s\n- 해결: %s\n", oneLine(beat.Problem), oneLine(beat.Answer))
		if t := oneLine(beat.Tradeoff); t != "" {
			b.WriteString("- 대가·한계: " + t + "\n")
		}
		if t := oneLine(beat.Bridge); t != "" {
			b.WriteString("- 다음으로: " + t + "\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// pageMarkdown writes a page of a note of a story and pages as its block:
// the title as its heading, the explanation, then what the professor said on
// it in class, or that the class did not explain it (untaught), and last what
// neither the handout nor the class says, marked as 보충.
func pageMarkdown(p pageExplained, untaught bool) string {
	parts := []string{"### " + oneLine(p.Title), strings.TrimSpace(p.Explain)}
	if remarks := nonEmpty(p.Remarks); len(remarks) > 0 {
		quote := "> 「교수님」 수업에서"
		for _, r := range remarks {
			quote += "\n> - " + oneLine(r)
		}
		parts = append(parts, quote)
	} else if untaught {
		parts = append(parts, "> 수업에서 설명 안 함")
	}
	if extra := strings.TrimSpace(p.Extra); extra != "" {
		quote := "> 보충 (자료·수업에 없음)\n>"
		for _, line := range strings.Split(extra, "\n") {
			quote += "\n" + strings.TrimRight("> "+line, " ")
		}
		parts = append(parts, quote)
	}
	return strings.Join(parts, "\n\n")
}

// pageResult turns what PageNote submitted for the pages of a run into
// blocks, one per page. heard says whether the run was given what the class
// transcripts say on its pages: then the model tells which page the class
// did not explain; without it a page is untaught when the class transcripts
// of the material are placed on other pages only.
func (w *noteWriter) pageResult(raw json.RawMessage, heard bool) (noteResult, error) {
	var r pagesResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return noteResult{}, fmt.Errorf("study: note result: %w", err)
	}
	out := noteResult{Title: r.Title, Memory: r.Memory}
	for _, p := range r.Pages {
		if !heard {
			p.Remarks = nil
		}
		untaught := false
		if len(nonEmpty(p.Remarks)) == 0 {
			untaught = p.Untaught
			if !heard {
				untaught = len(w.remarks) > 0 && !slices.ContainsFunc(w.remarks, func(r noteRemark) bool { return r.page == p.Page })
			}
		}
		out.Blocks = append(out.Blocks, noteBlock{From: p.Page, To: p.Page, Markdown: pageMarkdown(p, untaught), Tag: p.Tag})
	}
	return out, nil
}

// storyOutline writes the story of the note from the whole handout, keeping
// it with the note as its first block and the last block for the end. A
// story whose answer does not fit one answer is given up: the note then has
// its pages only.
func (w *noteWriter) storyOutline(ctx context.Context, budget int) error {
	k := StoryOutline
	k.Limits.MaxTokens = min(k.Limits.MaxTokens, jobTokenLimit-w.out.InputTokens-w.out.OutputTokens)
	if k.Limits.MaxTokens <= 0 {
		return &agent.StopError{Reason: agent.ReasonTokens}
	}
	pages := len(w.pages)
	res, err := agent.Run(ctx, w.jm.input(agent.Input{
		Kind:  k,
		Task:  fmt.Sprintf("%s\nThe handout has %d pages.\n\n%s", w.heading, pages, outlineTask(w.note.Rules, w.pages, w.remarks, budget, storyReminder)),
		Check: func(raw json.RawMessage) error { return checkStory(raw, pages) },
	}))
	w.count(res)
	var r storyResult
	var first []store.NoteBlock
	switch {
	case agent.TooLong(err):
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(res.Value, &r); err != nil {
			return fmt.Errorf("study: note story: %w", err)
		}
		w.plan = notePlan{Story: r.Story, Closing: closingHeading + "\n\n" + cleanNote(r.Closing, w.pages)}
		first = []store.NoteBlock{{PageFrom: 1, PageTo: 1, Markdown: cleanNote(storyMarkdown(r), w.pages), Tag: store.TagStory}}
		w.suggest(ctx, r.Memory)
	}
	return w.keepPlan(ctx, r.Title, first)
}

// storyTask writes the pages of a part for a run of PageNote: the beats of
// the story they are in, the pages as noteTask writes them, and what the
// class transcripts say on them. heard says whether there is any of that.
func (w *noteWriter) storyTask(part notePart) (string, []llm.Image, bool) {
	var b strings.Builder
	if w.note.Rules != "" {
		b.WriteString(w.note.Rules + "\n\n")
	}
	var beats []storyBeat
	for _, s := range w.plan.Story {
		if s.To >= part.from && s.From <= part.to {
			beats = append(beats, s)
		}
	}
	if len(beats) > 0 {
		b.WriteString("The steps of the lecture's story these pages are in, as planned from the whole handout:\n")
		for _, s := range beats {
			fmt.Fprintf(&b, "- pages %d to %d: %s\n", s.From, s.To, oneLine(s.Title))
		}
		b.WriteString("\n")
	}
	pages, pictures := noteTask("", w.pages, part, w.images)
	b.WriteString(pages)
	remarks := pickRemarks(w.remarks, part.from, part.to, noteRemarkTokens)
	b.WriteString(remarkText(remarks, "What the professor said in class on these pages"))
	if len(remarks) == 0 {
		b.WriteString("No class transcript is given with this run: remarks stay empty and untaught false.\n")
	}
	if w.note.Rules != "" {
		b.WriteString("\n" + storyReminder)
	}
	return b.String(), pictures, len(remarks) > 0
}
