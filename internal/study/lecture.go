package study

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"

	"harness/internal/agent"
	"harness/internal/extract"
	"harness/internal/llm"
	"harness/internal/queue"
	"harness/internal/study/store"
	"harness/internal/tenant"
)

// A lecture note is the whole of one lecture PDF as a study note, written page
// by page (the owner's rules for it: every page, text inside pictures as text,
// covered blanks restored, bold only where the original is bold, guessed
// blanks highlighted). Every block of the note keeps the pages it was written
// from, so the page can show the PDF and the note side by side and switch
// between them at the same place.
//
// The PDF is read again for the note (extract.ReadLecture): bold, covered text
// and pictures are not in the stored text a summary reads. It is read in parts
// of a few pages; each part is saved as soon as it is written, so a failed or
// cancelled job is resumed from the first page not yet written.

// Bounds of a lecture note job.
const (
	notePartPages  = 10     // pages per run at most
	notePartTokens = 12_000 // estimated tokens of page text per run at most
	notePartImages = 20     // pictures per run at most

	noteImages     = 300      // pictures taken from one PDF
	noteImageBytes = 48 << 20 // bytes of those pictures
)

// LectureNote writes the note of one part of a lecture PDF. It has no tools:
// the part's pages and pictures are in the first message.
var LectureNote = agent.Kind{
	Name: "lecture_note",
	System: `You turn the pages of a lecture handout (slides exported to PDF) into a study note that a student reads instead of the handout.

The pages of this run are in the message, each between "=== page N ===" and "=== end of page N ===", with the pictures the pages show attached. Write the note for these pages and call ` + agent.SubmitTool + ` once.

` + untrusted + `

The note leaves nothing out:
- Every page of this run is in a block or, only if it holds nothing to study (a blank page, a closing "thank you" page, a cover page that only repeats the title), in skipped with the reason.
- Everything on a page goes in: every sentence, list item, table cell, number, example, label and caption. Restructure it into clear Markdown (headings, lists, tables), but do not summarize anything away.
- Pictures: read the text inside each picture of a page and write its facts, numbers, names, labels and captions into the block as text (sentences, lists or tables). For a picture that is only a diagram, say in a sentence what it shows. Never link or embed a picture. Where a page says it shows pictures you cannot see, write the line "> 그림 N개: 그림 속 글자는 이 노트에 옮기지 못했습니다." (in the note's language) in its block.

Marks in the page text:
- **bold** marks text that is bold in the original. Use ** in the note only for that text, as it is bold in the original. Never make anything else bold: bold in the note means "bold in the handout", which students treat as a sign of what the exam asks. Headings (#) are not bold.
- [[covered: X]] marks text that is in the page but hidden under an annotation or a box: the answer of a fill-in-the-blank. Write X in its place as plain text, without the mark, and end the block with a line "> 가려진 칸 복원: X, Y" (in the note's language) listing them.
- A blank that is visible in a page (underscores, empty brackets) and has no covered text is a real blank. Fill it only when the page and its context leave no doubt, and then write the guess as ==guess==. Otherwise leave ___ and add (후보: …) with the candidates. Use ==…== for nothing else.

Format:
- blocks: in page order. A block is one page (from = to = N) or a few consecutive pages that continue one topic (from to to). Its markdown is the note of exactly those pages.
- Write in the main language of the pages. Formulas between $ signs ($x^2$; $$…$$ for a formula on its own line), exact as in the page.
- No HTML. No images. No page numbers in the markdown: the blocks carry them.
- title: a short title for the whole lecture, from its first pages.
- memory: usually empty; see its description.

` + memoryRule + ` Follow it where it does not contradict the rules above; the rules on bold, covered text, blanks, pictures and blocks always hold.`,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"title", "blocks", "skipped"},
		Properties: map[string]agent.Schema{
			"title": {Type: "string", Description: "A short title for the lecture, at most 120 characters.", MaxLength: 200},
			"blocks": {Type: "array", Description: "The note, in page order.", Items: &agent.Schema{
				Type:     "object",
				Required: []string{"from", "to", "markdown"},
				Properties: map[string]agent.Schema{
					"from":     {Type: "integer", Description: "First page of the original this block is written from."},
					"to":       {Type: "integer", Description: "Last page of the original this block is written from; equal to from for one page."},
					"markdown": {Type: "string", Description: "The note of these pages as Markdown.", MaxLength: 60_000},
				},
			}, MaxItems: 200},
			"skipped": {Type: "array", Description: "Pages left out because they hold nothing to study, with the reason. Usually empty.", Items: &agent.Schema{
				Type:     "object",
				Required: []string{"page", "reason"},
				Properties: map[string]agent.Schema{
					"page":   {Type: "integer"},
					"reason": {Type: "string", MaxLength: 200},
				},
			}, MaxItems: 50},
			"memory": {Type: "string", Description: "Only if these pages say how the course's exam is made (what it covers, whether it asks what the handout does not have, the form of its questions) and the student's memory does not say it yet: that, as one short sentence for the student to keep in mind, in the language of the pages. Never about the content of a page. Otherwise empty or left out.", MaxLength: 1000},
		},
	},
	Limits: agent.Limits{
		// submit, and room for corrections.
		MaxSteps: 4,
		// A part is at most notePartTokens of text plus its pictures, sent once
		// per step.
		MaxTokens:       600_000,
		MaxOutputTokens: 32_000,
		MaxToolOutput:   1 << 16,
	},
}

