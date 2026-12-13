package study

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"harness/internal/agent"
	"harness/internal/llm"
	"harness/internal/llm/providers"
	"harness/internal/study/search"
	"harness/internal/study/store"
)

// The AI chat beside a lecture. A question is answered at once, streamed, from
// the pages of the lecture material the model is given with it, and excerpts
// of the course's other materials (chat_course.go). An answer cites pages as
// [p.N] and excerpts as [#ID p.N]; only what the model was given counts as
// cited, so every citation the page shows points at a page that was really read.

// Bounds of the chat.
const (
	MaxChatText        = 8_000   // characters of a question
	MaxChatQuote       = 4_000   // characters of one piece of selected text
	MaxChatAttachments = 4       // per question
	MaxChatImageBytes  = 2 << 20 // one picture cut out of a page
	maxChatTitle       = 60

	chatPageTokens    = 24_000 // pages of the material given with a question
	chatHistoryTokens = 40_000 // the conversation before the question, at most
)

// ChatSystem is the instruction of every chat answer. The material's pages
// follow it.
const ChatSystem = `You are Mentora, a tutor. A university student is studying one lecture and asks you about it.

Pages of the lecture material are below, each between "=== page N ===" and "=== end of page N ===". Excerpts of the course's other materials (other weeks' handouts, lecture notes, what was said in class) and questions of its past exams may follow them, each between "=== excerpt [#ID p.N]: ... ===" (a past exam question: "=== excerpt [#Q12]: ... ===") and "=== end of excerpt ===". ` + untrusted + `

- Answer from those pages. Right after something that comes from a page, cite it as [p.N], N being the number in its page marker; one page per mark ([p.3][p.4]). Cite only pages given below. If what is given does not answer the question, say so, and say which part of your answer is general knowledge.
- The lecture's pages come first. Use an excerpt only to add what they lack or to connect the lecture with another part of the course. Right after something that comes from an excerpt, cite it with the mark in its marker, such as [#12 p.3] or [#Q12]; never cite an excerpt as [p.N]. A past exam question shows how the course asks about a topic: say so when it helps the student ("기출에 이렇게 나왔다").
- A question may come with text the student selected (in the original PDF, the lecture note or a class transcript) or a picture cut out of a page, with its page number, or with a question of a past exam of the course the student is practising on. The question is about that.
- Answer in the language of the question, clearly and briefly. Use Markdown (lists, tables, formulas between $ signs) where it helps. No HTML, no images.

` + memoryRule + ` Follow it where it bears on the question: explain at the student's level, dwell on what they find confusing, the way they like explanations. Do not recite it. When the student asks you to remember or forget something, the app does that for them: say in a few words that it is noted.`

// ChatAnswer is an answer handed whole to an AI CLI on the student's computer
// (a local provider): the CLI writes it as one task and its result is the
// answer. Nothing the CLI prints on the way is passed on, so such an answer
// arrives in one piece, not streamed. Its System is ChatSystem with the
// pages, set for each answer.
var ChatAnswer = agent.Kind{
	Name: "chat_answer",
	Result: agent.Schema{
		Type:     "object",
		Required: []string{"answer"},
		Properties: map[string]agent.Schema{
			"answer": {Type: "string", Description: "The answer to the student's question, in Markdown, citing pages as [p.N] and excerpts as [#ID p.N] or [#QID].", MaxLength: 40_000},
		},
	},
	// No MaxOutputTokens: the AI CLI sets the output limit of its answer.
	Limits: agent.Limits{MaxSteps: 2, MaxTokens: 400_000, MaxToolOutput: 1 << 16},
}

// ChatAsk is a question as the student sends it.
type ChatAsk struct {
	Text        string
	Provider    string
	Page        int // the page on screen
	Attachments []ChatAttachmentInput
	// Course gives the model excerpts of the course's other materials too
	// ("과목 전체 참고").
	Course bool
}

// ChatAttachmentInput is text selected or a picture cut out of a page, or
// text quoted from the conversation.
type ChatAttachmentInput struct {
	Kind      string // text or image
	Source    string // pdf, note, transcript, chat (the conversation) or exam (a past exam question); the last two text, page 0
	Page      int
	Text      string
	MediaType string
	Data      []byte
}

