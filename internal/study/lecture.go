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
	"harness/internal/study/transcript"
	"harness/internal/tenant"
)

// A lecture note is the whole of one lecture PDF as a study note. Every block
// of the note keeps the pages it was written from, so the page can show the
// PDF and the note side by side and switch between them at the same place.
// New versions are a story of the lecture and then every page explained
// (lecture_story.go). Versions made before were written by sections
// (store.NoteFormatSections, lecture_sections.go) or page by page
// (store.NoteFormatPages: every page, text inside pictures as text, covered
// blanks restored, bold only where the original is bold, guessed blanks
// highlighted) and are resumed and retried in their own format.
//
// The PDF is read again for the note (extract.ReadLecture): bold, covered text
// and pictures are not in the stored text a summary reads. It is read in parts
// of a few pages, sized by the note they are expected to take; each part is
// saved as soon as it is written, so a failed or cancelled job is resumed from
// the first page not yet written.
//
// A part whose note does not fit one answer (cut at the model's output limit,
// or not done within one call's time) is written again as its two halves, down
// to a single page, and a page as pieces of its paragraphs and pictures. A
// page whose pieces do not fit either is kept as failed, in its place, for the
// student to try again, and the job goes on with the next page.

// Bounds of a lecture note job.
const (
	notePartPages  = 10     // pages per run at most
	notePartTokens = 12_000 // estimated tokens of page text per run at most
	notePartImages = 20     // pictures per run at most
	// noteOutputTokens caps the note a run is expected to write (noteTokens),
	// whatever the model may write in one answer.
	noteOutputTokens = 16_000
	// pictureNoteTokens is what the note of one picture is expected to take:
	// the text inside it, written out.
	pictureNoteTokens = 300

	noteImages     = 300      // pictures taken from one PDF
	noteImageBytes = 48 << 20 // bytes of those pictures
)

// LectureNote writes the note of one part of a lecture PDF page by page, for
// a version of store.NoteFormatPages. It has no tools: the part's pages and
// pictures are in the first message. Its name is also the job's.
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
		MaxTokens: 600_000,
		// MaxOutputTokens is the model's own limit (jobModel.input).
		MaxToolOutput: 1 << 16,
	},
}

// noteResult is what LectureNote and SectionNote submit, and what a run of
// PageNote is turned into (pageResult).
type noteResult struct {
	Title   string      `json:"title"`
	Blocks  []noteBlock `json:"blocks"`
	Skipped []struct {
		Page   int    `json:"page"`
		Reason string `json:"reason"`
	} `json:"skipped"`
	Memory string `json:"memory"`
}

// noteBlock is a block of a noteResult: the pages it is written from, and
// for a note of a story and pages the page's tag.
type noteBlock struct {
	From     int    `json:"from"`
	To       int    `json:"to"`
	Markdown string `json:"markdown"`
	Tag      string `json:"-"`
}

