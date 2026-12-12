package study

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"harness/internal/agent"
	"harness/internal/queue"
	"harness/internal/study/pagesplit"
	"harness/internal/study/sorting"
	"harness/internal/study/store"
	"harness/internal/study/transcript"
)

// A professor may hand out one lecture PDF for many weeks ("강의노트 나머지
// 전체") and not keep to the syllabus. Then each week of the course gets the
// pages of the PDF its classes went through (store.WeekPages), worked out
// from, strongest first: the pages that week's class transcript was placed
// on, the titles the LMS lists in that week, a model comparing the topics of
// the week table with the pages (only on the student's button), and the
// words of the week's topic; what is still open is shared out evenly and
// shown as an estimate. The pages are worked out again whenever a transcript,
// the LMS or the week table changes; what the student set by hand stays.
// The course's home, the lecture page and the planner show a week only its
// pages.

// ProgressMaterial is a lecture PDF of the course and the pages each week
// went through; no ranges: it is whole in its week. Week is the first week
// of the table that lists it, 0 for none.
type ProgressMaterial struct {
	ID         int64             `json:"id"`
	Name       string            `json:"name"`
	Pages      int               `json:"pages"`
	Week       int               `json:"week"`
	SplitWeeks int               `json:"split_weeks"`
	Ranges     []store.WeekPages `json:"ranges"`
}

// ProgressTranscript is a class transcript of the course as the pages were
// worked out: its week, and Status: "used" (its pages counted), "waiting"
// (its turn to be placed by a model has not come), "placing" (a model is
// placing it), "no_week" (its week is not known), "no_pages" (none of its
// paragraphs has a page yet).
type ProgressTranscript struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Week       int    `json:"week"`
	Estimated  bool   `json:"estimated"`
	Status     string `json:"status"`
	Paragraphs int    `json:"paragraphs"`
	Pending    int    `json:"pending"`
}

// Progress is what the screen checking the pages of each week shows.
type Progress struct {
	Weeks       []InboxWeek          `json:"weeks"`
	Materials   []ProgressMaterial   `json:"materials"`
	Transcripts []ProgressTranscript `json:"transcripts"`
}

// examWeek matches the topic of a week with no class to go through pages in.
var examWeek = regexp.MustCompile(`(중간|기말)\s*(고사|시험|평가)|휴강|공휴일|^\s*시험\s*$`)

// progressCourse is what working out the pages of a course reads.
type progressCourse struct {
	c         *inboxCourse
	weeks     []store.Week
	pdfs      []store.Material
	rows      []store.WeekPages
	splits    map[int64]store.MaterialSplit
	lms       []store.LMSWeekItem
	notes     []ProgressTranscript
	spans     map[int64]map[int][]int // material → week → pages its transcripts were placed on
	estimated map[int]bool            // weeks known only from transcripts whose week is an estimate
	counted   map[int]int             // transcripts of each week that counted
}

