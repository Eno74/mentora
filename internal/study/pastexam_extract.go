package study

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"harness/internal/agent"
	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/queue"
	"harness/internal/study/search"
	"harness/internal/study/store"
)

// Reading the questions out of a past exam.
//
// The model is given the exam line by line, each line numbered, and says for
// each question which lines it is (from_line to to_line). It never has to say
// where on a page something is: the server knows where each line of a PDF
// stands (extract.ReadExam) and works out the area of the question from its
// lines, with the figures between them. That area is what the page cuts out
// of the original to show the question as it was printed. Of a text (a text
// or Markdown file, text pasted in) the lines themselves are the reference.
// A page that is only a picture (a photo, a scan) goes to the model as a
// picture, and there the model marks each question with a box.
//
// An exam longer than one answer can hold is read in parts of consecutive
// lines. Each part is followed by the lines after it, as context only, so a
// question that starts near the end of a part is still read whole.

// Bounds of reading one past exam.
const (
	// pastPartTokens is the estimated size of the lines one run reads. A run
	// writes the questions out again, so its answer is about as long.
	pastPartTokens = 3_500
	// pastAheadTokens is how much of what follows a part is given with it.
	pastAheadTokens = 700
	// pastPartPictures is how many picture pages one run reads.
	pastPartPictures = 3
	// pastJobTokens caps what reading one exam may spend, input and output
	// over all its runs: a few times MaxPastExamTokens read once and written
	// once.
	pastJobTokens = 600_000

	pastScans     = store.MaxPastExamFiles // scanned pages read as pictures
	pastScanBytes = 40 << 20
)

var pastQuestionSchema = agent.Schema{
	Type:     "object",
	Required: []string{"number", "kind", "body", "from_line", "to_line"},
	Properties: map[string]agent.Schema{
		"number": {Type: "string", Description: `The question's number as printed, such as "3" or "4-(a)"; at most 40 characters.`, MaxLength: 80},
		"kind": {Type: "string", Enum: pastQuestionKinds, Description: "choice: pick among listed choices. ox: true or false. short: a word, a number or a phrase. " +
			"blank: fill in a blank (of a sentence or of code). essay: explain or describe in sentences. code_output: say what a program prints, or that it does not compile. code: write code."},
		"topic":  {Type: "string", Description: "What the question is about, in a few words: one of the course's topics the task lists when one fits, else your own. In the language of the exam.", MaxLength: 160},
		"points": {Type: "number", Description: "The points the exam gives for it, or 0 when it does not say."},
		"body": {Type: "string", Description: "The question itself as Markdown: its instruction, passage, code (in a fenced block, indented as code is), tables, output examples, " +
			"its figures as ⟦그림 N⟧ and its blanks as ⟦label⟧ where they stand. Without its number, its choices and its answer. " +
			"When several questions share an instruction (\"(1~3) say whether each is true\"), each gets that instruction too.", MaxLength: maxPastBody},
		"choices":     {Type: "array", Description: "The choices of a choice question, in order, each without its mark (①, a., (1)). Empty otherwise.", Items: &agent.Schema{Type: "string", MaxLength: maxPastChoice}, MaxItems: maxPastChoices},
		"answer":      {Type: "string", Description: "The answer the exam itself gives, word for word; of a choice question the number of the right choice (1 for the first; \"2,4\" for several), of a true-or-false question O or X. Empty when the exam gives none: never work one out.", MaxLength: maxPastAnswer},
		"explanation": {Type: "string", Description: "The explanation or solution the exam itself gives, word for word. Empty when it gives none.", MaxLength: maxPastExplain},
		"from_line":   {Type: "integer", Description: "The number of the first line of the question (the line with its number or its instruction). 0 for a question on a picture page."},
		"to_line":     {Type: "integer", Description: "The number of its last line: the end of its text, code, choices and, when they follow it directly, its answer and explanation. 0 for a question on a picture page."},
		"page":        {Type: "integer", Description: "For a question on a picture page: that page's number. Else 0 or left out."},
		"box": {Type: "array", Description: "For a question on a picture page: the box around the whole question on the picture, as [left, top, right, bottom] in thousandths of the picture's width and height from its top left. Else left out.",
			Items: &agent.Schema{Type: "integer"}, MaxItems: 4},
		"figures": {Type: "array", Description: "For a question on a picture page: the box of each figure of the question its body names, ⟦그림 1⟧ first, as [left, top, right, bottom] in thousandths of the picture. Else left out.",
			Items: &agent.Schema{Type: "array", Items: &agent.Schema{Type: "integer"}, MaxItems: 4}, MaxItems: maxPastFigures},
	},
}