// noteResult is what LectureNote submits.
type noteResult struct {
	Title  string `json:"title"`
	Blocks []struct {
		From     int    `json:"from"`
		To       int    `json:"to"`
		Markdown string `json:"markdown"`
	} `json:"blocks"`
	Skipped []struct {
		Page   int    `json:"page"`
		Reason string `json:"reason"`
	} `json:"skipped"`
	Memory string `json:"memory"`
}

// StartLectureNote starts a new version of the lecture note of the user's PDF
// material. Earlier versions stay as they are.
func (s *Service) StartLectureNote(ctx context.Context, us *store.UserStore, materialID int64, provider string) (store.LectureNote, error) {
	m, _, err := us.MaterialFile(ctx, materialID)
	if err != nil {
		return store.LectureNote{}, storeError(err)
	}
	if m.Kind != "pdf" {
		return store.LectureNote{}, problem(http.StatusBadRequest, "not_pdf", "Lecture notes are made from PDF materials.")
	}
	if err := s.checkProvider(ctx, us, provider); err != nil {
		return store.LectureNote{}, err
	}
	// The memory is kept with the version, so a resumed one goes on with it.
	rules, err := s.memory(ctx, us, m.CourseID, memoryKinds...)
	if err != nil {
		return store.LectureNote{}, storeError(err)
	}
	note, err := us.CreateLectureNote(ctx, materialID, m.Pages, provider, rules, func(tx tenant.DB, noteID int64) (int64, error) {
		job, err := s.Queue.ForUser(us.UserID()).In(tx).Enqueue(ctx, LectureNote.Name, CourseSubject(m.CourseID),
			JobInput{CourseID: m.CourseID, MaterialIDs: []int64{materialID}, Provider: provider, NoteID: noteID})
		return job.ID, err
	})
	return note, noteError(err)
}

// ResumeLectureNote goes on writing an unfinished version of a lecture note
// whose job failed or was cancelled, from its first page not yet written.
func (s *Service) ResumeLectureNote(ctx context.Context, us *store.UserStore, noteID int64, provider string) (store.LectureNote, error) {
	note, err := us.LectureNote(ctx, noteID)
	if err != nil {
		return store.LectureNote{}, storeError(err)
	}
	m, _, err := us.MaterialFile(ctx, note.MaterialID)
	if err != nil {
		return store.LectureNote{}, storeError(err)
	}
	if err := s.checkProvider(ctx, us, provider); err != nil {
		return store.LectureNote{}, err
	}
	jobs := s.Queue.ForUser(us.UserID())
	note, err = us.ResumeLectureNote(ctx, noteID, provider,
		func(tx tenant.DB, jobID int64) (bool, error) {
			job, err := jobs.In(tx).Get(ctx, jobID)
			if errors.Is(err, queue.ErrNotFound) {
				return false, nil
			}
			return job.Status == queue.Queued || job.Status == queue.Running, err
		},
		func(tx tenant.DB) (int64, error) {
			job, err := jobs.In(tx).Enqueue(ctx, LectureNote.Name, CourseSubject(m.CourseID),
				JobInput{CourseID: m.CourseID, MaterialIDs: []int64{m.ID}, Provider: provider, NoteID: noteID})
			return job.ID, err
		})
	return note, noteError(err)
}