// StartLectureNote starts a new version of the lecture note of the user's PDF
// or HWP material, a story and every page explained (lecture_story.go).
// Earlier versions stay as they are.
func (s *Service) StartLectureNote(ctx context.Context, us *store.UserStore, materialID int64, provider string) (store.LectureNote, error) {
	m, _, err := us.MaterialFile(ctx, materialID)
	if err != nil {
		return store.LectureNote{}, storeError(err)
	}
	if m.Pages == 0 {
		return store.LectureNote{}, problem(http.StatusBadRequest, "not_pdf", "Lecture notes are made from PDF or HWP materials.")
	}
	if err := s.checkProvider(ctx, us, provider); err != nil {
		return store.LectureNote{}, err
	}
	// The memory is kept with the version, so a resumed one goes on with it.
	// The concepts and mistakes the material names come first.
	texts, err := us.MaterialTexts(ctx, m.CourseID, []int64{materialID})
	if err != nil {
		return store.LectureNote{}, storeError(err)
	}
	rules, err := s.memory(ctx, us, m.CourseID, texts[0].Text, memoryPromptChars, memoryKinds...)
	if err != nil {
		return store.LectureNote{}, storeError(err)
	}
	note, err := us.CreateLectureNote(ctx, materialID, m.Pages, provider, rules, store.NoteFormatStory, func(tx tenant.DB, noteID int64) (int64, error) {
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
	note, err = us.ResumeLectureNote(ctx, noteID, provider, jobRunning(ctx, jobs),
		func(tx tenant.DB) (int64, error) {
			job, err := jobs.In(tx).Enqueue(ctx, LectureNote.Name, CourseSubject(m.CourseID),
				JobInput{CourseID: m.CourseID, MaterialIDs: []int64{m.ID}, Provider: provider, NoteID: noteID})
			return job.ID, err
		})
	return note, noteError(err)
}

// RetryNotePage starts a job that writes a page of a lecture note again whose
// note could not be written, and then goes on with the rest of the note when
// it is unfinished.
func (s *Service) RetryNotePage(ctx context.Context, us *store.UserStore, noteID int64, page int, provider string) (store.LectureNote, error) {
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
	note, err = us.RetryNotePage(ctx, noteID, page, provider, jobRunning(ctx, jobs),
		func(tx tenant.DB) (int64, error) {
			job, err := jobs.In(tx).Enqueue(ctx, LectureNote.Name, CourseSubject(m.CourseID),
				JobInput{CourseID: m.CourseID, MaterialIDs: []int64{m.ID}, Provider: provider, NoteID: noteID, Page: page})
			return job.ID, err
		})
	if errors.Is(err, store.ErrConflict) {
		return store.LectureNote{}, problem(http.StatusConflict, "note_busy", "This page is written already, or the note is being written.")
	}
	return note, noteError(err)
}

// jobRunning tells whether the job with the given ID still holds its work:
// queued or running.
func jobRunning(ctx context.Context, jobs *queue.UserQueue) func(tx tenant.DB, jobID int64) (bool, error) {
	return func(tx tenant.DB, jobID int64) (bool, error) {
		job, err := jobs.In(tx).Get(ctx, jobID)
		if errors.Is(err, queue.ErrNotFound) {
			return false, nil
		}
		return job.Status == queue.Queued || job.Status == queue.Running, err
	}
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

// runLectureNote writes a lecture note from its first unwritten page on, after
// the failed page it was started for, if any.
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
		if m.Kind != "pdf" {
			return s.textLecture(ctx, us, m)
		}
		if m.PDFState == store.PDFDone {
			return s.convertedLecture(ctx, us, m, file)
		}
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
	heading, _ := json.Marshal(map[string]any{"course": course.Name, "material": m.Name, "pages": note.Pages})
	w := &noteWriter{s: s, job: job, us: us, note: note, pages: lecture.Pages, jm: jm, images: jm.info.Images(jm.model), heading: string(heading),
		course: in.CourseID, out: JobOutput{Title: note.Title, Provider: in.Provider, Model: jm.model}}
	planned := note.Format == store.NoteFormatSections || note.Format == store.NoteFormatStory
	if planned {
		if w.remarks, err = s.noteRemarks(ctx, us, m.ID); err != nil {
			return nil, err
		}
		// A plan that does not read is no plan: the note goes on in parts of
		// pages, as when the plan could not be written.
		_ = json.Unmarshal([]byte(note.Outline), &w.plan)
	}
	if in.Page > 0 {
		if err := w.retry(ctx, in.Page); err != nil {
			return nil, failure(job, err)
		}
	}
	if note.FinishedAt == 0 {
		maxOutput := jm.maxOutput()
		window := partBudget(jm.info.ContextWindow(jm.model), maxOutput)
		budget, output := min(window, notePartTokens), min(maxOutput/outputShare, noteOutputTokens)
		if planned && note.Outline == "" {
			plan := w.outline
			if note.Format == store.NoteFormatStory {
				plan = w.storyOutline
			}
			if err := plan(ctx, min(window, noteOutlineTokens)); err != nil {
				return nil, failure(job, err)
			}
		}
		var parts []notePart
		switch note.Format {
		case store.NoteFormatSections:
			parts = planSections(lecture.Pages, w.plan.Sections, note.PagesDone+1, budget, output, w.images)
		case store.NoteFormatStory:
			// A page explained takes more than a page copied: the whole of its
			// code and tables, and the explanation besides.
			parts = planNote(lecture.Pages, note.PagesDone+1, budget, output/storyOutputShare, w.images)
		default:
			parts = planNote(lecture.Pages, note.PagesDone+1, budget, output, w.images)
		}
		for _, part := range parts {
			if err := w.write(ctx, part); err != nil {
				return nil, failure(job, err)
			}
		}
	}
	return json.Marshal(w.out)
}

// convertedLecture is an HWP document or a presentation converted to PDF as
// a lecture note reads it: the pictures of the PDF's pages with the
// document's own text of each page. The converters' PDFs draw letters their
// own way, so the PDF's text and its marks (bold, covered text) are not
// taken; without pictures it is the text alone.
func (s *Service) convertedLecture(ctx context.Context, us *store.UserStore, m store.Material, file *os.File) (extract.Lecture, error) {
	text, err := s.textLecture(ctx, us, m)
	if err != nil {
		return extract.Lecture{}, err
	}
	pdf, err := extract.ReadLecture(ctx, file, extract.LectureLimits{
		MaxPages: MaxPDFPages, MaxChars: MaxChars, MaxImages: noteImages, MaxImageBytes: noteImageBytes, Timeout: 2 * ExtractTimeout,
	})
	if err != nil || len(pdf.Pages) != len(text.Pages) {
		return text, nil
	}
	for i := range text.Pages {
		text.Pages[i].Images, text.Pages[i].ImagesLeft = pdf.Pages[i].Images, pdf.Pages[i].ImagesLeft
	}
	return text, nil
}

// textLecture is a material kept as text with pages (an HWP document) as a
// lecture note reads it: the text of each page, without the marks and
// pictures a PDF gives.
func (s *Service) textLecture(ctx context.Context, us *store.UserStore, m store.Material) (extract.Lecture, error) {
	texts, err := us.MaterialTexts(ctx, m.CourseID, []int64{m.ID})
	if err != nil {
		return extract.Lecture{}, err
	}
	var lecture extract.Lecture
	for _, text := range transcript.SplitPages(texts[0].Text, m.Pages) {
		lecture.Pages = append(lecture.Pages, extract.LecturePage{Text: text})
	}
	return lecture, nil
}

// noteWriter is one job writing a lecture note.
type noteWriter struct {
	s       *Service
	job     queue.Job
	us      *store.UserStore
	note    store.LectureNote
	pages   []extract.LecturePage
	jm      jobModel
	images  bool // whether the model sees the pictures
	heading string
	course  int64 // the course what the model finds about the exam is kept for
	out     JobOutput
	// plan and remarks are for a note written by sections or as a story: the
	// plan of its first run, and what the class transcripts say on the
	// material's pages.
	plan    notePlan
	remarks []noteRemark
	// spent is what the runs since the last save cost; the next save counts
	// it, so a run whose answer was too long is in the note's tokens too.
	spent   llm.Usage
	noticed bool
}

// errPieceTooLong: the note of one piece of a page does not fit one answer.
var errPieceTooLong = errors.New("study: the note of one piece of a page is too long")

// write writes the pages of part and saves them, in page order. A part whose
// note does not fit one answer is written as its two halves, one after the
// other; a single page by pageNote.
func (w *noteWriter) write(ctx context.Context, part notePart) error {
	if part.from == part.to {
		block, title, err := w.pageNote(ctx, part.from)
		if err != nil {
			return err
		}
		return w.save(ctx, part, []store.NoteBlock{block}, title)
	}
	task, pictures, heard := w.task(part)
	result, err := w.run(ctx, part, "", task, pictures, heard)
	if agent.TooLong(err) {
		mid := (part.from + part.to) / 2
		if err := w.write(ctx, notePart{part.from, mid}); err != nil {
			return err
		}
		return w.write(ctx, notePart{mid + 1, part.to})
	}
	if err != nil {
		return err
	}
	return w.save(ctx, part, noteBlocks(result, w.pages), result.Title)
}

// pageNote writes the note of page n as one block: from the whole page, or,
// when that does not fit one answer, from its pieces (pagePieces), half of
// them at a time for as long as an answer does not fit. A page whose single
// piece does not fit either becomes a failed block.
func (w *noteWriter) pageNote(ctx context.Context, n int) (store.NoteBlock, string, error) {
	part := notePart{n, n}
	task, pictures, heard := w.task(part)
	result, err := w.run(ctx, part, "", task, pictures, heard)
	if err == nil {
		return pageBlock(n, []noteResult{result}, w.pages), result.Title, nil
	}
	if !agent.TooLong(err) {
		return store.NoteBlock{}, "", err
	}
	failed := store.NoteBlock{PageFrom: n, PageTo: n, Failed: true}
	pieces := pagePieces(w.pages[n-1], w.images)
	if len(pieces) < 2 {
		return failed, "", nil
	}
	results, err := w.pieces(ctx, n, pieces, 0, len(pieces))
	if errors.Is(err, errPieceTooLong) {
		return failed, "", nil
	}
	if err != nil {
		return store.NoteBlock{}, "", err
	}
	return pageBlock(n, results, w.pages), results[0].Title, nil
}

// pieces writes the note of pieces lo to hi of page n, each half again when
// it does not fit one answer.
func (w *noteWriter) pieces(ctx context.Context, n int, all []piece, lo, hi int) ([]noteResult, error) {
	task, pictures := pieceTask(w.note.Rules, w.pages[n-1], n, all, lo, hi, w.images)
	result, err := w.run(ctx, notePart{n, n}, fmt.Sprintf(" Only part of page %d is below: the note of the whole page does not fit one answer, so the page is written in parts, each by a run of its own. Write the note of what is below and of nothing else of the page.", n), task, pictures, false)
	switch {
	case err == nil:
		return []noteResult{result}, nil
	case !agent.TooLong(err):
		return nil, err
	case hi-lo == 1:
		return nil, errPieceTooLong
	}
	mid := (lo + hi) / 2
	first, err := w.pieces(ctx, n, all, lo, mid)
	if err != nil {
		return nil, err
	}
	rest, err := w.pieces(ctx, n, all, mid, hi)
	if err != nil {
		return nil, err
	}
	return append(first, rest...), nil
}

// task writes the pages of part for a run of the note's format. heard says
// whether it has what the class transcripts say on them (only a note of a
// story and pages tells).
func (w *noteWriter) task(part notePart) (string, []llm.Image, bool) {
	switch w.note.Format {
	case store.NoteFormatSections:
		task, pictures := w.sectionTask(part)
		return task, pictures, false
	case store.NoteFormatStory:
		return w.storyTask(part)
	}
	task, pictures := noteTask(w.note.Rules, w.pages, part, w.images)
	return task, pictures, false
}

// run asks the model for the note of the pages of part, given as task; more
// says what is special about this run, and heard whether the task has what
// the class transcripts say on these pages. What the run cost is counted
// whether it succeeds or not.
func (w *noteWriter) run(ctx context.Context, part notePart, more, task string, pictures []llm.Image, heard bool) (noteResult, error) {
	k, check := LectureNote, checkNote
	switch w.note.Format {
	case store.NoteFormatSections:
		k, check = SectionNote, checkSectionNote
	case store.NoteFormatStory:
		// After the page checklist, what a page holds is audited once (the
		// first answer that passes the checklist), so an omission costs one
		// answer more at most; a part of a page is not.
		audited := more != ""
		k, check = PageNote, func(raw json.RawMessage, from, to int) error {
			if err := checkPages(raw, from, to, heard); err != nil || audited {
				return err
			}
			audited = true
			return auditPages(raw, w.pages)
		}
	}
	k.Limits.MaxTokens = min(k.Limits.MaxTokens, jobTokenLimit-w.out.InputTokens-w.out.OutputTokens)
	if k.Limits.MaxTokens <= 0 {
		return noteResult{}, &agent.StopError{Reason: agent.ReasonTokens}
	}
	res, err := agent.Run(ctx, w.jm.input(agent.Input{
		Kind:   k,
		Task:   fmt.Sprintf("%s\nThis run covers pages %d to %d of %d.%s\n\n%s", w.heading, part.from, part.to, len(w.pages), more, task),
		Images: pictures,
		Check:  func(raw json.RawMessage) error { return check(raw, part.from, part.to) },
	}))
	w.count(res)
	if err != nil {
		return noteResult{}, err
	}
	var result noteResult
	if w.note.Format == store.NoteFormatStory {
		result, err = w.pageResult(res.Value, heard)
	} else if err = json.Unmarshal(res.Value, &result); err != nil {
		err = fmt.Errorf("study: note result: %w", err)
	}
	if err != nil {
		return noteResult{}, err
	}
	w.notice(ctx, result.Memory)
	return result, nil
}

// count adds what a run cost to the job's and the next save's tokens.
func (w *noteWriter) count(res *agent.Result) {
	if res == nil {
		return
	}
	w.out.InputTokens += res.Usage.InputTokens
	w.out.OutputTokens += res.Usage.OutputTokens
	w.spent.InputTokens += res.Usage.InputTokens
	w.spent.OutputTokens += res.Usage.OutputTokens
}

// notice keeps the first thing a run of the job found about the course's
// exam as a memory of the course.
func (w *noteWriter) notice(ctx context.Context, memory string) {
	if w.noticed || strings.TrimSpace(memory) == "" {
		return
	}
	w.noticed = true
	w.s.noticeMemory(ctx, w.us, w.course, "note", memory)
}

// save appends the blocks of the pages of part to the note, and with the
// last page the last block its plan wrote, if any.
func (w *noteWriter) save(ctx context.Context, part notePart, blocks []store.NoteBlock, title string) error {
	if part.to == len(w.pages) && w.plan.Closing != "" {
		closing := store.NoteBlock{PageFrom: part.to, PageTo: part.to, Markdown: w.plan.Closing}
		if w.note.Format == store.NoteFormatStory {
			closing.Tag = store.TagClosing
		}
		blocks = append(blocks, closing)
	}
	saved, err := w.us.AddNotePart(ctx, w.note.ID, part.from, store.NotePart{
		JobID: w.job.ID, Title: cleanName(title, 200), Model: w.jm.model, Blocks: blocks,
		PagesDone: part.to, InputTokens: w.spent.InputTokens, OutputTokens: w.spent.OutputTokens,
	})
	return w.saved(saved, err)
}

// retry writes the failed page n again, in its place.
func (w *noteWriter) retry(ctx context.Context, n int) error {
	block, title, err := w.pageNote(ctx, n)
	if err != nil {
		return err
	}
	saved, err := w.us.WriteNotePage(ctx, w.note.ID, block, store.NotePart{
		JobID: w.job.ID, Title: cleanName(title, 200), Model: w.jm.model, InputTokens: w.spent.InputTokens, OutputTokens: w.spent.OutputTokens,
	})
	return w.saved(saved, err)
}

// saved takes in what a save returned.
func (w *noteWriter) saved(note store.LectureNote, err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return &queue.Failure{Code: "material_missing", Message: "The material or its note no longer exists."}
	case errors.Is(err, store.ErrConflict):
		return &queue.Failure{Code: "note_busy", Message: "Another job took over this note."}
	case err != nil:
		return err
	}
	w.spent = llm.Usage{}
	w.out.Title = note.Title
	w.out.Parts++
	return nil
}

// notePart is the pages one run writes: from to to, counted from 1.
type notePart struct{ from, to int }

// noteTokens is what the note of a page is expected to take: every sentence
// of the page again, in Markdown, and the text inside its pictures.
func noteTokens(p extract.LecturePage, images bool) int {
	t := llm.EstimateTokens(p.Text)*3/2 + 100
	if images {
		t += len(p.Images) * pictureNoteTokens
	}
	return t
}

// planNote splits the pages from `from` on into runs of at most notePartPages
// pages, budget estimated tokens of text, notePartImages pictures and output
// estimated tokens of note (noteTokens). A page larger than that is a run of
// its own; pages are never cut.
func planNote(pages []extract.LecturePage, from, budget, output int, images bool) []notePart {
	var parts []notePart
	current := notePart{}
	tokens, pictures, note := 0, 0, 0
	for n := from; n <= len(pages); n++ {
		t := llm.EstimateTokens(pages[n-1].Text) + 20
		p := 0
		if images {
			p = len(pages[n-1].Images)
			t += p * imageTokens
		}
		o := noteTokens(pages[n-1], images)
		if current.from != 0 && (n-current.from >= notePartPages || tokens+t > budget || pictures+p > notePartImages || note+o > output) {
			parts = append(parts, current)
			current, tokens, pictures, note = notePart{}, 0, 0, 0
		}
		if current.from == 0 {
			current.from = n
		}
		current.to = n
		tokens += t
		pictures += p
		note += o
	}
	if current.from != 0 {
		parts = append(parts, current)
	}
	return parts
}

// piece is what may be written of a page on its own: a paragraph of its text,
// or one of its pictures.
type piece struct {
	text  string
	image int // index into the page's Images; -1 for text
}

// pagePieces cuts a page into pieces: its paragraphs (text between blank
// lines, or its lines when it has no blank line), then its pictures when the
// model sees them.
func pagePieces(p extract.LecturePage, images bool) []piece {
	paragraphs := strings.Split(p.Text, "\n\n")
	if len(paragraphs) < 2 {
		paragraphs = strings.Split(p.Text, "\n")
	}
	var out []piece
	for _, t := range paragraphs {
		if strings.TrimSpace(t) != "" {
			out = append(out, piece{text: t, image: -1})
		}
	}
	if images {
		for i := range p.Images {
			out = append(out, piece{image: i})
		}
	}
	return out
}

// pieceTask writes pieces lo to hi of page n for the model the way noteTask
// writes whole pages. What the page as a whole says (pictures it cannot see,
// covered text) goes with the first.
func pieceTask(rules string, p extract.LecturePage, n int, all []piece, lo, hi int, images bool) (string, []llm.Image) {
	var b strings.Builder
	if rules != "" {
		b.WriteString(rules + "\n\n")
	}
	var text, numbers []string
	var pictures []llm.Image
	for _, pc := range all[lo:hi] {
		if pc.image < 0 {
			text = append(text, pc.text)
			continue
		}
		img := p.Images[pc.image]
		pictures = append(pictures, llm.Image{MediaType: img.MediaType, Data: img.Data})
		numbers = append(numbers, fmt.Sprintf("#%d", len(pictures)))
	}
	fmt.Fprintf(&b, "=== page %d ===\n%s\n", n, strings.Join(text, "\n\n"))
	if len(numbers) > 0 {
		fmt.Fprintf(&b, "[This part of the page shows the attached pictures %s.]\n", strings.Join(numbers, ", "))
	}
	if lo == 0 {
		unseen := p.ImagesLeft
		if !images {
			unseen += len(p.Images)
		}
		if unseen > 0 {
			fmt.Fprintf(&b, "[This page shows %d pictures you cannot see.]\n", unseen)
		}
		if p.Covered > 0 {
			fmt.Fprintf(&b, "[%d stretches of text on this page were hidden under annotations or boxes; they are marked as covered.]\n", p.Covered)
		}
	}
	fmt.Fprintf(&b, "=== end of page %d ===\n\n", n)
	return b.String(), pictures
}

// pageBlock is the one block of page n from the results of its runs, in
// order: their notes one after another, or the page skipped when every run
// skipped it.
func pageBlock(n int, results []noteResult, pages []extract.LecturePage) store.NoteBlock {
	var notes []string
	skipped, tag := "", ""
	for _, r := range results {
		for _, b := range r.Blocks {
			notes = append(notes, b.Markdown)
			if tag == "" {
				tag = b.Tag
			}
		}
		if skipped == "" && len(r.Skipped) > 0 {
			skipped = r.Skipped[0].Reason
		}
	}
	if len(notes) == 0 {
		return store.NoteBlock{PageFrom: n, PageTo: n, Skipped: cleanName(skipped, 200)}
	}
	return store.NoteBlock{PageFrom: n, PageTo: n, Markdown: cleanNote(strings.Join(notes, "\n\n"), pages[n-1:n]), Tag: tag}
}

// noteTask writes the pages of a part for the model, and returns the pictures
// to attach in the order the text numbers them.
func noteTask(rules string, pages []extract.LecturePage, part notePart, images bool) (string, []llm.Image) {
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
		blocks = append(blocks, store.NoteBlock{PageFrom: b.From, PageTo: b.To, Markdown: cleanNote(b.Markdown, pages[b.From-1:b.To]), Tag: b.Tag})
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