// PastExam reads the questions of one part of a past exam. It has no tools:
// the lines and pictures of the part are in the first message.
var PastExam = agent.Kind{
	Name: "past_exam",
	System: `You take the questions out of a past exam of a university course, so a student can practise on them one by one. Call ` + agent.SubmitTool + ` once with what you found.

The exam is in the message line by line, each line as "L<number>: <text>". A document's lines are between "=== page N ===" and "=== end of page N ===" and come as a program read them from the PDF: columns one after the other, code without its indentation, a formula in pieces. A page marked as a picture is attached as a picture and has no lines. A text or Markdown file has no pages.

` + untrusted + `

- Take every question, in order, and nothing else: not the title, the name fields, the rules of the exam or page numbers.
- A question with parts that are answered separately ((a), (b), ...) is one question per part when each part can be answered by itself, each with the shared text it needs; otherwise one question.
- Keep the question's words. Do not translate, shorten, correct or solve. Restore what reading the PDF broke: join lines of a sentence, put code back in a fenced block with indentation, write formulas between $ signs.
- Markdown in the source (fenced code, tables, formulas between $ signs) stays exactly as it is.
- answer and explanation are only what the exam itself prints (an answer key, a solution, "정답:", "해설:"). Where it prints none, leave them empty.
- A line that only says where an answer goes ("답:", "내 답:", a blank to write in) is not an answer.
- from_line and to_line are line numbers of this message. Only take a question whose first line is among the lines this run covers; lines given after them as context are there to finish such a question, never to start one.
- answers: when the exam has its answers apart from the questions (an answer key at the end, a solutions page), list each there with the number of its question, instead of or besides putting it in the question.
- What the exam prints that is not text comes as a mark in ⟦ ⟧ on a line of its own: ⟦그림 N⟧ is a figure (a picture or a drawing), ⟦(A)⟧ or ⟦ ⟧ a box printed to fill in, a blank, with its label. Write each mark in the body exactly as it comes and exactly where it stands among the lines: a blank inside code stays inside the code block, on its own line, indented as the code around it. The student sees a figure cut out of the original there and a blank as a box.
- A figure stays a figure even when you can see it: never leave out its mark. When an attached picture of a figure shows text the question needs (a program's output, a table, labels and values), also write that text under the mark: an output as a fenced code block.
- An output example ("Result", "실행 결과", "출력 예시") is part of its question, with all of its text or its figure.
- Text between "[[covered: " and "]]" is hidden in the printed exam under something drawn over it: a blank whose answer the file still holds. Write ⟦ ⟧ in its place, never the hidden text; when it is plainly the answer of the question, it is the answer.
- On a picture page, write ⟦그림 1⟧, ⟦그림 2⟧, ... where the question's figures stand (a diagram, a graph, a picture; not what you wrote out as text) and give their boxes in figures; a blank as ⟦label⟧.`,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"questions"},
		Properties: map[string]agent.Schema{
			"questions": {Type: "array", Description: "The questions whose first line this run covers, in order.", Items: &pastQuestionSchema, MaxItems: 120},
			"answers": {Type: "array", Description: "Answers the exam gives apart from their questions. Usually empty.", Items: &agent.Schema{
				Type:     "object",
				Required: []string{"number", "answer"},
				Properties: map[string]agent.Schema{
					"number":      {Type: "string", MaxLength: 80},
					"answer":      {Type: "string", MaxLength: maxPastAnswer},
					"explanation": {Type: "string", MaxLength: maxPastExplain},
				},
			}, MaxItems: 300},
		},
	},
	Limits: agent.Limits{
		// submit, and room for corrections.
		MaxSteps: 3,
		// A part is at most pastPartTokens of lines with what follows them and
		// its pictures, sent once per step, and written out about once.
		MaxTokens: 120_000,
		// MaxOutputTokens is the model's own limit (jobModel.input).
		MaxToolOutput: 1 << 16,
	},
}

// pastLine is one line of a past exam as the model reads it.
type pastLine struct {
	page int // 0 in a text
	text string
	// box is where the line is on its page; placed is false when that is not
	// known (a text, a document whose PDF has no text).
	box    extract.Box
	placed bool
	// blank: the line is a box drawn to fill in, text its label ("(A)").
	blank bool
	// figure is the figure of the source the line stands for (from 1 in
	// pastSource.shown); 0 for a line of text.
	figure int
}

// pastFigure is a figure of a document a question may show by itself.
type pastFigure struct {
	page int
	box  extract.Box
	// picture: a picture, not a drawing; image is that picture when it could
	// be taken out of the file, for a model that reads pictures.
	picture bool
	image   *llm.Image
}