func noteError(err error) error {
	switch {
	case errors.Is(err, queue.ErrTooMany):
		return problem(http.StatusTooManyRequests, "too_many_jobs", "Too many jobs are waiting. Wait for one to finish.")
	case errors.Is(err, store.ErrConflict):
		return problem(http.StatusConflict, "note_busy", "This note is finished or is being written.")
	}
	return storeError(err)
}

// checkProvider refuses a provider that is unknown or has no stored key.
func (s *Service) checkProvider(ctx context.Context, us *store.UserStore, provider string) error {
	if _, ok := s.provider(provider); !ok {
		return problem(http.StatusBadRequest, "unknown_provider", "This provider is not available.")
	}
	if _, _, err := us.SealedKey(ctx, provider); errors.Is(err, store.ErrNotFound) {
		return problem(http.StatusConflict, "key_missing", "No API key is stored for this provider.")
	} else if err != nil {
		return err
	}
	return nil
}

// OpenMaterialFile opens the stored original of the user's material.
func (s *Service) OpenMaterialFile(ctx context.Context, us *store.UserStore, id int64) (store.Material, *os.File, error) {
	m, file, err := us.MaterialFile(ctx, id)
	if err != nil {
		return store.Material{}, nil, storeError(err)
	}
	f, err := s.Files.root.Open(file)
	if err != nil {
		return store.Material{}, nil, err
	}
	return m, f, nil
}

// runLectureNote writes a lecture note from its first unwritten page on.
func (s *Service) runLectureNote(ctx context.Context, job queue.Job) (json.RawMessage, error) {
	var in JobInput
	if err := json.Unmarshal(job.Payload, &in); err != nil {
		return nil, fmt.Errorf("study: job payload: %w", err)
	}
	gone := &queue.Failure{Code: "material_missing", Message: "The material or its note no longer exists."}
	us := s.Store.ForUser(job.UserID)
	note, err := us.LectureNote(ctx, in.NoteID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, gone
	}
	if err != nil {
		return nil, err
	}
	course, err := us.Course(ctx, in.CourseID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, gone
	}
	if err != nil {
		return nil, err
	}
	m, file, err := s.OpenMaterialFile(ctx, us, note.MaterialID)
	if errors.Is(err, errNotFound) {
		return nil, gone
	}
	if err != nil {
		return nil, err
	}
	lecture, err := func() (extract.Lecture, error) {
		defer file.Close()
		return extract.ReadLecture(ctx, file, extract.LectureLimits{
			MaxPages: MaxPDFPages, MaxChars: MaxChars, MaxImages: noteImages, MaxImageBytes: noteImageBytes, Timeout: 2 * ExtractTimeout,
		})
	}()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &queue.Failure{Code: "unreadable", Message: "The PDF could not be read again."}
	}
	if len(lecture.Pages) != note.Pages {
		return nil, &queue.Failure{Code: "unreadable", Message: "The PDF could not be read again."}
	}

	jm, err := s.jobModel(ctx, us, fmt.Sprintf("job %d", job.ID), in.Provider)
	if err != nil {
		return nil, err
	}
	images := jm.info.Images(jm.model)
	budget := min(partBudget(jm.info.ContextWindow(jm.model), LectureNote.Limits.MaxOutputTokens), notePartTokens)
	parts := planNote(lecture.Pages, note.PagesDone+1, budget, images)
	out := JobOutput{Title: note.Title, Provider: in.Provider, Model: jm.model, Parts: len(parts)}
	heading, _ := json.Marshal(map[string]any{"course": course.Name, "material": m.Name, "pages": note.Pages})
	suggested := false

	for i, part := range parts {
		k := LectureNote
		k.Limits.MaxTokens = min(k.Limits.MaxTokens, jobTokenLimit-out.InputTokens-out.OutputTokens)
		if k.Limits.MaxTokens <= 0 {
			return nil, failure(job, &agent.StopError{Reason: agent.ReasonTokens})
		}
		task, pictures := noteTask(string(heading), note.Rules, lecture.Pages, part, images)
		res, err := agent.Run(ctx, jm.input(agent.Input{
			Kind:   k,
			Task:   fmt.Sprintf("%s\nThis run covers pages %d to %d of %d (part %d of %d still to write).\n\n%s", heading, part.from, part.to, note.Pages, i+1, len(parts), task),
			Images: pictures,
			Check:  func(raw json.RawMessage) error { return checkNote(raw, part.from, part.to) },
		}))
		if res != nil {
			out.InputTokens += res.Usage.InputTokens
			out.OutputTokens += res.Usage.OutputTokens
		}
		if err != nil {
			return nil, failure(job, err)
		}
		var result noteResult
		if err := json.Unmarshal(res.Value, &result); err != nil {
			return nil, fmt.Errorf("study: note result: %w", err)
		}
		saved, err := us.AddNotePart(ctx, note.ID, part.from, store.NotePart{
			JobID: job.ID, Title: cleanName(result.Title, 200), Model: jm.model, Blocks: noteBlocks(result, lecture.Pages),
			PagesDone: part.to, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens,
		})
		if errors.Is(err, store.ErrNotFound) {
			return nil, gone
		}
		if errors.Is(err, store.ErrConflict) {
			return nil, &queue.Failure{Code: "note_busy", Message: "Another job took over this note."}
		}
		if err != nil {
			return nil, err
		}
		out.Title = saved.Title
		if !suggested && strings.TrimSpace(result.Memory) != "" {
			suggested = true
			s.suggest(ctx, us, store.MemorySuggestion{CourseID: in.CourseID, Kind: "exam", Text: result.Memory, Source: "note", Origin: m.Name})
		}
	}
	return json.Marshal(out)
}

