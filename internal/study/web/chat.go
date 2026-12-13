package web

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"harness/internal/study"
	"harness/internal/study/store"
)

// The AI chat beside a lecture. A question is answered in the response to the
// request that asks it, streamed as JSON lines (application/x-ndjson):
//
//	{"type":"question","message":{...}}   the question as saved
//	{"type":"suggestion","suggestion":{...}} a memory proposed from the question (the student asked to keep something in mind)
//	{"type":"text","text":"..."}          a piece of the answer, as it is written
//	{"type":"answer","message":{...}}     the answer as saved: done, stopped or failed
//	{"type":"title","session":{...}}      the session, titled after its first answer (see study.TitleChat)
//	{"type":"error","code":"..."}         the stream broke off; nothing more follows
//
// A question that cannot be asked is refused with an ordinary JSON error
// before the stream starts. The answer is complete at its "answer" event and
// another question may be asked then; a title may follow a first answer a
// moment later, on the same stream.

func (s *Server) chatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/materials/{id}/chats", s.authed(s.listChats))
	mux.HandleFunc("POST /api/materials/{id}/chats", s.authed(s.createChat))
	mux.HandleFunc("GET /api/chats/{id}", s.authed(s.getChat))
	mux.HandleFunc("PATCH /api/chats/{id}", s.authed(s.updateChat))
	mux.HandleFunc("DELETE /api/chats/{id}", s.authed(s.deleteChat))
	mux.HandleFunc("POST /api/chats/{id}/messages", s.authed(s.askChat))
	mux.HandleFunc("POST /api/chats/{id}/retry", s.authed(s.retryChat))
	mux.HandleFunc("POST /api/chats/{id}/stop", s.authed(s.stopChat))
	mux.HandleFunc("POST /api/chats/{id}/branch", s.authed(s.branchChat))
	mux.HandleFunc("POST /api/chats/{id}/reask", s.authed(s.reaskChat))
	mux.HandleFunc("GET /api/chat-attachments/{id}", s.authed(s.chatAttachment))
	mux.HandleFunc("GET /api/chats/{id}/memory", s.authed(s.chatMemory))
}