// pastPicture is a page read as a picture.
type pastPicture struct {
	page  int
	image llm.Image
	// box is where the picture is on the page.
	box extract.Box
}

// pastSource is a past exam as it is read: its lines, numbered from 1 in
// order, its picture pages, and where the figures of its pages are.
type pastSource struct {
	lines    []pastLine
	pictures []pastPicture
	figures  map[int][]extract.Box
	// shown are the figures lines stand for, numbered from 1.
	shown []pastFigure
	// text says the source is a text: a question is found by its lines.
	text bool
}

var wholePage = extract.Box{X: 0, Y: 0, W: 1, H: 1}

// pastSourceOf reads the sources of a set for a job.
func (s *Service) pastSourceOf(ctx context.Context, exam store.PastExam) (*pastSource, error) {
	src := &pastSource{figures: map[int][]extract.Box{}}
	page := 0
	for _, f := range exam.Files {
		switch f.Kind {
		case "text":
			src.text = true
			for _, line := range strings.Split(f.Text, "\n") {
				src.lines = append(src.lines, pastLine{text: strings.TrimRight(line, " \t\r")})
			}
		case "image":
			data, err := s.Files.read(f.File, MaxImageBytes)
			if err != nil {
				return nil, err
			}
			page++
			src.pictures = append(src.pictures, pastPicture{page: page, image: llm.Image{MediaType: f.MediaType, Data: data}, box: wholePage})
		case "pdf":
			file, err := s.Files.root.Open(f.File)
			if err != nil {
				return nil, err
			}
			read, err := extract.ReadExam(ctx, file, extract.ExamLimits{MaxPages: MaxPastExamPages, MaxChars: MaxPastExamChars * 2,
				MaxImages: pastScans, MaxImageBytes: pastScanBytes, Timeout: ExtractTimeout})
			file.Close()
			if err != nil {
				return nil, &queue.Failure{Code: "unreadable", Message: "The PDF could not be read again."}
			}
			placed := 0
			for _, p := range read.Pages {
				placed += len(p.Lines)
			}
			// A PDF made of an HWP document may draw its letters as shapes:
			// its text is then the document's own, known page by page only.
			var paged []search.Page
			if placed == 0 {
				paged = search.Pages(f.Text)
			}
			for i, p := range read.Pages {
				n := page + i + 1
				first := len(src.shown)
				for _, f := range p.Shown {
					shown := pastFigure{page: n, box: f.Box, picture: f.Picture}
					if f.Image != nil {
						shown.image = &llm.Image{MediaType: f.Image.MediaType, Data: f.Image.Data}
					}
					src.shown = append(src.shown, shown)
				}
				for _, l := range p.Lines {
					line := pastLine{page: n, text: l.Text, box: l.Box, placed: true, blank: l.Kind == extract.LineBlank}
					if l.Kind == extract.LineFigure {
						line.figure = first + l.Figure
					}
					src.lines = append(src.lines, line)
				}
				src.figures[n] = p.Figures
				if p.Scan != nil && len(p.Lines) == 0 && paged == nil {
					src.pictures = append(src.pictures, pastPicture{page: n, image: llm.Image{MediaType: p.Scan.MediaType, Data: p.Scan.Data}, box: p.ScanBox})
				}
			}
			for _, p := range paged {
				for _, line := range strings.Split(p.Text, "\n") {
					if line = strings.TrimSpace(line); line != "" {
						src.lines = append(src.lines, pastLine{page: page + p.N, text: line})
					}
				}
			}
			page += f.Pages
		}
	}
	return src, nil
}

// pastPart is what one run reads: the lines from to to (numbers from 1,
// inclusive; 0 and 0 for none), then the lines up to ahead as context, and
// the picture pages.
type pastPart struct {
	from, to, ahead int
	pictures        []pastPicture
}

var questionStart = regexp.MustCompile(`^\s*(?:#{1,6}\s*)?(?:\*\*)?(?:\(?\d{1,3}[.)\]]|\[\d{1,3}\]|문제\s*\d|문\s*\d|Q\s*\d|Problem\s*\d|Question\s*\d|\d{1,3}\s*번)`)