// readProgress reads the course and its transcripts' pages.
func (s *Service) readProgress(ctx context.Context, us *store.UserStore, courseID int64) (*progressCourse, error) {
	courses, err := inboxCourses(ctx, us)
	if err != nil {
		return nil, err
	}
	c := courseOf(courses, courseID)
	if c == nil {
		return nil, errNotFound
	}
	p := &progressCourse{c: c, spans: map[int64]map[int][]int{}, estimated: map[int]bool{}, counted: map[int]int{}, notes: []ProgressTranscript{}}
	if p.weeks, err = us.Weeks(ctx, courseID); err != nil {
		return nil, err
	}
	materials, err := us.Materials(ctx, courseID)
	if err != nil {
		return nil, err
	}
	for _, m := range materials {
		// A PDF or an HWP document: what has pages.
		if m.Category == "lecture" && m.Pages > 0 {
			p.pdfs = append(p.pdfs, m)
		}
	}
	if p.rows, err = us.CourseWeekPages(ctx, courseID); err != nil {
		return nil, err
	}
	if p.splits, err = us.CourseSplits(ctx, courseID); err != nil {
		return nil, err
	}
	if p.lms, err = us.LMSWeekItems(ctx, courseID); err != nil {
		return nil, err
	}
	list, err := us.CourseTranscripts(ctx, courseID)
	if err != nil {
		return nil, err
	}
	all := plainCourses(courses)
	jobs := s.Queue.ForUser(us.UserID())
	for _, t := range list {
		n := ProgressTranscript{ID: t.ID, Name: t.Name, Paragraphs: t.Paragraphs, Pending: t.Pending}
		text, err := us.TranscriptOpening(ctx, t.ID, inboxExcerpt)
		if err != nil {
			return nil, err
		}
		f := sorting.File{Name: t.Name, Kind: sorting.Transcript, Text: excerpt(text),
			Taken: sorting.TakenAt(t.Name, text, t.Modified, time.UnixMilli(t.CreatedAt).Year())}
		g := sorting.MatchTranscriptWeek(c.Course, f, sorting.TermOf(f.Taken.Date, all))
		n.Week, n.Estimated = g.Week, g.Score < sorting.Sure
		switch {
		case t.PlaceWait != "":
			n.Status = "waiting"
		case t.FinishedAt == 0 && t.JobID != 0 && jobActive(ctx, jobs, t.JobID):
			n.Status = "placing"
		case g.Week == 0 || !c.hasWeek(g.Week):
			n.Status = "no_week"
		default:
			paragraphs, err := us.TranscriptParagraphs(ctx, t.ID, false)
			if err != nil {
				return nil, err
			}
			n.Status = "no_pages"
			for _, para := range paragraphs {
				if para.Decided == "pending" {
					continue
				}
				material, page := t.Locate(para.Page)
				if material == 0 {
					continue
				}
				if p.spans[material] == nil {
					p.spans[material] = map[int][]int{}
				}
				p.spans[material][g.Week] = append(p.spans[material][g.Week], page)
				n.Status = "used"
			}
			if n.Status == "used" {
				p.counted[g.Week]++
				if n.Estimated {
					p.estimated[g.Week] = true
				}
			}
		}
		p.notes = append(p.notes, n)
	}
	return p, nil
}

// jobActive says whether the user's job is queued or running.
func jobActive(ctx context.Context, jobs *queue.UserQueue, id int64) bool {
	job, err := jobs.Get(ctx, id)
	return err == nil && (job.Status == queue.Queued || job.Status == queue.Running)
}

// free says whether week w of the table could be one more week of material
// id: a class week whose row lists no other lecture PDF.
func (p *progressCourse) free(w store.Week, id int64) bool {
	if examWeek.MatchString(w.Topic) {
		return false
	}
	for _, other := range w.MaterialIDs {
		if other != id && slices.ContainsFunc(p.pdfs, func(m store.Material) bool { return m.ID == other }) {
			return false
		}
	}
	return true
}

func quoted(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 30 {
		return `"` + string(r[:30]) + `…"`
	}
	return `"` + string(r) + `"`
}