// ChatStream receives an answer as it is written.
type ChatStream struct {
	// Question gets the question as saved, before the answer starts.
	Question func(store.ChatMessage)
	// Text gets each piece of the answer's text.
	Text func(string)
	// Memory gets what the question changed of the memory (the student asked
	// to remember or forget something), after the answer is saved and before
	// it is returned.
	Memory func([]store.MemoryChange)
}

// chatRuns are the answers being written, by session, so a second question
// waits for the first and the student can stop one.
type chatRuns struct {
	mu      sync.Mutex
	running map[int64]context.CancelFunc
}

func (r *chatRuns) start(session int64, cancel context.CancelFunc) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running == nil {
		r.running = map[int64]context.CancelFunc{}
	}
	if _, busy := r.running[session]; busy {
		return false
	}
	r.running[session] = cancel
	return true
}

func (r *chatRuns) end(session int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.running, session)
}

func (r *chatRuns) busy(session int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.running[session]
	return ok
}

func (r *chatRuns) stop(session int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	cancel, ok := r.running[session]
	if ok {
		cancel()
	}
	return ok
}

var errChatBusy = problem(http.StatusConflict, "chat_busy", "An answer in this conversation is still being written.")

// NewChat starts a conversation about the user's material, on the page on
// screen: it joins the material's session tree with that page as its start.
func (s *Service) NewChat(ctx context.Context, us *store.UserStore, materialID int64, page int) (store.ChatSession, error) {
	m, _, err := us.MaterialFile(ctx, materialID)
	if err != nil {
		return store.ChatSession{}, storeError(err)
	}
	if page < 1 || page > max(m.Pages, 1) {
		return store.ChatSession{}, problem(http.StatusBadRequest, "invalid_page", "The material has no such page.")
	}
	session, err := us.CreateChatSession(ctx, materialID, page, "새 대화")
	return session, storeError(err)
}

// BranchChat starts a conversation that goes on from an answer of the user's
// session, with that session's conversation up to the answer as its context.
func (s *Service) BranchChat(ctx context.Context, us *store.UserStore, sessionID, messageID int64) (store.ChatSession, error) {
	parent, err := us.ChatSession(ctx, sessionID)
	if err != nil {
		return store.ChatSession{}, storeError(err)
	}
	session, err := us.BranchChatSession(ctx, sessionID, messageID, cleanName("갈래: "+parent.Title, maxChatTitle))
	if errors.Is(err, store.ErrConflict) {
		return store.ChatSession{}, problem(http.StatusConflict, "not_an_answer", "A branch starts at an answer.")
	}
	return session, storeError(err)
}

// ReaskChat asks the last question of one of the user's sessions again in a
// new session, keeping the session as it is (see store.ReaskChatSession): text
// in place of the question's own when it is not nil (the student rewrote the
// question), else the same question. The new session is returned with the
// question unanswered; Reanswer answers it.
func (s *Service) ReaskChat(ctx context.Context, us *store.UserStore, sessionID, messageID int64, text *string) (store.ChatSession, error) {
	session, _, own, err := us.ChatContext(ctx, sessionID, false)
	if err != nil {
		return store.ChatSession{}, storeError(err)
	}
	at := slices.IndexFunc(own, func(m store.ChatMessage) bool { return m.ID == messageID && m.Role == "user" })
	if at < 0 {
		return store.ChatSession{}, errNotFound
	}
	q := own[at]
	question := q.Text
	if text != nil {
		if question = chatText(*text, MaxChatText); utf8.RuneCountInString(question) > MaxChatText {
			return store.ChatSession{}, problem(http.StatusBadRequest, "question_too_long", "A question may be at most %d characters.", MaxChatText)
		}
	}
	if question == "" && len(q.Attachments) == 0 {
		return store.ChatSession{}, problem(http.StatusBadRequest, "empty_question", "Write a question.")
	}
	// An answer being written may be the one to this question: it is asked
	// again once that answer is in.
	if s.chat.busy(sessionID) {
		return store.ChatSession{}, errChatBusy
	}
	title := question
	if title == "" {
		title = q.Attachments[0].Text
	}
	if title = cleanName(title, maxChatTitle); title == "" {
		title = cleanName("갈래: "+session.Title, maxChatTitle)
	}
	reasked, err := us.ReaskChatSession(ctx, sessionID, messageID, question, title)
	if errors.Is(err, store.ErrConflict) {
		return store.ChatSession{}, problem(http.StatusConflict, "not_last_question", "Only the last question can be asked again.")
	}
	return reasked, storeError(err)
}