// pastParts cuts a source into the parts its runs read: lines up to budget
// estimated tokens a part, cut where a page or a question starts when one
// does in the last third of the part, each followed by up to ahead tokens of
// what comes after it; and the picture pages, perRun to a part.
func pastParts(src *pastSource, budget, ahead, perRun int) []pastPart {
	var parts []pastPart
	cost := func(i int) int { return llm.EstimateTokens(src.lines[i].text) + 4 }
	for start := 0; start < len(src.lines); {
		used, end := 0, start
		for end < len(src.lines) && (end == start || used+cost(end) <= budget) {
			used += cost(end)
			end++
		}
		if end < len(src.lines) {
			// The best place to cut in the last third: a new page, else a line
			// that starts a question, else after an empty line.
			floor := start + (end-start)*2/3
			best, rank := end, 0
			for i := end; i > floor; i-- {
				r := 0
				switch {
				case src.lines[i].page != src.lines[i-1].page:
					r = 3
				case questionStart.MatchString(src.lines[i].text):
					r = 2
				case strings.TrimSpace(src.lines[i-1].text) == "":
					r = 1
				}
				if r > rank {
					best, rank = i, r
				}
			}
			end = best
		}
		part := pastPart{from: start + 1, to: end, ahead: end}
		for used = 0; part.ahead < len(src.lines) && used+cost(part.ahead) <= ahead; part.ahead++ {
			used += cost(part.ahead)
		}
		parts = append(parts, part)
		start = end
	}
	for i := 0; i < len(src.pictures); i += perRun {
		parts = append(parts, pastPart{pictures: src.pictures[i:min(i+perRun, len(src.pictures))]})
	}
	return parts
}

// pastFigurePictures is how many pictures of figures one run is given.
const pastFigurePictures = 8

// task writes a part as the model reads it. With vision, the pictures of the
// figures among its lines are attached.
func (src *pastSource) task(heading string, part pastPart, vision bool) (string, []llm.Image) {
	var images []llm.Image
	var b strings.Builder
	b.WriteString(heading)
	b.WriteByte('\n')
	if part.to > 0 {
		fmt.Fprintf(&b, "This run covers lines L%d to L%d of %d.", part.from, part.to, len(src.lines))
		if part.ahead > part.to {
			fmt.Fprintf(&b, " Lines L%d to L%d follow as context only: a question that starts in them is not yours.", part.to+1, part.ahead)
		}
		b.WriteString("\n\n")
		page := -1
		closePage := func() {
			if page > 0 {
				fmt.Fprintf(&b, "=== end of page %d ===\n", page)
			}
		}
		for i := part.from; i <= part.ahead; i++ {
			l := src.lines[i-1]
			if l.page != page {
				closePage()
				if page = l.page; page > 0 {
					fmt.Fprintf(&b, "=== page %d ===\n", page)
				}
			}
			if i == part.to+1 {
				b.WriteString("--- context only from here ---\n")
			}
			fmt.Fprintf(&b, "L%d: %s\n", i, src.lineText(l, vision, &images))
		}
		closePage()
	}
	for _, p := range part.pictures {
		images = append(images, p.image)
		fmt.Fprintf(&b, "=== page %d (a picture: the attached picture #%d) ===\n", p.page, len(images))
	}
	return b.String(), images
}

// lineText is a line as the model reads it: a blank box as ⟦its label⟧, a
// figure as ⟦그림 N⟧ with what the model can know of it. The picture of a
// figure the model is shown is added to images.
func (src *pastSource) lineText(l pastLine, vision bool, images *[]llm.Image) string {
	switch {
	case l.blank:
		label := strings.TrimSpace(l.text)
		if label == "" {
			label = " "
		}
		return "⟦" + label + "⟧ (a box printed to fill in)"
	case l.figure > 0 && l.figure <= len(src.shown):
		f := src.shown[l.figure-1]
		mark := fmt.Sprintf("⟦그림 %d⟧", l.figure)
		switch {
		case !f.picture:
			return mark + " (a drawing)"
		case vision && f.image != nil && len(*images) < pastFigurePictures:
			*images = append(*images, *f.image)
			return fmt.Sprintf("%s (a picture: the attached picture #%d)", mark, len(*images))
		}
		return mark + " (a picture you cannot see)"
	}
	return l.text
}

// pastFound is what a run submits.
type pastFound struct {
	Questions []pastFoundQuestion `json:"questions"`
	Answers   []struct {
		Number      string `json:"number"`
		Answer      string `json:"answer"`
		Explanation string `json:"explanation"`
	} `json:"answers"`
}

// pastFoundQuestion is a question a run found (pastQuestionSchema).
type pastFoundQuestion struct {
	Number      string   `json:"number"`
	Kind        string   `json:"kind"`
	Topic       string   `json:"topic"`
	Points      float64  `json:"points"`
	Body        string   `json:"body"`
	Choices     []string `json:"choices"`
	Answer      string   `json:"answer"`
	Explanation string   `json:"explanation"`
	FromLine    int      `json:"from_line"`
	ToLine      int      `json:"to_line"`
	Page        int      `json:"page"`
	Box         []int    `json:"box"`
	Figures     [][]int  `json:"figures"`
}

