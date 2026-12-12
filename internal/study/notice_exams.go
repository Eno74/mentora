package study

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/lms"
	"harness/internal/queue"
	"harness/internal/study/planner"
	"harness/internal/study/store"
)

// Exams from the LMS's notices (item 109): a sync reads the course's new and
// changed notices; those whose words are about an exam are read with the
// student's model (by rules, as an estimate, without one), and what they
// announce waits for the student as a proposal against the course's events.
// A notice of results is not read: no score is kept.

// NoticeExams reads the notices of a course for the exams, quizzes,
// presentations and deadlines they announce. It has no tools: the notices are
// in the task.
var NoticeExams = agent.Kind{
	Name: "notice_exams",
	System: `You read announcements (notices) of a university course, posted in its learning management system, and find the exams, quizzes, presentations and assignment deadlines they announce. Call ` + agent.SubmitTool + ` once with the result.

` + untrusted + `

Take only what the notices say; leave a field empty (or 0) where they say nothing. Do not guess.
- One entry per dated thing a notice announces or changes, with the number of its notice. A notice may announce several, or none.
- A notice about results (grades, scores, answer sheets, appeals) announces nothing: return no entry for it, and never a score.
- kind: exam (a midterm or final), quiz, assignment (a deadline to hand something in), other (a presentation, anything else).
- title: short, as the course would name it: 중간고사, 기말고사, 퀴즈 2, 기말 프로젝트 발표.
- date is YYYY-MM-DD and time HH:MM (24-hour, the start). A date without a year is in the year that puts it nearest to the date the notice was posted.
- place: the room or building. format: how it is taken, short, in the notice's words (오픈북, 계산기 허용, 온라인 응시).
- scope_from and scope_to: the weeks of the scope when the notice names weeks, else 0. scope_text: the scope in the notice's words (chapters, pages, topics).
- weight: the percent of the grade when the notice says it, else 0.
Write title, place, format and scope_text in the language of the notices.`,
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"exams"},
		Properties: map[string]agent.Schema{
			"exams": {Type: "array", MaxItems: maxEvents, Items: &agent.Schema{
				Type:     "object",
				Required: []string{"notice", "kind", "title", "date", "time", "place", "scope_from", "scope_to", "scope_text", "format", "weight"},
				Properties: map[string]agent.Schema{
					"notice":     {Type: "integer", Description: "The number of the notice that announces it."},
					"kind":       {Type: "string", Enum: eventKinds},
					"title":      {Type: "string", MaxLength: 300},
					"date":       {Type: "string", Description: "YYYY-MM-DD, or empty.", MaxLength: 20},
					"time":       {Type: "string", Description: "HH:MM, or empty.", MaxLength: 20},
					"place":      {Type: "string", Description: "The room, or empty.", MaxLength: 300},
					"scope_from": {Type: "integer", Description: "First week of the scope, or 0."},
					"scope_to":   {Type: "integer", Description: "Last week of the scope, or 0."},
					"scope_text": {Type: "string", Description: "The scope in the notice's words, or empty.", MaxLength: 1000},
					"format":     {Type: "string", Description: "How it is taken, or empty.", MaxLength: 300},
					"weight":     {Type: "number", Description: "Percent of the grade, or 0."},
				},
			}},
		},
	},
	// MaxOutputTokens is the model's own limit (jobModel.input).
	Limits: agent.Limits{MaxSteps: 3, MaxTokens: 200_000, MaxToolOutput: 1 << 16},
}

// noticeTokens is how much notice text one sync gives the model; the rest
// waits for the next sync.
const noticeTokens = 30_000

var (
	// examWords make a notice worth reading for an exam.
	examWords = regexp.MustCompile(`(?i)중간|기말|시험|고사|퀴즈|발표|범위|시험장|오픈\s*북|\b(?:exams?|midterms?|finals?|quiz(?:zes)?)\b`)
	// resultWords in a title make a notice one of results.
	resultWords = regexp.MustCompile(`결과|성적|점수|채점|이의\s*신청|답안\s*(?:지\s*)?열람|등급`)
)

// examNotice says whether a notice may announce an exam: its words are about
// one, and its title is not about results.
func examNotice(title, body string) bool {
	return !resultWords.MatchString(title) && (examWords.MatchString(title) || examWords.MatchString(body))
}