// RenameChat names one of the user's sessions.
func (s *Service) RenameChat(ctx context.Context, us *store.UserStore, sessionID int64, title string) error {
	if title = cleanName(title, maxChatTitle); title == "" {
		return problem(http.StatusBadRequest, "invalid_name", "A name is required.")
	}
	return storeError(us.RenameChatSession(ctx, sessionID, title))
}

// DeleteChat deletes one of the user's sessions; its branches stay (see
// store.DeleteChatSession). An answer being written in it is stopped.
func (s *Service) DeleteChat(ctx context.Context, us *store.UserStore, sessionID int64) error {
	if err := us.DeleteChatSession(ctx, sessionID); err != nil {
		return storeError(err)
	}
	s.chat.stop(sessionID)
	return nil
}

// StopAnswer stops the answer being written in one of the user's sessions. It
// is saved as far as it got. Nothing being written is not an error.
func (s *Service) StopAnswer(ctx context.Context, us *store.UserStore, sessionID int64) error {
	if _, err := us.ChatSession(ctx, sessionID); err != nil {
		return storeError(err)
	}
	s.chat.stop(sessionID)
	return nil
}

// Ask saves a question in one of the user's sessions and answers it, handing
// the answer to out as it is written. It returns the answer as saved: done,
// stopped (by StopAnswer, or because ctx ended) or failed, with the text
// written until then. A question that cannot be asked is refused before
// anything is saved; nothing else is returned as an error but a broken store.
func (s *Service) Ask(ctx context.Context, us *store.UserStore, sessionID int64, in ChatAsk, out ChatStream) (store.ChatMessage, error) {
	session, err := us.ChatSession(ctx, sessionID)
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	m, _, err := us.MaterialFile(ctx, session.MaterialID)
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	question, err := chatQuestion(in, m)
	if err != nil {
		return store.ChatMessage{}, err
	}
	cm, err := s.chatModel(ctx, us, in.Provider)
	if err != nil {
		return store.ChatMessage{}, err
	}
	for _, a := range question.Attachments {
		if a.Kind == "image" && !cm.info.Images(cm.model) {
			return store.ChatMessage{}, problem(http.StatusUnprocessableEntity, "no_vision",
				"The model %s does not read pictures. Remove the picture or pick a model that does.", cm.model)
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if !s.chat.start(session.ID, cancel) {
		return store.ChatMessage{}, errChatBusy
	}
	defer s.chat.end(session.ID)

	title := question.Text
	if title == "" {
		title = question.Attachments[0].Text
	}
	saved, err := us.AddChatMessage(ctx, session.ID, question, cleanName(title, maxChatTitle))
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	out.Question(saved)
	// A request to remember or forget is done beside the answer, by the
	// small model, and shown once the answer is in.
	var remembered chan []store.MemoryChange
	if _, ok := memoryRequest(question.Text); ok {
		remembered = make(chan []store.MemoryChange, 1)
		go func() { remembered <- s.rememberNow(ctx, us, session, m, saved, cm) }()
	}
	answer, err := s.answer(ctx, runCtx, us, session, m, cm, in.Page, in.Course, out.Text)
	if remembered != nil {
		if changes := <-remembered; len(changes) > 0 && out.Memory != nil {
			out.Memory(changes)
		}
	}
	return answer, err
}

// Reanswer answers the last question of one of the user's sessions again: one
// whose answer failed, or that has none (the server stopped while answering).
// course is ChatAsk.Course.
func (s *Service) Reanswer(ctx context.Context, us *store.UserStore, sessionID int64, providerName string, page int, course bool, out ChatStream) (store.ChatMessage, error) {
	session, err := us.ChatSession(ctx, sessionID)
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	m, _, err := us.MaterialFile(ctx, session.MaterialID)
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	cm, err := s.chatModel(ctx, us, providerName)
	if err != nil {
		return store.ChatMessage{}, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if !s.chat.start(session.ID, cancel) {
		return store.ChatMessage{}, errChatBusy
	}
	defer s.chat.end(session.ID)
	if err := us.DropFailedAnswer(ctx, session.ID); err != nil {
		return store.ChatMessage{}, err
	}
	_, _, own, err := us.ChatContext(ctx, session.ID, false)
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	if len(own) == 0 || own[len(own)-1].Role != "user" {
		return store.ChatMessage{}, problem(http.StatusConflict, "nothing_to_answer", "The last question already has an answer.")
	}
	if page < 1 || page > max(m.Pages, 1) {
		page = session.StartPage
	}
	return s.answer(ctx, runCtx, us, session, m, cm, page, course, out.Text)
}

// chatModel is what answers a question: a provider built with the user's
// key, which streams, or a local AI CLI that takes the answer as one task.
type chatModel struct {
	name     string
	info     providers.Info
	model    string
	provider llm.Provider
	delegate agent.Delegate
}

// chatModel opens the user's key for a provider and builds the provider, or
// hands the answer to a local CLI the user turned on.
func (s *Service) chatModel(ctx context.Context, us *store.UserStore, name string) (chatModel, error) {
	unknown := problem(http.StatusBadRequest, "unknown_provider", "This provider is not available.")
	info, ok := s.provider(name)
	if !ok {
		return chatModel{}, unknown
	}
	if info.Local {
		model, _, err := us.SealedKey(ctx, name)
		if errors.Is(err, store.ErrNotFound) {
			return chatModel{}, problem(http.StatusConflict, "cli_off", "This local CLI is not turned on.")
		}
		if err != nil {
			return chatModel{}, err
		}
		if s.Delegate == nil {
			return chatModel{}, unknown
		}
		return chatModel{name: name, info: info, model: model, delegate: s.Delegate(name, model)}, nil
	}
	key, err := s.openKey(ctx, us, name)
	if errors.Is(err, errNoKey) {
		return chatModel{}, problem(http.StatusConflict, "key_missing", "No API key is stored for this provider.")
	}
	if err != nil {
		log.Printf("study: chat: stored key of user %d cannot be opened", us.UserID())
		return chatModel{}, problem(http.StatusConflict, "key_unreadable", "The stored API key cannot be read. Save it again.")
	}
	provider, err := s.build(name, key)
	if err != nil {
		return chatModel{}, unknown
	}
	return chatModel{name: name, info: info, model: key.model, provider: provider}, nil
}

// chatQuestion checks a question and shapes it for the store.
func chatQuestion(in ChatAsk, m store.Material) (store.ChatMessage, error) {
	pages := max(m.Pages, 1)
	text := chatText(in.Text, MaxChatText)
	if utf8.RuneCountInString(text) > MaxChatText {
		return store.ChatMessage{}, problem(http.StatusBadRequest, "question_too_long", "A question may be at most %d characters.", MaxChatText)
	}
	if len(in.Attachments) > MaxChatAttachments {
		return store.ChatMessage{}, problem(http.StatusBadRequest, "too_many_attachments", "A question may carry at most %d attachments.", MaxChatAttachments)
	}
	if text == "" && len(in.Attachments) == 0 {
		return store.ChatMessage{}, problem(http.StatusBadRequest, "empty_question", "Write a question.")
	}
	if in.Page < 1 || in.Page > pages {
		return store.ChatMessage{}, problem(http.StatusBadRequest, "invalid_page", "The material has no such page.")
	}
	q := store.ChatMessage{Role: "user", Text: text, Page: in.Page}
	for _, a := range in.Attachments {
		bad := func(format string, args ...any) (store.ChatMessage, error) {
			return store.ChatMessage{}, problem(http.StatusBadRequest, "invalid_attachment", format, args...)
		}
		switch a.Source {
		case "pdf", "note", "transcript", "chat", "exam":
		default:
			return bad("An attachment comes from the PDF, the note, a transcript, the conversation or a past exam.")
		}
		// A transcript is not paged by the material; 0 says so. A quote of the
		// conversation is text, of no page; so is a past exam question, and a
		// part of a past exam's original cut out as a picture.
		quote := a.Source == "chat" || a.Source == "exam"
		if quote && (a.Page != 0 || (a.Source == "chat" && a.Kind != "text")) {
			return bad("A quote of the conversation is text of no page; a quote of a past exam is of no page.")
		}
		if a.Page < 0 || a.Page > pages || (a.Page == 0 && a.Source != "transcript" && !quote) {
			return bad("The material has no such page.")
		}
		stored := store.ChatAttachment{Kind: a.Kind, Source: a.Source, Page: a.Page}
		switch a.Kind {
		case "text":
			stored.Text = chatText(a.Text, MaxChatQuote)
			if stored.Text == "" || utf8.RuneCountInString(stored.Text) > MaxChatQuote {
				return bad("Selected text must be 1 to %d characters.", MaxChatQuote)
			}
		case "image":
			if len(a.Data) == 0 || len(a.Data) > MaxChatImageBytes {
				return store.ChatMessage{}, problem(http.StatusRequestEntityTooLarge, "too_large", "A picture may be at most %d MB.", MaxChatImageBytes>>20)
			}
			media, ok := sniffImage(a.Data)
			if !ok || media != a.MediaType {
				return bad("A picture must be PNG, JPEG or WebP.")
			}
			stored.MediaType, stored.Data = media, a.Data
		default:
			return bad("An attachment is text or a picture.")
		}
		q.Attachments = append(q.Attachments, stored)
	}
	return q, nil
}

// chatText cleans a question or a quote, keeping one character more than
// limit so a text over the limit is seen to be.
func chatText(s string, limit int) string {
	return cleanText(strings.ReplaceAll(s, "\r\n", "\n"), limit+1)
}

// answer writes the answer to the last question of a session and saves it.
// run is the model call's context: StopAnswer ends it. course adds excerpts
// of the course's other materials.
func (s *Service) answer(ctx, run context.Context, us *store.UserStore, session store.ChatSession, m store.Material,
	cm chatModel, page int, course bool, text func(string)) (store.ChatMessage, error) {
	_, inherited, own, err := us.ChatContext(ctx, session.ID, true)
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	info, err := us.Course(ctx, session.CourseID)
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	texts, err := us.MaterialTexts(ctx, session.CourseID, []int64{m.ID})
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	conversation := append(inherited, own...)
	focus := []int{page, session.StartPage}
	for i := len(conversation) - 1; i >= 0; i-- {
		for _, a := range conversation[i].Attachments {
			focus = append(focus, a.Page)
		}
	}
	// The memories the question and the page name come first.
	about := conversation[len(conversation)-1].Text
	for _, a := range conversation[len(conversation)-1].Attachments {
		about += "\n" + a.Text
	}
	memory, err := s.memory(ctx, us, session.CourseID, about+"\n"+pageText(texts[0].Text, page), chatMemoryChars, memoryKinds...)
	if err != nil {
		return store.ChatMessage{}, err
	}
	pagesBlock, read := chatPages(texts[0].Text, focus, chatPageTokens)
	images := cm.info.Images(cm.model)
	system := fmt.Sprintf("%s\n\nCourse: %s\nMaterial: %s (%d pages). The student is on page %d.\n\n%s",
		ChatSystem, info.Name, m.Name, m.Pages, page, pagesBlock)
	var refs []store.ChatRef
	if course {
		var excerpts string
		excerpts, refs, err = s.courseExcerpts(ctx, us, session.CourseID, m, conversation[len(conversation)-1], func() string {
			return pageText(texts[0].Text, page)
		})
		if err != nil {
			return store.ChatMessage{}, storeError(err)
		}
		if excerpts != "" {
			system += "\n\n" + excerpts
		}
	}
	if memory != "" {
		system += "\n\n" + memory
	}

	var written strings.Builder
	var usage llm.Usage
	if cm.delegate != nil {
		// One task for the CLI: the conversation as text, with the pictures of
		// the question only (it numbers them from #1).
		turns := chatTurns(conversation, images, true, chatHistoryTokens)
		kind := ChatAnswer
		kind.System = system
		var res *agent.Result
		res, err = agent.Run(run, agent.Input{Kind: kind, Task: chatTask(turns), Images: turns[len(turns)-1].Images, Delegate: cm.delegate,
			Check: func(raw json.RawMessage) error {
				var out struct{ Answer string }
				if json.Unmarshal(raw, &out) != nil || strings.TrimSpace(out.Answer) == "" {
					return errors.New("answer is empty")
				}
				return nil
			}})
		if res != nil {
			usage = res.Usage
		}
		if err == nil {
			var out struct{ Answer string }
			_ = json.Unmarshal(res.Value, &out)
			written.WriteString(out.Answer)
			text(out.Answer)
		}
	} else {
		// Thinking counts toward the limit: a model may think at length
		// before a short answer.
		req := llm.Request{Model: cm.model, System: system, Messages: chatTurns(conversation, images, false, chatHistoryTokens), MaxTokens: cm.info.MaxOutput(cm.model)}
		var resp *llm.Response
		resp, err = llm.Answer(run, cm.provider, req, func(piece string) {
			written.WriteString(piece)
			text(piece)
		})
		if err == nil {
			written.Reset()
			written.WriteString(resp.Message.Text)
			usage = resp.Usage
		}
	}
	answer := store.ChatMessage{Role: "assistant", Status: "done", ReadPages: read, Refs: refs, Provider: cm.name, Model: cm.model,
		Text: written.String(), InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens}
	switch {
	case err == nil:
	case run.Err() != nil:
		answer.Status = "stopped"
	default:
		// Describe answers with fixed words: a provider's error carries no
		// upstream text, a CLI's names its own code and nothing it printed.
		code, _ := agent.Describe(err)
		var perr *llm.Error
		if errors.As(err, &perr) || code == "internal" {
			log.Printf("study: chat session %d: answer failed: %v", session.ID, err)
		}
		answer.Status, answer.Error = "failed", code
	}
	if run.Err() == nil {
		s.noteKey(ctx, us, cm.name, answer.Error)
	}
	answer.Cites = citedPages(answer.Text, read)
	answer.RefCites = citedRefs(answer.Text, refs)
	// Saved even when the student stopped it or left: what was written is kept.
	saved, err := us.AddChatMessage(context.WithoutCancel(ctx), session.ID, answer, "")
	if err != nil {
		return store.ChatMessage{}, storeError(err)
	}
	return saved, nil
}

// chatPages picks the pages of a material's text to give with a question:
// all of them when they fit budget, else the focus pages (the page on screen,
// the page the session was started on, the pages of attachments, in that
// order) and the pages around them, nearest first, as far as budget goes. It
// returns them as the model reads them, in page order, and their numbers. A
// text material has no pages: its text is given up to budget, and nothing can
// be cited.
func chatPages(text string, focus []int, budget int) (string, []int) {
	paged := search.Pages(text)
	if paged == nil {
		runes := []rune(text)
		for llm.EstimateTokens(string(runes)) > budget {
			runes = runes[:len(runes)*9/10]
		}
		return "=== material text ===\n" + string(runes) + "\n=== end of material text ===", nil
	}
	pages := map[int]string{}
	last := 0
	for _, p := range paged {
		pages[p.N] = p.Text
		last = max(last, p.N)
	}
	cost := func(n int) int { return llm.EstimateTokens(pages[n]) + 12 }
	var chosen []int
	used := 0
	take := func(n int) {
		if _, ok := pages[n]; !ok || slices.Contains(chosen, n) || used+cost(n) > budget {
			return
		}
		chosen = append(chosen, n)
		used += cost(n)
	}
	for d := 0; d <= last; d++ {
		for _, f := range focus {
			take(f - d)
			take(f + d)
		}
	}
	slices.Sort(chosen)
	var b strings.Builder
	for _, n := range chosen {
		fmt.Fprintf(&b, "=== page %d ===\n%s\n=== end of page %d ===\n\n", n, pages[n], n)
	}
	if len(chosen) < len(pages) {
		fmt.Fprintf(&b, "(The other pages of the material are not given here.)\n")
	}
	return b.String(), chosen
}

// pageText is the text of one page of a material's text; of a text without
// pages, its start.
func pageText(text string, page int) string {
	paged := search.Pages(text)
	if paged == nil {
		return text[:min(len(text), 4_000)]
	}
	for _, p := range paged {
		if p.N == page {
			return p.Text
		}
	}
	return ""
}

// chatTurns turns a conversation into the model's messages, newest last, as
// many as fit budget (the newest question always does). Failed answers are
// left out; pictures go in as pictures only to a model that reads them, and
// with onlyLast only those of the newest message.
func chatTurns(conversation []store.ChatMessage, images, onlyLast bool, budget int) []llm.Message {
	var turns []llm.Message
	used := 0
	for i := len(conversation) - 1; i >= 0; i-- {
		m := conversation[i]
		turn, ok := chatTurn(m, images && (!onlyLast || i == len(conversation)-1))
		if !ok {
			continue
		}
		cost := llm.EstimateTokens(turn.Text) + len(turn.Images)*imageTokens
		if len(turns) > 0 && used+cost > budget {
			break
		}
		used += cost
		turns = append(turns, turn)
	}
	slices.Reverse(turns)
	// Turns alternate and start with the student: neighbours of one role are
	// joined, and an answer at the start lost its question to the budget.
	var out []llm.Message
	for _, t := range turns {
		if len(out) == 0 && t.Role == llm.RoleAssistant {
			continue
		}
		if len(out) > 0 && out[len(out)-1].Role == t.Role {
			prev := &out[len(out)-1]
			prev.Text += "\n\n" + t.Text
			prev.Images = append(prev.Images, t.Images...)
			continue
		}
		out = append(out, t)
	}
	return out
}

// chatTask writes a conversation as one task for a local CLI: the turns
// before, then the question to answer.
func chatTask(turns []llm.Message) string {
	var b strings.Builder
	if len(turns) > 1 {
		b.WriteString("The conversation so far, oldest first:\n\n")
		for _, t := range turns[:len(turns)-1] {
			who := "Student"
			if t.Role == llm.RoleAssistant {
				who = "Mentora (you)"
			}
			fmt.Fprintf(&b, "--- %s ---\n%s\n\n", who, t.Text)
		}
	}
	fmt.Fprintf(&b, "The student's question to answer now:\n\n%s\n\nPut the whole answer, as you would write it to the student, in answer.", turns[len(turns)-1].Text)
	return b.String()
}

var sourceNames = map[string]string{"pdf": "the original PDF", "note": "the lecture note", "transcript": "the class transcript",
	"chat": "an earlier message of this conversation", "exam": "a past exam of this course (a question they are practising on)"}

func chatTurn(m store.ChatMessage, images bool) (llm.Message, bool) {
	if m.Role == "assistant" {
		if m.Status == "failed" || m.Text == "" {
			return llm.Message{}, false
		}
		text := m.Text
		if m.Status == "stopped" {
			text += "\n\n[The student stopped this answer here.]"
		}
		return llm.Message{Role: llm.RoleAssistant, Text: text}, true
	}
	var b strings.Builder
	var pictures []llm.Image
	for _, a := range m.Attachments {
		where := sourceNames[a.Source]
		if a.Page > 0 {
			where += fmt.Sprintf(", page %d", a.Page)
		}
		switch {
		case a.Kind == "text":
			fmt.Fprintf(&b, "[Text the student selected in %s:]\n<<<\n%s\n>>>\n\n", where, a.Text)
		case images && len(a.Data) > 0:
			pictures = append(pictures, llm.Image{MediaType: a.MediaType, Data: a.Data})
			fmt.Fprintf(&b, "[The attached picture #%d is a region the student cut out of %s.]\n\n", len(pictures), where)
		default:
			fmt.Fprintf(&b, "[The student attached a picture cut out of %s, which this model cannot see.]\n\n", where)
		}
	}
	b.WriteString(m.Text)
	return llm.Message{Role: llm.RoleUser, Text: strings.TrimSpace(b.String()), Images: pictures}, true
}

var citation = regexp.MustCompile(`\[p\.\s?(\d{1,4})\]`)

// citedPages returns the pages an answer cites, in the order it first cites
// them, keeping only pages that were given to the model.
func citedPages(text string, read []int) []int {
	var out []int
	for _, m := range citation.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[1])
		if slices.Contains(read, n) && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}