// split works out the pages of each week of material m, whose pages are
// texts: the automatic rows, none when it is whole in one week.
func (p *progressCourse) split(m store.Material, texts []string) []store.WeekPages {
	sp := p.splits[m.ID]
	if sp.SplitWeeks == -1 || len(p.weeks) == 0 {
		return nil
	}
	index := map[int]int{}
	for i, w := range p.weeks {
		index[w.Week] = i
	}
	known := map[int]bool{} // weeks the material is known to be in
	for _, w := range p.weeks {
		if slices.Contains(w.MaterialIDs, m.ID) {
			known[w.Week] = true
		}
	}
	var clues []pagesplit.Clue
	for _, r := range p.rows {
		if _, ok := index[r.Week]; ok && r.MaterialID == m.ID && r.By == "user" {
			known[r.Week] = true
			clues = append(clues, pagesplit.Clue{Week: r.Week, Basis: pagesplit.User, From: r.From, To: r.To})
		}
	}
	maxHi, spanPages, spanWeeks := 0, 0, 0
	for week, pages := range p.spans[m.ID] {
		if _, ok := index[week]; !ok {
			continue
		}
		from, to := pagesplit.Span(pages)
		known[week] = true
		reason := fmt.Sprintf("%d주차 녹취 기준", week)
		if p.estimated[week] {
			reason = fmt.Sprintf("%d주차(추정) 녹취 기준", week)
		}
		if n := p.counted[week]; n > 1 {
			reason = strings.Replace(reason, "녹취", fmt.Sprintf("녹취 %d개", n), 1)
		}
		clues = append(clues, pagesplit.Clue{Week: week, Basis: pagesplit.Transcript, From: from, To: to, Reason: reason})
		maxHi = max(maxHi, to)
		spanPages += to - from + 1
		spanWeeks++
	}
	for _, it := range p.lms {
		if it.Kind == "file" && it.MaterialID == m.ID {
			if _, ok := index[it.Week]; ok {
				known[it.Week] = true
			}
		}
	}
	for _, h := range sp.Hints {
		if _, ok := index[h.Week]; ok && h.Page >= 1 && h.Page <= m.Pages {
			known[h.Week] = true
			clues = append(clues, pagesplit.Clue{Week: h.Week, Basis: pagesplit.Model, From: h.Page, Reason: "AI: " + h.Reason})
		}
	}
	if sp.SplitWeeks > 0 {
		if _, ok := index[sp.SplitWeeks]; ok {
			known[sp.SplitWeeks] = true
		}
	}
	// One week only: the material is whole in it. A lecture PDF that
	// matches the next week's topic is as likely in the wrong week as one
	// that runs over weeks, so the topics alone never split it.
	if len(known) < 2 {
		return nil
	}
	first, last := len(p.weeks), -1
	for w := range known {
		first, last = min(first, index[w]), max(last, index[w])
	}
	// Where the topics of the weeks from its first on and what the LMS lists
	// in them start in the material.
	var titles []pagesplit.Title
	for _, w := range p.weeks[first:] {
		if w.Topic != "" && !examWeek.MatchString(w.Topic) {
			titles = append(titles, pagesplit.Title{Week: w.Week, Text: w.Topic, Basis: pagesplit.Topic,
				Reason: "추정: 계획서 주제 " + quoted(w.Topic) + "와 비슷한 쪽"})
		}
	}
	for _, it := range p.lms {
		if it.MaterialID == m.ID || it.Title == "" {
			continue
		}
		if i, ok := index[it.Week]; ok && i >= first {
			titles = append(titles, pagesplit.Title{Week: it.Week, Text: it.Title, Basis: pagesplit.LMS,
				Reason: fmt.Sprintf("LMS %d주차 %s 기준", it.Week, quoted(it.Title))})
		}
	}
	anchors := pagesplit.Anchors(texts, titles)
	// The weeks after the last one known that list no other lecture PDF go
	// on with the material: as many as its pages left need at the pace its
	// transcripts show, and up to the last one whose topic or LMS titles are
	// found further on in it.
	tail := 0
	if spanWeeks > 0 && maxHi < m.Pages {
		pace := float64(spanPages) / float64(spanWeeks)
		if left := float64(m.Pages - maxHi); left >= pace/2 {
			tail = int(math.Ceil(left / pace))
		}
	}
	for i := last + 1; i < len(p.weeks) && p.free(p.weeks[i], m.ID); i++ {
		if slices.ContainsFunc(anchors, func(c pagesplit.Clue) bool { return c.Week == p.weeks[i].Week }) {
			tail = max(tail, i-last)
		}
	}
	for ; tail > 0 && last+1 < len(p.weeks) && p.free(p.weeks[last+1], m.ID); tail-- {
		last++
	}
	var weeks []int
	for _, w := range p.weeks[first : last+1] {
		if known[w.Week] || p.free(w, m.ID) {
			weeks = append(weeks, w.Week)
		}
	}
	if len(weeks) < 2 {
		return nil
	}
	clues = append(clues, anchors...)
	var out []store.WeekPages
	for _, r := range pagesplit.Split(m.Pages, weeks, clues) {
		if r.Basis == pagesplit.User {
			continue
		}
		out = append(out, store.WeekPages{MaterialID: m.ID, Week: r.Week, From: r.From, To: r.To, Basis: r.Basis, Reason: r.Reason})
	}
	return out
}

// RedoWeekPages works the pages of each week of the course's lecture PDFs
// out again; what the student set by hand stays.
func (s *Service) RedoWeekPages(ctx context.Context, us *store.UserStore, courseID int64) (Progress, error) {
	p, err := s.readProgress(ctx, us, courseID)
	if err != nil {
		return Progress{}, storeError(err)
	}
	ids := make([]int64, len(p.pdfs))
	for i, m := range p.pdfs {
		ids[i] = m.ID
	}
	var rows []store.WeekPages
	if len(ids) > 0 {
		texts, err := us.MaterialTexts(ctx, courseID, ids)
		if err != nil {
			return Progress{}, storeError(err)
		}
		for _, m := range texts {
			rows = append(rows, p.split(m.Material, transcript.SplitPages(m.Text, m.Pages))...)
		}
	}
	if err := us.ReplaceWeekPages(ctx, courseID, rows); err != nil {
		return Progress{}, storeError(err)
	}
	if p.rows, err = us.CourseWeekPages(ctx, courseID); err != nil {
		return Progress{}, err
	}
	return p.view(), nil
}