// noticeHash is what a notice was read for exams with.
func noticeHash(n store.LMSItem) string {
	sum := sha256.Sum256([]byte(n.Title + "\x00" + n.Body))
	return hex.EncodeToString(sum[:8])
}

// readNoticeExams reads the LMS course's new and changed notices for exams
// and keeps what they announce as proposals of its Mentora course. The run's
// log says how many were kept and how they were read: "model", or "rules"
// (no model to read them; estimates). A failure of the model is logged by
// its code and leaves the notices for the next sync.
func (s *Service) readNoticeExams(ctx context.Context, us *store.UserStore, zone *time.Location, c store.LMSCourse, courseID int64) error {
	found, how, err := s.noticeExams(ctx, us, zone, c.ID, courseID)
	runLog := lmsLogOf(ctx)
	switch {
	case errors.As(err, new(*modelFailure)):
		runLog.line(ctx, c.Name, "notice_exams_failed", 0, LMSCode(err))
		return nil
	case err != nil:
		return err
	case how != "":
		runLog.line(ctx, c.Name, "notice_exams", found, how)
	}
	return nil
}

// modelFailure is a failure of the model that reads notices: its code is a
// *queue.Failure's or a problem's.
type modelFailure struct{ err error }

func (f *modelFailure) Error() string { return f.err.Error() }
func (f *modelFailure) Unwrap() error { return f.err }

// noticeExams is readNoticeExams without the log: how many it kept, and how.
func (s *Service) noticeExams(ctx context.Context, us *store.UserStore, zone *time.Location, course string, courseID int64) (int, string, error) {
	notices, err := us.LMSNotices(ctx, course)
	if err != nil {
		return 0, "", err
	}
	var todo []store.LMSItem
	for _, n := range notices {
		hash := noticeHash(n)
		if hash == n.Screened {
			continue
		}
		if examNotice(n.Title, n.Body) {
			todo = append(todo, n)
			continue
		}
		// Not about an exam (any more): nothing of it waits.
		if err := us.ReplaceNoticeExams(ctx, courseID, course, n.LMSID, nil); err != nil {
			return 0, "", err
		}
		if err := us.SetLMSNoticeScreened(ctx, n.ID, hash); err != nil {
			return 0, "", err
		}
	}
	if len(todo) == 0 {
		return 0, "", nil
	}
	now := time.Now().In(zone)
	events, err := us.Events(ctx, courseID)
	if err != nil {
		return 0, "", err
	}
	provider, err := s.keyProvider(ctx, us)
	if err != nil {
		return 0, "", err
	}
	how := "rules"
	var read [][]store.Event
	if provider == "" {
		for _, n := range todo {
			read = append(read, noticeRules(n, now))
		}
	} else {
		how = "model"
		budget := 0
		for i, n := range todo {
			budget += llm.EstimateTokens(n.Title + n.Body)
			if i > 0 && budget > noticeTokens {
				todo = todo[:i] // the rest at the next sync
				break
			}
		}
		if read, err = s.noticeModel(ctx, us, provider, todo, now); err != nil {
			return 0, how, err
		}
	}
	found := 0
	today := now.Format("2006-01-02")
	for i, n := range todo {
		list := noticeProposals(n, read[i], events, today, how == "rules")
		if err := us.ReplaceNoticeExams(ctx, courseID, course, n.LMSID, list); err != nil {
			return found, how, err
		}
		if err := us.SetLMSNoticeScreened(ctx, n.ID, noticeHash(n)); err != nil {
			return found, how, err
		}
		found += len(list)
	}
	return found, how, nil
}

// keyProvider is the first provider the student has a key for, "" when none.
func (s *Service) keyProvider(ctx context.Context, us *store.UserStore) (string, error) {
	keys, err := us.Keys(ctx)
	if err != nil {
		return "", err
	}
	for _, k := range keys {
		if _, ok := s.provider(k.Provider); ok {
			return k.Provider, nil
		}
	}
	return "", nil
}