type chatSessionView struct {
	ID              int64  `json:"id"`
	CourseID        int64  `json:"course_id"`
	MaterialID      int64  `json:"material_id"`
	StartPage       int    `json:"start_page"` // the page it was started on
	Title           string `json:"title"`
	Named           bool   `json:"named"`
	ParentID        int64  `json:"parent_id"`         // 0 at a root of the tree
	BranchMessageID int64  `json:"branch_message_id"` // 0 for a new conversation
	Collapsed       bool   `json:"collapsed"`
	Messages        int    `json:"messages"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

func viewChatSession(c store.ChatSession) chatSessionView {
	return chatSessionView{c.ID, c.CourseID, c.MaterialID, c.StartPage, c.Title, c.Named, c.ParentID, c.BranchMessageID, c.Collapsed, c.Messages, c.CreatedAt, c.UpdatedAt}
}

type chatAttachmentView struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Source    string `json:"source"`
	Page      int    `json:"page"`
	Text      string `json:"text,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

type chatMessageView struct {
	ID          int64                `json:"id"`
	SessionID   int64                `json:"session_id"`
	Role        string               `json:"role"`
	Text        string               `json:"text"`
	Page        int                  `json:"page"`
	Status      string               `json:"status"`
	Error       string               `json:"error,omitempty"`
	ReadPages   []int                `json:"read_pages"`
	Cites       []int                `json:"cites"`
	Refs        []chatRefView        `json:"refs"`      // excerpts of the course's other materials the model was given
	RefCites    []chatRefView        `json:"ref_cites"` // those the answer cites
	Model       string               `json:"model,omitempty"`
	CreatedAt   int64                `json:"created_at"`
	Attachments []chatAttachmentView `json:"attachments"`
}

func viewChatMessage(m store.ChatMessage) chatMessageView {
	v := chatMessageView{ID: m.ID, SessionID: m.SessionID, Role: m.Role, Text: m.Text, Page: m.Page, Status: m.Status, Error: m.Error,
		ReadPages: nonNilPages(m.ReadPages), Cites: nonNilPages(m.Cites), Refs: viewChatRefs(m.Refs), RefCites: viewChatRefs(m.RefCites),
		Model: m.Model, CreatedAt: m.CreatedAt, Attachments: []chatAttachmentView{}}
	for _, a := range m.Attachments {
		v.Attachments = append(v.Attachments, chatAttachmentView{a.ID, a.Kind, a.Source, a.Page, a.Text, a.MediaType})
	}
	return v
}

func viewChatMessages(list []store.ChatMessage) []chatMessageView {
	out := make([]chatMessageView, len(list))
	for i, m := range list {
		out[i] = viewChatMessage(m)
	}
	return out
}

func nonNilPages(p []int) []int {
	if p == nil {
		return []int{}
	}
	return p
}

// chatRefView is an excerpt of another material of the course: a citation
// of it opens the material on that page.
type chatRefView struct {
	MaterialID int64  `json:"material_id"`
	Name       string `json:"name"`
	Page       int    `json:"page"`   // 0: a part of a text file, which has no pages
	Source     string `json:"source"` // material (its text), note or transcript; exam: a past exam question
	// ExamID and QuestionID are the past exam question of an excerpt of
	// source exam: its chip opens that question in the exam's tab.
	ExamID     int64 `json:"exam_id,omitempty"`
	QuestionID int64 `json:"question_id,omitempty"`
}

func viewChatRefs(list []store.ChatRef) []chatRefView {
	out := make([]chatRefView, len(list))
	for i, r := range list {
		out[i] = chatRefView{r.MaterialID, r.Name, r.Page, r.Source, r.ExamID, r.QuestionID}
	}
	return out
}

// listChats lists the sessions of a material, its session tree, the one
// talked in last first.
func (s *Server) listChats(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if _, _, err := a.us.MaterialFile(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	} else if err != nil {
		fail(w, "read material", err)
		return
	}
	list, err := a.us.ChatSessions(r.Context(), id)
	if err != nil {
		fail(w, "list chats", err)
		return
	}
	out := make([]chatSessionView, len(list))
	for i, c := range list {
		out[i] = viewChatSession(c)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createChat(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Page int `json:"page"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.svc.NewChat(r.Context(), a.us, id, in.Page)
	if err != nil {
		fail(w, "create chat", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewChatSession(c))
}

// getChat returns a session with its conversation: the messages it inherits
// from the session it branched from, and its own.
func (s *Server) getChat(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	c, inherited, own, err := a.us.ChatContext(r.Context(), id, false)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read chat", err)
		return
	}
	memory, err := a.us.SessionMemoryLog(r.Context(), id)
	if err != nil {
		fail(w, "read chat memory", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Session   chatSessionView   `json:"session"`
		Inherited []chatMessageView `json:"inherited"`
		Messages  []chatMessageView `json:"messages"`
		// Memory is what the AI changed of the memory from this conversation.
		Memory []memoryChangeView `json:"memory"`
	}{viewChatSession(c), viewChatMessages(inherited), viewChatMessages(own), viewMemoryChanges(memory)})
}

func (s *Server) updateChat(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Title     *string `json:"title"`
		Collapsed *bool   `json:"collapsed"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Title != nil {
		if err := s.svc.RenameChat(r.Context(), a.us, id, *in.Title); err != nil {
			fail(w, "rename chat", err)
			return
		}
	}
	if in.Collapsed != nil {
		if err := a.us.CollapseChatSession(r.Context(), id, *in.Collapsed); errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "No such item.")
			return
		} else if err != nil {
			fail(w, "fold chat", err)
			return
		}
	}
	c, err := a.us.ChatSession(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read chat", err)
		return
	}
	writeJSON(w, http.StatusOK, viewChatSession(c))
}

func (s *Server) deleteChat(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.DeleteChat(r.Context(), a.us, id); err != nil {
		fail(w, "delete chat", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) branchChat(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		MessageID int64 `json:"message_id"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.svc.BranchChat(r.Context(), a.us, id, in.MessageID)
	if err != nil {
		fail(w, "branch chat", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewChatSession(c))
}

// reaskChat asks the last question of a session again in a new session, as
// it was or rewritten (text), keeping the session as it is. The new session
// comes back with the question unanswered; its retry answers it.
func (s *Server) reaskChat(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		MessageID int64   `json:"message_id"`
		Text      *string `json:"text"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.svc.ReaskChat(r.Context(), a.us, id, in.MessageID, in.Text)
	if err != nil {
		fail(w, "reask chat", err)
		return
	}
	writeJSON(w, http.StatusCreated, viewChatSession(c))
}

func (s *Server) stopChat(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.svc.StopAnswer(r.Context(), a.us, id); err != nil {
		fail(w, "stop chat", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// maxChatBody fits a question with its largest attachments, base64-encoded.
const maxChatBody = study.MaxChatAttachments*(study.MaxChatImageBytes/3*4+8) + 64<<10

func (s *Server) askChat(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if ok, wait := s.chatLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return
	}
	var in struct {
		Text        string `json:"text"`
		Provider    string `json:"provider"`
		Page        int    `json:"page"`
		Attachments []struct {
			Kind      string `json:"kind"`
			Source    string `json:"source"`
			Page      int    `json:"page"`
			Text      string `json:"text"`
			MediaType string `json:"media_type"`
			Data      []byte `json:"data"` // base64
		} `json:"attachments"`
		// Course: "과목 전체 참고", on unless false.
		Course *bool `json:"course"`
	}
	if !readJSONUpTo(w, r, &in, maxChatBody) {
		return
	}
	ask := study.ChatAsk{Text: in.Text, Provider: in.Provider, Page: in.Page, Course: in.Course == nil || *in.Course}
	for _, at := range in.Attachments {
		ask.Attachments = append(ask.Attachments, study.ChatAttachmentInput{Kind: at.Kind, Source: at.Source, Page: at.Page, Text: at.Text, MediaType: at.MediaType, Data: at.Data})
	}
	s.streamAnswer(w, r, a, func(out study.ChatStream) (store.ChatMessage, error) {
		return s.svc.Ask(r.Context(), a.us, id, ask, out)
	})
}

func (s *Server) retryChat(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if ok, wait := s.chatLimit.allow(strconv.FormatInt(a.user.ID, 10)); !ok {
		tooMany(w, wait)
		return
	}
	var in struct {
		Provider string `json:"provider"`
		Page     int    `json:"page"`
		Course   *bool  `json:"course"` // as in askChat
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.streamAnswer(w, r, a, func(out study.ChatStream) (store.ChatMessage, error) {
		return s.svc.Reanswer(r.Context(), a.us, id, in.Provider, in.Page, in.Course == nil || *in.Course, out)
	})
}

type chatEvent struct {
	Type    string             `json:"type"`
	Message *chatMessageView   `json:"message,omitempty"`
	Memory  []memoryChangeView `json:"memory,omitempty"`
	Session *chatSessionView   `json:"session,omitempty"`
	Text    string             `json:"text,omitempty"`
	Code    string             `json:"code,omitempty"`
}

// streamAnswer runs one answer and streams it, then the session's title if
// the answer was its first. The stream starts with the first event; a refusal
// before that is an ordinary error response.
func (s *Server) streamAnswer(w http.ResponseWriter, r *http.Request, a account, run func(study.ChatStream) (store.ChatMessage, error)) {
	rc := http.NewResponseController(w)
	// An answer may take longer than the server's write timeout allows a response.
	_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Minute))
	started := false
	enc := json.NewEncoder(w)
	send := func(e chatEvent) {
		if !started {
			started = true
			h := w.Header()
			h.Set("Content-Type", "application/x-ndjson")
			h.Set("Cache-Control", "no-store")
			h.Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
		}
		_ = enc.Encode(e)
		_ = rc.Flush()
	}
	answer, err := run(study.ChatStream{
		Question: func(q store.ChatMessage) {
			v := viewChatMessage(q)
			send(chatEvent{Type: "question", Message: &v})
		},
		Text: func(t string) { send(chatEvent{Type: "text", Text: t}) },
		Memory: func(changes []store.MemoryChange) {
			send(chatEvent{Type: "memory", Memory: viewMemoryChanges(changes)})
		},
	})
	if err != nil {
		if !started {
			fail(w, "chat", err)
			return
		}
		code := "internal"
		var p *study.Problem
		if errors.As(err, &p) {
			code = p.Code
		} else {
			log.Printf("web: chat: %v", err)
		}
		send(chatEvent{Type: "error", Code: code})
		return
	}
	v := viewChatMessage(answer)
	send(chatEvent{Type: "answer", Message: &v})
	if titled, ok := s.svc.TitleChat(r.Context(), a.us, answer); ok && r.Context().Err() == nil {
		sv := viewChatSession(titled)
		send(chatEvent{Type: "title", Session: &sv})
	}
}

// chatAttachment sends a picture attached to a question, for the page to show.
func (s *Server) chatAttachment(w http.ResponseWriter, r *http.Request, a account) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	at, err := a.us.ChatAttachmentData(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such item.")
		return
	}
	if err != nil {
		fail(w, "read attachment", err)
		return
	}
	h := w.Header()
	// The type was checked against the bytes when the picture was stored.
	h.Set("Content-Type", at.MediaType)
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("Content-Length", strconv.Itoa(len(at.Data)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(at.Data)
}