// pastAnswer is an answer an exam gives apart from its question.
type pastAnswer struct{ number, answer, explanation string }

// questions turns what a run found in part into questions with where they
// are in the source. A question that starts outside the part's own lines, or
// that has no text, is left out.
func (src *pastSource) questions(part pastPart, found pastFound) ([]store.PastQuestion, []pastAnswer) {
	var out []store.PastQuestion
	for _, f := range found.Questions {
		q := store.PastQuestion{
			Number: cleanName(f.Number, 40), Kind: f.Kind, Topic: cleanName(f.Topic, 80), Points: f.Points,
			Body:        cleanText(f.Body, maxPastBody),
			Answer:      cleanText(f.Answer, maxPastAnswer),
			Explanation: cleanText(f.Explanation, maxPastExplain),
			Choices:     []string{}, Regions: []store.PastRegion{}, Figures: []store.PastRegion{},
		}
		if q.Body == "" || !containsString(pastQuestionKinds, q.Kind) {
			continue
		}
		// The figures it shows, in the order the body names them.
		var figure func(n int) (store.PastRegion, bool)
		if part.to > 0 {
			figure = func(n int) (store.PastRegion, bool) {
				if n < 1 || n > len(src.shown) {
					return store.PastRegion{}, false
				}
				f := src.shown[n-1]
				return padRegion(f.page, f.box), true
			}
		} else {
			figure = func(n int) (store.PastRegion, bool) {
				for _, p := range part.pictures {
					if p.page == f.Page && n >= 1 && n <= len(f.Figures) && len(f.Figures[n-1]) == 4 {
						r := pictureRegion(p, f.Figures[n-1])
						return r, r != pictureRegion(p, nil)
					}
				}
				return store.PastRegion{}, false
			}
		}
		q.Body, q.Figures = pastFigures(q.Body, figure)
		if q.Body == "" {
			continue
		}
		if q.Points < 0 || q.Points > 1000 {
			q.Points = 0
		}
		if q.Kind == "choice" {
			for _, c := range f.Choices {
				if c = cleanText(c, maxPastChoice); c != "" && len(q.Choices) < maxPastChoices {
					q.Choices = append(q.Choices, c)
				}
			}
		}
		if part.to > 0 {
			// One that starts in the context, or nowhere, is not this run's.
			if f.FromLine < part.from || f.FromLine > part.to {
				continue
			}
			to := min(max(f.ToLine, f.FromLine), part.ahead)
			if src.text {
				q.LineFrom, q.LineTo = f.FromLine, to
			} else {
				q.Regions = src.regions(f.FromLine, to)
			}
		} else {
			for _, p := range part.pictures {
				if p.page == f.Page {
					q.Regions = []store.PastRegion{pictureRegion(p, f.Box)}
				}
			}
			// A question the model did not place stays, without an area, when
			// the part is one picture; with several it cannot be told apart.
			if len(q.Regions) == 0 && len(part.pictures) == 1 {
				q.Regions = []store.PastRegion{pictureRegion(part.pictures[0], nil)}
			}
		}
		out = append(out, q)
	}
	var answers []pastAnswer
	for _, a := range found.Answers {
		if n, text := pastNumber(a.Number), cleanText(a.Answer, maxPastAnswer); n != "" && text != "" {
			answers = append(answers, pastAnswer{n, text, cleanText(a.Explanation, maxPastExplain)})
		}
	}
	return out, answers
}

// figureMark is how a body names a figure: ⟦그림 3⟧.
var figureMark = regexp.MustCompile(`⟦그림\s*(\d{1,3})⟧`)

// pastFigures turns the figures a body names, by the numbers of the source
// (figure says where each is), into the question's own: its list of figures
// and its body naming them by their place in that list, from 1. A mark of no
// figure goes, as do marks past maxPastFigures.
func pastFigures(body string, figure func(n int) (store.PastRegion, bool)) (string, []store.PastRegion) {
	figures := []store.PastRegion{}
	own := map[int]int{}
	body = figureMark.ReplaceAllStringFunc(body, func(mark string) string {
		n, _ := strconv.Atoi(figureMark.FindStringSubmatch(mark)[1])
		if k, ok := own[n]; ok {
			return fmt.Sprintf("⟦그림 %d⟧", k)
		}
		r, ok := figure(n)
		if !ok || len(figures) >= maxPastFigures {
			return ""
		}
		figures = append(figures, r)
		own[n] = len(figures)
		return fmt.Sprintf("⟦그림 %d⟧", len(figures))
	})
	return strings.TrimSpace(body), figures
}