// noticeModel reads the notices with the student's model: what each
// announces, in the order of notices.
func (s *Service) noticeModel(ctx context.Context, us *store.UserStore, provider string, notices []store.LMSItem, now time.Time) ([][]store.Event, error) {
	m, err := s.jobModel(ctx, us, "lms notices", provider)
	var f *queue.Failure
	if errors.As(err, &f) {
		return nil, &modelFailure{err}
	}
	if err != nil {
		return nil, err
	}
	heading, _ := json.Marshal(map[string]string{"today": now.Format("2006-01-02")})
	var task strings.Builder
	task.Write(heading)
	for i, n := range notices {
		fmt.Fprintf(&task, "\n\n=== notice %d ===\ntitle: %s\nposted: %s\n%s\n=== end of notice %d ===", i+1, n.Title, n.At, n.Body, i+1)
	}
	res, err := agent.Run(ctx, m.input(agent.Input{Kind: NoticeExams, Task: task.String()}))
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		code, message := agent.Describe(err)
		return nil, &modelFailure{problem(http.StatusBadGateway, code, "%s", message)}
	}
	var raw struct {
		Exams []struct {
			Notice int `json:"notice"`
			store.Event
		} `json:"exams"`
	}
	if err := json.Unmarshal(res.Value, &raw); err != nil {
		return nil, fmt.Errorf("study: notice result: %w", err)
	}
	out := make([][]store.Event, len(notices))
	for _, e := range raw.Exams {
		if e.Notice >= 1 && e.Notice <= len(notices) {
			out[e.Notice-1] = append(out[e.Notice-1], e.Event)
		}
	}
	return out, nil
}

// noticeProposals turns what a notice announces into proposals for the
// course: tidied, matched with the event each changes, without the ones over
// already, those that say nothing but a name, and those the course has as
// they are.
func noticeProposals(n store.LMSItem, read []store.Event, events []store.Event, today string, estimated bool) []store.NoticeExam {
	var out []store.NoticeExam
	for _, e := range read {
		e, _ = normalizeEvent(e, false)
		if e.Title == "" || e.Date != "" && e.Date < today {
			continue
		}
		if e.Date == "" && e.Place == "" && e.ScopeFrom == 0 && e.ScopeText == "" && e.Format == "" && e.Weight == 0 {
			continue
		}
		p := store.NoticeExam{NoticeTitle: n.Title, NoticeURL: webLink(n.ViewURL), Posted: n.At, Kind: e.Kind, Title: e.Title, Date: e.Date,
			Time: e.Time, Place: e.Place, ScopeFrom: e.ScopeFrom, ScopeTo: e.ScopeTo, ScopeText: e.ScopeText, Format: e.Format, Weight: e.Weight,
			Estimated: estimated}
		if old := noticeEvent(events, e.Kind, e.Title); old != nil {
			if sameAsEvent(p, *old) {
				continue
			}
			p.EventID = old.ID
		}
		out = append(out, p)
	}
	return out
}

// sameAsEvent says whether every value a notice gives is what the event has.
func sameAsEvent(p store.NoticeExam, e store.Event) bool {
	same := func(a, b string) bool { return a == "" || a == b }
	return same(p.Date, e.Date) && same(p.Time, e.Time) && same(p.Place, e.Place) && same(p.ScopeText, e.ScopeText) && same(p.Format, e.Format) &&
		(p.ScopeFrom == 0 || p.ScopeFrom == e.ScopeFrom && p.ScopeTo == e.ScopeTo) && (p.Weight == 0 || p.Weight == e.Weight)
}

// noticeEvent is the course's event a notice's exam is about: the one of the
// same kind and name, else the only one of the same term (중간, 기말, 퀴즈 2,
// 발표, ...); nil for a new one.
func noticeEvent(events []store.Event, kind, title string) *store.Event {
	for i, e := range events {
		if e.Kind == kind && nameKey(e.Title) == nameKey(title) {
			return &events[i]
		}
	}
	term := examTerm(title)
	if term == "" {
		return nil
	}
	exam := term == "mid" || term == "final"
	var found *store.Event
	for i, e := range events {
		if examTerm(e.Title) != term || exam && e.Kind != "exam" && e.Kind != "quiz" {
			continue
		}
		if found != nil {
			return nil // two of the term: neither is surely the one
		}
		found = &events[i]
	}
	return found
}

var quizNumber = regexp.MustCompile(`(?i)(?:퀴즈|quiz)\s*#?\s*(\d+)`)

// examTerm is which exam of a term a name says: "mid", "final",
// "final-project", "presentation", "quiz 2", "quiz", or "".
func examTerm(title string) string {
	t := strings.ToLower(title)
	project := strings.Contains(t, "발표") || strings.Contains(t, "프로젝트") || strings.Contains(t, "project")
	switch {
	case strings.Contains(t, "중간") || strings.Contains(t, "midterm"):
		if project {
			return "mid-project"
		}
		return "mid"
	case strings.Contains(t, "기말") || strings.Contains(t, "final"):
		if project {
			return "final-project"
		}
		return "final"
	case strings.Contains(t, "퀴즈") || strings.Contains(t, "quiz"):
		if m := quizNumber.FindStringSubmatch(t); m != nil {
			return "quiz " + m[1]
		}
		return "quiz"
	case strings.Contains(t, "발표") || strings.Contains(t, "presentation"):
		return "presentation"
	}
	return ""
}