// notePart is the pages one run writes: from to to, counted from 1.
type notePart struct{ from, to int }

// planNote splits the pages from `from` on into runs of at most notePartPages
// pages, budget estimated tokens of text and notePartImages pictures. A page
// larger than that is a run of its own; pages are never cut.
func planNote(pages []extract.LecturePage, from, budget int, images bool) []notePart {
	var parts []notePart
	current := notePart{}
	tokens, pictures := 0, 0
	for n := from; n <= len(pages); n++ {
		t := llm.EstimateTokens(pages[n-1].Text) + 20
		p := 0
		if images {
			p = len(pages[n-1].Images)
			t += p * imageTokens
		}
		if current.from != 0 && (n-current.from >= notePartPages || tokens+t > budget || pictures+p > notePartImages) {
			parts = append(parts, current)
			current, tokens, pictures = notePart{}, 0, 0
		}
		if current.from == 0 {
			current.from = n
		}
		current.to = n
		tokens += t
		pictures += p
	}
	if current.from != 0 {
		parts = append(parts, current)
	}
	return parts
}

// noteTask writes the pages of a part for the model, and returns the pictures
// to attach in the order the text numbers them.
func noteTask(heading, rules string, pages []extract.LecturePage, part notePart, images bool) (string, []llm.Image) {
	var b strings.Builder
	if rules != "" {
		b.WriteString(rules + "\n\n")
	}
	var pictures []llm.Image
	for n := part.from; n <= part.to; n++ {
		p := pages[n-1]
		fmt.Fprintf(&b, "=== page %d ===\n%s\n", n, p.Text)
		shown := len(p.Images)
		if images && shown > 0 {
			numbers := make([]string, shown)
			for i, img := range p.Images {
				pictures = append(pictures, llm.Image{MediaType: img.MediaType, Data: img.Data})
				numbers[i] = fmt.Sprintf("#%d", len(pictures))
			}
			fmt.Fprintf(&b, "[This page shows the attached pictures %s.]\n", strings.Join(numbers, ", "))
			shown = 0
		}
		if unseen := shown + p.ImagesLeft; unseen > 0 {
			fmt.Fprintf(&b, "[This page shows %d pictures you cannot see.]\n", unseen)
		}
		if p.Covered > 0 {
			fmt.Fprintf(&b, "[%d stretches of text on this page were hidden under annotations or boxes; they are marked as covered.]\n", p.Covered)
		}
		fmt.Fprintf(&b, "=== end of page %d ===\n\n", n)
	}
	return b.String(), pictures
}