// RefreshWeekPages works the course's week pages out again after something
// they are read from changed. A failure is logged: the change itself stands.
func (s *Service) RefreshWeekPages(ctx context.Context, us *store.UserStore, courseID int64) {
	if courseID == 0 {
		return
	}
	if _, err := s.RedoWeekPages(ctx, us, courseID); err != nil && !errors.Is(err, errNotFound) {
		log.Printf("study: week pages of a course: %v", err)
	}
}

// refreshAllWeekPages works out the week pages of every course of the user.
func (s *Service) refreshAllWeekPages(ctx context.Context, us *store.UserStore) {
	list, err := us.Courses(ctx)
	if err != nil {
		log.Printf("study: week pages: %v", err)
		return
	}
	for _, c := range list {
		s.RefreshWeekPages(ctx, us, c.ID)
	}
}

func (p *progressCourse) view() Progress {
	out := Progress{Weeks: []InboxWeek{}, Materials: []ProgressMaterial{}, Transcripts: p.notes}
	for _, w := range p.weeks {
		out.Weeks = append(out.Weeks, InboxWeek{Week: w.Week, Date: w.Date, Topic: w.Topic})
	}
	for _, m := range p.pdfs {
		pm := ProgressMaterial{ID: m.ID, Name: m.Name, Pages: m.Pages, Week: p.c.weekOf[m.ID], SplitWeeks: p.splits[m.ID].SplitWeeks, Ranges: []store.WeekPages{}}
		for _, r := range p.rows {
			if r.MaterialID == m.ID {
				pm.Ranges = append(pm.Ranges, r)
			}
		}
		out.Materials = append(out.Materials, pm)
	}
	return out
}

// CourseProgress reads the pages of each week of the course's lecture PDFs
// as they were worked out last.
func (s *Service) CourseProgress(ctx context.Context, us *store.UserStore, courseID int64) (Progress, error) {
	p, err := s.readProgress(ctx, us, courseID)
	if err != nil {
		return Progress{}, storeError(err)
	}
	return p.view(), nil
}

// SetWeekPages records the pages a week of the material went through as the
// student set them, and works the other weeks out around them.
func (s *Service) SetWeekPages(ctx context.Context, us *store.UserStore, materialID int64, week, from, to int) (Progress, error) {
	if week < 1 || week > maxWeeks {
		return Progress{}, problem(http.StatusBadRequest, "invalid_request", "The week is 1 to %d.", maxWeeks)
	}
	err := us.SetWeekPages(ctx, materialID, week, from, to)
	if errors.Is(err, store.ErrPages) {
		return Progress{}, problem(http.StatusBadRequest, "invalid_pages", "The pages run from the first page to the last of the material, in order.")
	}
	if err != nil {
		return Progress{}, storeError(err)
	}
	m, _, err := us.MaterialFile(ctx, materialID)
	if err != nil {
		return Progress{}, storeError(err)
	}
	return s.RedoWeekPages(ctx, us, m.CourseID)
}

// ClearWeekPages hands the pages of a week of the material back to the
// automatic working out.
func (s *Service) ClearWeekPages(ctx context.Context, us *store.UserStore, materialID int64, week int) (Progress, error) {
	courseID, err := us.ClearWeekPages(ctx, materialID, week)
	if err != nil {
		return Progress{}, storeError(err)
	}
	return s.RedoWeekPages(ctx, us, courseID)
}

// SplitMaterial records the student's word on how the material runs over
// weeks: until > 0 over its weeks up to that week, -1 whole in its week, 0
// as the clues say.
func (s *Service) SplitMaterial(ctx context.Context, us *store.UserStore, materialID int64, until int) (Progress, error) {
	if until < -1 || until > maxWeeks {
		return Progress{}, problem(http.StatusBadRequest, "invalid_request", "The week is -1 to %d.", maxWeeks)
	}
	courseID, err := us.SetMaterialSplit(ctx, materialID, until)
	if err != nil {
		return Progress{}, storeError(err)
	}
	return s.RedoWeekPages(ctx, us, courseID)
}