// padRegion is a figure's place with a little of the page around it.
func padRegion(page int, b extract.Box) store.PastRegion {
	const pad = 0.004
	x0, y0 := max(b.X-pad, 0), max(b.Y-pad, 0)
	x1, y1 := min(b.X+b.W+pad, 1), min(b.Y+b.H+pad, 1)
	return store.PastRegion{Page: page, X: round4(x0), Y: round4(y0), W: round4(x1 - x0), H: round4(y1 - y0)}
}

// pastNumber is a question's number as it is compared: digits, letters and
// what separates them, without spaces, marks around it or a trailing "번".
func pastNumber(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
			b.WriteRune(r)
		}
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(b.String(), "문제"), "q"), "번")
}

// Padding of an area around its lines, in fractions of the page.
const (
	padX = 0.012
	padY = 0.007
)

// regions is where the lines from to to stand on their pages, one area a
// page: around the lines, taking in the figures that stand between the first
// line and the next line under the last, in the question's column. Lines
// whose place is not known give their whole page.
func (src *pastSource) regions(from, to int) []store.PastRegion {
	type span struct {
		page           int
		x0, y0, x1, y1 float64
		whole          bool
	}
	var spans []*span
	inRange := map[int]bool{}
	for i := from; i <= to && i <= len(src.lines); i++ {
		l := src.lines[i-1]
		if l.page == 0 {
			continue
		}
		inRange[i] = true
		var s *span
		if n := len(spans); n > 0 && spans[n-1].page == l.page {
			s = spans[n-1]
		} else {
			s = &span{page: l.page, x0: 1, y0: 1}
			spans = append(spans, s)
		}
		if !l.placed {
			s.whole = true
			continue
		}
		s.x0, s.y0 = min(s.x0, l.box.X), min(s.y0, l.box.Y)
		s.x1, s.y1 = max(s.x1, l.box.X+l.box.W), max(s.y1, l.box.Y+l.box.H)
	}
	out := []store.PastRegion{}
	for _, s := range spans {
		if s.whole || s.x1 <= s.x0 || s.y1 <= s.y0 {
			out = append(out, store.PastRegion{Page: s.page, X: 0, Y: 0, W: 1, H: 1})
			continue
		}
		// The next line of the page under the question, in its column: what
		// is drawn between is the question's.
		under := 1.0
		for i, l := range src.lines {
			if l.page != s.page || !l.placed || inRange[i+1] {
				continue
			}
			overlap := min(s.x1, l.box.X+l.box.W) - max(s.x0, l.box.X)
			if l.box.Y >= s.y1-0.002 && overlap > 0 {
				under = min(under, l.box.Y)
			}
		}
		for _, f := range src.figures[s.page] {
			middle := f.Y + f.H/2
			overlap := min(s.x1, f.X+f.W) - max(s.x0, f.X)
			if middle >= s.y0 && middle < under && overlap > 0 {
				s.x0, s.y0 = min(s.x0, f.X), min(s.y0, f.Y)
				s.x1, s.y1 = max(s.x1, f.X+f.W), max(s.y1, min(f.Y+f.H, under))
			}
		}
		x0, y0 := max(s.x0-padX, 0), max(s.y0-padY, 0)
		x1, y1 := min(s.x1+padX, 1), min(s.y1+padY, 1)
		out = append(out, store.PastRegion{Page: s.page, X: round4(x0), Y: round4(y0), W: round4(x1 - x0), H: round4(y1 - y0)})
	}
	return out
}

func round4(v float64) float64 { return float64(int(v*10000+0.5)) / 10000 }

// pictureRegion is the area of a question on a picture page from the box the
// model drew on the picture (thousandths of the picture), or the whole
// picture when it drew none that makes sense.
func pictureRegion(p pastPicture, box []int) store.PastRegion {
	whole := store.PastRegion{Page: p.page, X: round4(p.box.X), Y: round4(p.box.Y), W: round4(p.box.W), H: round4(p.box.H)}
	if len(box) != 4 {
		return whole
	}
	left, top, right, bottom := float64(box[0])/1000, float64(box[1])/1000, float64(box[2])/1000, float64(box[3])/1000
	left, top, right, bottom = max(left-padX, 0), max(top-padY, 0), min(right+padX, 1), min(bottom+padY, 1)
	if right-left < 0.02 || bottom-top < 0.01 {
		return whole
	}
	return store.PastRegion{Page: p.page,
		X: round4(p.box.X + left*p.box.W), Y: round4(p.box.Y + top*p.box.H),
		W: round4((right - left) * p.box.W), H: round4((bottom - top) * p.box.H)}
}