var (
	noticeNoise   = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)|【[^】]*】|안내|공지|알림|관련|사항|일정|변경|입니다|합니다|[!.?:：]`)
	dateLine      = regexp.MustCompile(`일시|날짜|일자|시간|일정|언제|시각|\b(?:date|time|when)\b`)
	placeLine     = regexp.MustCompile(`(?i)(?:고사실|시험장|시험\s*장소|장소|강의실|room)\s*(?:[:：]|은\s|는\s)\s*(.+)`)
	scopeLine     = regexp.MustCompile(`(?i)(?:시험\s*)?범위\s*(?:[:：]|은\s|는\s)\s*(.+)`)
	scopeWeeks    = regexp.MustCompile(`(\d{1,2})\s*주\s*차?\s*(?:~|-|–|부터)\s*(\d{1,2})\s*주`)
	weightLine    = regexp.MustCompile(`반영|비중|배점|비율|weight`)
	weightPercent = regexp.MustCompile(`(\d{1,3}(?:\.\d+)?)\s*%`)
	noticeFormats = []struct {
		re   *regexp.Regexp
		text string
	}{
		{regexp.MustCompile(`(?i)오픈\s*북|open\s*book`), "오픈북"},
		{regexp.MustCompile(`(?i)클로즈드\s*북|closed\s*book`), "클로즈드북"},
		{regexp.MustCompile(`(?i)치트\s*시트|cheat\s*sheet|A4\s*(?:용지|한\s*장|1\s*장)`), "정리 종이 허용"},
		{regexp.MustCompile(`공학용\s*계산기|손\s*계산기|계산기`), "계산기"},
		{regexp.MustCompile(`(?i)비대면|온라인|online`), "온라인"},
		{regexp.MustCompile(`대면\s*(?:시험|응시)|오프라인`), "대면"},
	}
)

// noticeRules reads what a notice announces by its words and dates, without
// a model: one entry at most, an estimate.
func noticeRules(n store.LMSItem, now time.Time) []store.Event {
	title, text := n.Title, n.Title+"\n"+n.Body
	e := store.Event{Kind: "exam"}
	label := strings.Join(strings.Fields(noticeNoise.ReplaceAllString(title, " ")), " ")
	term := examTerm(title)
	if term == "" {
		term = examTerm(n.Body)
	}
	switch {
	case strings.HasPrefix(term, "quiz"):
		e.Kind, e.Title = "quiz", "퀴즈"
		if num := strings.TrimPrefix(term, "quiz"); num != "" {
			e.Title += num
		}
	case term == "mid":
		e.Title = "중간고사"
	case term == "final":
		e.Title = "기말고사"
	case strings.Contains(term, "project") || term == "presentation":
		e.Kind, e.Title = "other", label
	case strings.Contains(title, "과제"):
		e.Kind, e.Title = "assignment", label
	default:
		e.Title = label
	}
	if e.Title == "" {
		e.Title = "시험"
	}
	// The posting date places a date without a year.
	ref := now
	if t, ok := lms.ParseTime(n.At); ok {
		ref = t
	}
	lines := strings.Split(text, "\n")
	when, ok := time.Time{}, false
	for _, l := range lines {
		if dateLine.MatchString(l) {
			if when, ok = lms.FirstTime(l, ref); ok {
				break
			}
		}
	}
	if !ok {
		when, ok = lms.FirstTime(text, ref)
	}
	if ok {
		e.Date = when.Format("2006-01-02")
		if when.Hour() != 0 || when.Minute() != 0 {
			e.Time = when.Format("15:04")
		}
	}
	for _, l := range strings.Split(n.Body, "\n") {
		if m := placeLine.FindStringSubmatch(l); m != nil && e.Place == "" {
			e.Place = cleanName(m[1], 60)
		}
		if m := scopeLine.FindStringSubmatch(l); m != nil && e.ScopeText == "" {
			e.ScopeText = cleanName(m[1], 200)
		}
		if weightLine.MatchString(l) && e.Weight == 0 {
			if m := weightPercent.FindStringSubmatch(l); m != nil {
				e.Weight, _ = strconv.ParseFloat(m[1], 64)
			}
		}
	}
	if m := scopeWeeks.FindStringSubmatch(cmp.Or(e.ScopeText, text)); m != nil {
		e.ScopeFrom, _ = strconv.Atoi(m[1])
		e.ScopeTo, _ = strconv.Atoi(m[2])
	}
	var formats []string
	for _, f := range noticeFormats {
		if f.re.MatchString(text) {
			formats = append(formats, f.text)
		}
	}
	e.Format = strings.Join(formats, ", ")
	return []store.Event{e}
}

// NoticeExamView is a notice's exam as the page shows it. Recommend says the
// notice's values are the ones to take: it is newer than the event's values
// and the student did not set them by hand. Why is "new" (no such event yet),
// "newer", "older" (the event was set after the notice) or "edited".
type NoticeExamView struct {
	store.NoticeExam
	Recommend bool   `json:"recommend"`
	Why       string `json:"why"`
}

// noticeExamViews tells, of each, whether to take it, against events.
func noticeExamViews(list []store.NoticeExam, events []store.Event) []NoticeExamView {
	out := make([]NoticeExamView, 0, len(list))
	for _, n := range list {
		v := NoticeExamView{NoticeExam: n, Recommend: true, Why: "new"}
		for _, e := range events {
			if e.ID != n.EventID || n.EventID == 0 {
				continue
			}
			v.Why = "newer"
			if posted, err := time.ParseInLocation("2006-01-02 15:04", n.Posted, lms.Seoul); err == nil && posted.UnixMilli() < e.CreatedAt {
				v.Why = "older"
			}
			if e.Edited {
				v.Why = "edited"
			}
			v.Recommend = v.Why == "newer"
		}
		if v.Why == "new" {
			v.EventID = 0 // its event is gone
		}
		out = append(out, v)
	}
	return out
}

// NoticeExamsOf returns what notices announced that waits for the student:
// of a course, or with courseID 0 of every course.
func (s *Service) NoticeExamsOf(ctx context.Context, us *store.UserStore, courseID int64) ([]NoticeExamView, error) {
	list, err := us.NoticeExams(ctx, courseID)
	if err != nil {
		return nil, err
	}
	var events []store.Event
	if courseID == 0 {
		events, err = us.AllEvents(ctx)
	} else {
		events, err = us.Events(ctx, courseID)
	}
	if err != nil {
		return nil, err
	}
	return noticeExamViews(list, events), nil
}

// NoticeApplied is what applying a notice's exam did: the event as it is
// now, and the plan made again.
type NoticeApplied struct {
	Event  store.Event      `json:"event"`
	Replan ImportanceResult `json:"replan"`
}

// ApplyNoticeExam puts the values the student chose on the confirm screen
// (e, the whole event) in the event a notice's exam changes, or in a new
// event, naming the notice as their source; when the student has a plan, it
// is made again at once. today and now are as for ProposePlan.
func (s *Service) ApplyNoticeExam(ctx context.Context, us *store.UserStore, id int64, e store.Event, today string, now int) (NoticeApplied, error) {
	out := NoticeApplied{Replan: ImportanceResult{Courses: []ImportanceShift{}}}
	if _, ok := planner.ParseDay(today); !ok || now < 0 || now > 24*60 {
		return out, problem(http.StatusBadRequest, "invalid_request", "today must be YYYY-MM-DD and now the minutes of the day.")
	}
	e, err := normalizeEvent(e, true)
	if err != nil {
		return out, err
	}
	if out.Event, err = us.ApplyNoticeExam(ctx, id, e); err != nil {
		return out, storeError(err)
	}
	// The notice's files go with the event.
	if _, err := attachTaskFiles(ctx, us, out.Event.CourseID, func(f store.TaskFile) bool { return f.EventID == out.Event.ID }); err != nil {
		return out, err
	}
	out.Replan, err = s.replan(ctx, us, today, now, func(p PlanProposal) error { return us.ReplacePlan(ctx, today, p.Items, p.Unplaced) })
	return out, err
}

// DismissNoticeExam leaves the course as it is.
func (s *Service) DismissNoticeExam(ctx context.Context, us *store.UserStore, id int64) error {
	return storeError(us.DismissNoticeExam(ctx, id))
}