// WeekPagesKind reads where each week of a course starts in a lecture PDF
// that serves several weeks.
var WeekPagesKind = agent.Kind{
	Name: "week_pages",
	System: `You tell where each week of a university course starts in one lecture PDF that the professor used over several weeks. Call ` + agent.SubmitTool + ` once.

The task is JSON: "weeks" is the course's week table from the PDF's first week on (week, topic, the titles the school's LMS lists in that week); "pages" is the PDF page by page: its number and the start of its text (its title first).

` + untrusted + `

Answer for each week whose start you can tell from the pages, in order: week, first_page (the page the week's topic starts on) and a short reason in Korean. Leave out a week you cannot tell; never put a later week before an earlier one.`,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"weeks"},
		Properties: map[string]agent.Schema{
			"weeks": {
				Type:     "array",
				MaxItems: maxWeeks,
				Items: &agent.Schema{
					Type:     "object",
					Required: []string{"week", "first_page", "reason"},
					Properties: map[string]agent.Schema{
						"week":       {Type: "integer"},
						"first_page": {Type: "integer"},
						"reason":     {Type: "string", MaxLength: 200},
					},
				},
			},
		},
	},
	Limits: agent.Limits{MaxSteps: 2, MaxTokens: 80_000, MaxOutputTokens: 4_000, MaxToolOutput: 1 << 14},
}

// Of the pages a model is shown: how many, and how much of each.
const (
	weekPagesShown = 400
	weekPageRunes  = 160
)

// AskWeekPages has the model of the student's provider compare the topics of
// the course's weeks with the pages of the material, keeps what it says as
// clues, and works the pages out again.
func (s *Service) AskWeekPages(ctx context.Context, us *store.UserStore, materialID int64, provider string) (Progress, error) {
	m, _, err := us.MaterialFile(ctx, materialID)
	if err != nil {
		return Progress{}, storeError(err)
	}
	if m.Pages == 0 {
		return Progress{}, problem(http.StatusBadRequest, "not_pdf", "Only a material with pages can be split.")
	}
	texts, err := us.MaterialTexts(ctx, m.CourseID, []int64{m.ID})
	if err != nil {
		return Progress{}, storeError(err)
	}
	weeks, err := us.Weeks(ctx, m.CourseID)
	if err != nil {
		return Progress{}, err
	}
	items, err := us.LMSWeekItems(ctx, m.CourseID)
	if err != nil {
		return Progress{}, err
	}
	type taskWeek struct {
		Week   int      `json:"week"`
		Topic  string   `json:"topic"`
		Titles []string `json:"lms_titles,omitempty"`
	}
	type taskPage struct {
		Page int    `json:"page"`
		Text string `json:"text"`
	}
	task := struct {
		Weeks []taskWeek `json:"weeks"`
		Pages []taskPage `json:"pages"`
	}{Weeks: []taskWeek{}, Pages: []taskPage{}}
	started := false
	for _, w := range weeks {
		started = started || slices.Contains(w.MaterialIDs, m.ID)
		if !started {
			continue
		}
		tw := taskWeek{Week: w.Week, Topic: w.Topic}
		for _, it := range items {
			if it.Week == w.Week && it.MaterialID != m.ID && it.Title != "" {
				tw.Titles = append(tw.Titles, it.Title)
			}
		}
		task.Weeks = append(task.Weeks, tw)
	}
	if !started {
		for _, w := range weeks {
			task.Weeks = append(task.Weeks, taskWeek{Week: w.Week, Topic: w.Topic})
		}
	}
	if len(task.Weeks) < 2 {
		return Progress{}, problem(http.StatusConflict, "no_weeks", "The week table has too few weeks from this material on.")
	}
	for i, text := range transcript.SplitPages(texts[0].Text, m.Pages) {
		if i >= weekPagesShown {
			break
		}
		text = strings.Join(strings.Fields(text), " ")
		if utf8.RuneCountInString(text) > weekPageRunes {
			text = string([]rune(text)[:weekPageRunes])
		}
		task.Pages = append(task.Pages, taskPage{Page: i + 1, Text: text})
	}
	send, err := s.modelNow(ctx, us, "week pages", provider)
	if err != nil {
		return Progress{}, err
	}
	raw, _ := json.Marshal(task)
	run, cancel := context.WithTimeout(ctx, guessTimeout)
	defer cancel()
	res, err := agent.Run(run, send(agent.Input{Kind: WeekPagesKind, Task: string(raw)}))
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return Progress{}, problem(http.StatusGatewayTimeout, "model_timeout", "The model did not answer in time.")
		}
		code, message := agent.Describe(err)
		if code == "internal" {
			return Progress{}, err
		}
		return Progress{}, problem(http.StatusBadGateway, code, "%s", message)
	}
	var answer struct {
		Weeks []struct {
			Week      int    `json:"week"`
			FirstPage int    `json:"first_page"`
			Reason    string `json:"reason"`
		} `json:"weeks"`
	}
	if err := json.Unmarshal(res.Value, &answer); err != nil {
		return Progress{}, fmt.Errorf("study: week pages result: %w", err)
	}
	hints := []store.WeekHint{}
	for _, a := range answer.Weeks {
		if a.FirstPage < 1 || a.FirstPage > m.Pages || !slices.ContainsFunc(task.Weeks, func(w taskWeek) bool { return w.Week == a.Week }) {
			continue
		}
		hints = append(hints, store.WeekHint{Week: a.Week, Page: a.FirstPage, Reason: cleanName(a.Reason, 120)})
	}
	if err := us.SetWeekHints(ctx, m.ID, hints); err != nil {
		return Progress{}, storeError(err)
	}
	return s.RedoWeekPages(ctx, us, m.CourseID)
}