// runPastExam reads the questions of a set, part by part, and puts them in
// the place of those the set had.
func (s *Service) runPastExam(ctx context.Context, job queue.Job) (json.RawMessage, error) {
	var in JobInput
	if err := json.Unmarshal(job.Payload, &in); err != nil {
		return nil, fmt.Errorf("study: job payload: %w", err)
	}
	gone := &queue.Failure{Code: "past_exam_missing", Message: "The past exam no longer exists."}
	us := s.Store.ForUser(job.UserID)
	defer s.afterPastReading(ctx, us, job.ID)
	exam, err := us.PastExamSources(ctx, in.ExamID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, gone
	}
	if err != nil {
		return nil, err
	}
	course, err := us.Course(ctx, exam.CourseID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, gone
	}
	if err != nil {
		return nil, err
	}
	m, err := s.jobModel(ctx, us, fmt.Sprintf("job %d", job.ID), in.Provider)
	if err != nil {
		return nil, err
	}
	var only *store.PastQuestion
	if in.QuestionID != 0 {
		q, owner, err := us.PastQuestion(ctx, in.QuestionID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && owner.ID != exam.ID) {
			return nil, &queue.Failure{Code: "past_question_missing", Message: "The question no longer exists."}
		}
		if err != nil {
			return nil, err
		}
		only = &q
	}
	src, err := s.pastSourceOf(ctx, exam)
	if err != nil {
		return nil, err
	}
	if len(src.pictures) > 0 && !m.info.Images(m.model) && m.delegate == nil {
		return nil, &queue.Failure{Code: "no_vision", Message: "The model does not read pictures, and this past exam has pages that are pictures."}
	}
	if len(src.lines) == 0 && len(src.pictures) == 0 {
		return nil, &queue.Failure{Code: "no_text", Message: "Nothing could be read from this past exam."}
	}
	topics, err := s.pastTopics(ctx, us, exam.CourseID)
	if err != nil {
		return nil, err
	}
	heading, _ := json.Marshal(map[string]any{"course": course.Name, "exam": PastLabel(exam), "file": exam.Name, "course_topics": topics})

	out := JobOutput{Title: exam.Name, Provider: in.Provider, Model: m.model}
	var questions []store.PastQuestion
	var answers []pastAnswer
	parts := pastParts(src, pastPartTokens, pastAheadTokens, pastPartPictures)
	if only != nil {
		part, ok := src.partOf(*only)
		if !ok {
			return nil, &queue.Failure{Code: "past_question_unplaced", Message: "Where the question stands in its exam is not known, so it cannot be read again alone. Read the whole exam again."}
		}
		parts = []pastPart{part}
	}
	vision := m.info.Images(m.model) || m.delegate != nil
	for len(parts) > 0 {
		part := parts[0]
		kind := PastExam
		kind.Limits.MaxTokens = min(kind.Limits.MaxTokens, pastJobTokens-out.InputTokens-out.OutputTokens)
		if kind.Limits.MaxTokens <= 0 {
			return nil, failure(job, &agent.StopError{Reason: agent.ReasonTokens})
		}
		task, images := src.task(string(heading), part, vision)
		res, err := agent.Run(ctx, m.input(agent.Input{Kind: kind, Task: task, Images: images}))
		if res != nil {
			out.InputTokens += res.Usage.InputTokens
			out.OutputTokens += res.Usage.OutputTokens
		}
		// A part whose questions do not fit one answer is read again as its
		// two halves, in its place.
		if agent.TooLong(err) {
			if halves := halvePastPart(src, part); len(halves) > 1 {
				parts = append(halves, parts[1:]...)
				continue
			}
		}
		if err != nil {
			return nil, failure(job, err)
		}
		var found pastFound
		if err := json.Unmarshal(res.Value, &found); err != nil {
			return nil, fmt.Errorf("study: past exam result: %w", err)
		}
		q, a := src.questions(part, found)
		questions, answers = append(questions, q...), append(answers, a...)
		out.Parts++
		parts = parts[1:]
	}
	questions = withPastAnswers(questions, answers)
	if only != nil {
		q, ok := pastPick(questions, only.Number)
		if !ok {
			return nil, &queue.Failure{Code: "past_question_not_read", Message: "The question was not found where it stands in the exam."}
		}
		if err := us.RereadPastQuestion(ctx, only.ID, q); errors.Is(err, store.ErrNotFound) {
			return nil, &queue.Failure{Code: "past_question_missing", Message: "The question no longer exists."}
		} else if err != nil {
			return nil, err
		}
		out.Questions = 1
		return json.Marshal(out)
	}
	if len(questions) > store.MaxPastQuestions {
		questions = questions[:store.MaxPastQuestions]
	}
	if err := us.ReplacePastQuestions(ctx, exam.ID, questions, samePastNumber); errors.Is(err, store.ErrNotFound) {
		return nil, gone
	} else if err != nil {
		return nil, err
	}
	out.Questions = len(questions)
	return json.Marshal(out)
}