// checkNote accepts a part's note only if its blocks are in page order, stay
// within the part, and together with skipped cover every page of it.
func checkNote(raw json.RawMessage, from, to int) error {
	var r noteResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("the result is not the expected JSON")
	}
	if strings.TrimSpace(r.Title) == "" {
		return fmt.Errorf("title is empty")
	}
	covered := map[int]bool{}
	last := 0
	for i, block := range r.Blocks {
		if block.From < from || block.To > to || block.To < block.From {
			return fmt.Errorf("blocks[%d] has pages %d to %d; this run covers pages %d to %d, and from may not be after to", i, block.From, block.To, from, to)
		}
		if block.From < last {
			return fmt.Errorf("blocks[%d] starts at page %d, before the block before it; put the blocks in page order", i, block.From)
		}
		if strings.TrimSpace(block.Markdown) == "" {
			return fmt.Errorf("blocks[%d] is empty", i)
		}
		last = block.From
		for p := block.From; p <= block.To; p++ {
			covered[p] = true
		}
	}
	for i, s := range r.Skipped {
		if s.Page < from || s.Page > to || strings.TrimSpace(s.Reason) == "" {
			return fmt.Errorf("skipped[%d] must name a page from %d to %d and give a reason", i, from, to)
		}
		covered[s.Page] = true
	}
	var missing []string
	for p := from; p <= to; p++ {
		if !covered[p] {
			missing = append(missing, fmt.Sprint(p))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("pages %s are in no block and not in skipped; every page must be in the note", strings.Join(missing, ", "))
	}
	return nil
}

// noteBlocks turns a checked result into the blocks to store, in page order:
// a skipped page becomes a block of its own, and bold the original does not
// have is taken out.
func noteBlocks(r noteResult, pages []extract.LecturePage) []store.NoteBlock {
	var blocks []store.NoteBlock
	for _, b := range r.Blocks {
		blocks = append(blocks, store.NoteBlock{PageFrom: b.From, PageTo: b.To, Markdown: cleanNote(b.Markdown, pages[b.From-1:b.To])})
	}
	for _, s := range r.Skipped {
		inBlock := false
		for _, b := range r.Blocks {
			inBlock = inBlock || (b.From <= s.Page && s.Page <= b.To)
		}
		if !inBlock {
			blocks = append(blocks, store.NoteBlock{PageFrom: s.Page, PageTo: s.Page, Skipped: cleanName(s.Reason, 200)})
		}
	}
	sort.SliceStable(blocks, func(i, j int) bool { return blocks[i].PageFrom < blocks[j].PageFrom })
	return blocks
}

var (
	boldSpan    = regexp.MustCompile(`\*\*([^*\n]+?)\*\*`)
	coveredSpan = regexp.MustCompile(`\[\[covered: ?([^\]\n]*)\]\]`)
)

// cleanNote keeps a block's bold only where the pages it was written from have
// that text in bold, and drops covered marks a model left in.
func cleanNote(markdown string, pages []extract.LecturePage) string {
	var bold []string
	for _, p := range pages {
		for _, m := range boldSpan.FindAllStringSubmatch(coveredSpan.ReplaceAllString(p.Text, "$1"), -1) {
			bold = append(bold, squash(m[1]))
		}
	}
	markdown = coveredSpan.ReplaceAllString(markdown, "$1")
	return boldSpan.ReplaceAllStringFunc(markdown, func(span string) string {
		inner := span[2 : len(span)-2]
		text := squash(inner)
		for _, original := range bold {
			if text != "" && strings.Contains(original, text) {
				return span
			}
		}
		return inner
	})
}

// squash compares text without regard to spacing.
func squash(s string) string { return strings.Join(strings.Fields(s), "") }