// PlaceTranscripts has every transcript of the course with paragraphs left
// for a model wait for its turn, and starts the first: they are placed one
// after another. It returns how many wait or run.
func (s *Service) PlaceTranscripts(ctx context.Context, us *store.UserStore, courseID int64, provider string) (int, error) {
	if _, err := us.Course(ctx, courseID); err != nil {
		return 0, storeError(err)
	}
	if err := s.checkProvider(ctx, us, provider); err != nil {
		return 0, err
	}
	list, err := us.CourseTranscripts(ctx, courseID)
	if err != nil {
		return 0, err
	}
	jobs := s.Queue.ForUser(us.UserID())
	var ids []int64
	for _, t := range list {
		if t.FinishedAt == 0 && t.Pending > 0 && (t.JobID == 0 || !jobActive(ctx, jobs, t.JobID)) {
			ids = append(ids, t.ID)
		}
	}
	n, err := us.WaitToPlace(ctx, ids, provider)
	if err != nil {
		return 0, err
	}
	if err := s.placeNext(ctx, us, 0); err != nil {
		return 0, err
	}
	return n, nil
}

// StopPlacing takes the course's transcripts out of the wait to be placed;
// one being placed goes on.
func (s *Service) StopPlacing(ctx context.Context, us *store.UserStore, courseID int64) error {
	if _, err := us.Course(ctx, courseID); err != nil {
		return storeError(err)
	}
	return us.StopWaiting(ctx, courseID)
}

// placeNext starts the transcript that has waited longest to be placed,
// unless a job of the user other than except is placing one now.
func (s *Service) placeNext(ctx context.Context, us *store.UserStore, except int64) error {
	jobs := s.Queue.ForUser(us.UserID())
	running, err := us.PlacingJobs(ctx)
	if err != nil {
		return err
	}
	for _, id := range running {
		if id != except && jobActive(ctx, jobs, id) {
			return nil
		}
	}
	for {
		t, provider, err := us.NextWaiting(ctx)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// Starting its job takes it out of the wait in the same transaction:
		// it is always seen either waiting or being placed.
		_, err = s.enqueueTranscript(ctx, us, t, provider, true, s.transcriptBusy(ctx, us))
		switch {
		case errors.Is(err, store.ErrConflict):
			// Placed already, or being placed: it waits no more.
			if err := us.ClearWaiting(ctx, t.ID); err != nil {
				return err
			}
			continue
		case errors.Is(err, queue.ErrTooMany):
			// The queue is full: it waits for the next job of the user to
			// finish (startsWaiting).
			return nil
		}
		return err
	}
}

// afterTranscriptJob works out the week pages of the course of a job placing
// a transcript once it ends: its paragraphs have pages now.
func (s *Service) afterTranscriptJob(h queue.Handler) queue.Handler {
	return func(ctx context.Context, job queue.Job) (json.RawMessage, error) {
		out, err := h(ctx, job)
		var in JobInput
		if json.Unmarshal(job.Payload, &in) == nil {
			s.RefreshWeekPages(ctx, s.Store.ForUser(job.UserID), in.CourseID)
		}
		return out, err
	}
}

// startsWaiting starts the next transcript waiting to be placed once a job
// of the user ends: the queue has room again, and one placing a transcript
// is over.
func (s *Service) startsWaiting(h queue.Handler) queue.Handler {
	return func(ctx context.Context, job queue.Job) (json.RawMessage, error) {
		out, err := h(ctx, job)
		if err := s.placeNext(ctx, s.Store.ForUser(job.UserID), job.ID); err != nil {
			log.Printf("study: next transcript to place: %v", err)
		}
		return out, err
	}
}