// samePastNumber tells whether two questions have the same number.
func samePastNumber(a, b string) bool {
	n := pastNumber(a)
	return n != "" && n == pastNumber(b)
}

// pastPick is the question of number among what a run read where a question
// stands: the one of that number, else the only one read.
func pastPick(questions []store.PastQuestion, number string) (store.PastQuestion, bool) {
	for _, q := range questions {
		if samePastNumber(q.Number, number) {
			return q, true
		}
	}
	if len(questions) == 1 {
		return questions[0], true
	}
	return store.PastQuestion{}, false
}

// partOf is what is read to read one question again: its lines (of a text,
// or those of a document in its areas), or the picture page it is on.
func (src *pastSource) partOf(q store.PastQuestion) (pastPart, bool) {
	from, to := 0, 0
	if src.text {
		if q.LineFrom >= 1 && q.LineTo >= q.LineFrom && q.LineTo <= len(src.lines) {
			from, to = q.LineFrom, q.LineTo
		}
	} else {
		for i, l := range src.lines {
			if !l.placed {
				continue
			}
			x, y := l.box.X+l.box.W/2, l.box.Y+l.box.H/2
			for _, r := range q.Regions {
				if r.Page == l.page && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
					if from == 0 {
						from = i + 1
					}
					to = i + 1
					break
				}
			}
		}
	}
	if from > 0 {
		part := pastPart{from: from, to: to, ahead: to}
		for used := 0; part.ahead < len(src.lines) && used < pastAheadTokens; part.ahead++ {
			used += llm.EstimateTokens(src.lines[part.ahead].text) + 4
		}
		return part, true
	}
	for _, r := range q.Regions {
		for _, p := range src.pictures {
			if p.page == r.Page {
				return pastPart{pictures: []pastPicture{p}}, true
			}
		}
	}
	return pastPart{}, false
}

// halvePastPart cuts a part in two: its lines at the middle, or its pictures.
func halvePastPart(src *pastSource, part pastPart) []pastPart {
	if n := len(part.pictures); n > 1 {
		return []pastPart{{pictures: part.pictures[:n/2]}, {pictures: part.pictures[n/2:]}}
	}
	if part.to-part.from < 8 {
		return nil
	}
	middle := part.from + (part.to-part.from)/2
	first := pastPart{from: part.from, to: middle, ahead: middle}
	for used := 0; first.ahead < len(src.lines) && used < pastAheadTokens; first.ahead++ {
		used += llm.EstimateTokens(src.lines[first.ahead].text) + 4
	}
	return []pastPart{first, {from: middle + 1, to: part.to, ahead: part.ahead}}
}

// withPastAnswers gives the questions that have no answer the one the exam
// lists apart for their number, when exactly one question has that number.
func withPastAnswers(questions []store.PastQuestion, answers []pastAnswer) []store.PastQuestion {
	byNumber := map[string][]int{}
	for i, q := range questions {
		if n := pastNumber(q.Number); n != "" {
			byNumber[n] = append(byNumber[n], i)
		}
	}
	for _, a := range answers {
		at := byNumber[a.number]
		if len(at) != 1 {
			continue
		}
		q := &questions[at[0]]
		if q.Answer == "" {
			q.Answer = a.answer
		}
		if q.Explanation == "" {
			q.Explanation = a.explanation
		}
	}
	return questions
}

// pastTopics are the topics of the course's weeks, for the model to name a
// question's topic by: the same words over all the course's past exams.
func (s *Service) pastTopics(ctx context.Context, us *store.UserStore, courseID int64) ([]string, error) {
	weeks, err := us.Weeks(ctx, courseID)
	if err != nil {
		return nil, err
	}
	topics := []string{}
	used := 0
	for _, w := range weeks {
		t := cleanName(w.Topic, 80)
		if t == "" || containsString(topics, t) || used+utf8.RuneCountInString(t) > 2_000 {
			continue
		}
		used += utf8.RuneCountInString(t)
		topics = append(topics, t)
	}
	return topics, nil
}
