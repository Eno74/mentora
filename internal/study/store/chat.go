package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"

	"harness/internal/tenant"
)

// How much chat one account may keep.
const (
	MaxChatSessionsPerMaterial = 300
	MaxChatMessages            = 400 // own messages of one session
	// MaxChatDepth bounds how many branches deep a conversation may go; its
	// context is read through that many references.
	MaxChatDepth = 30
	// MaxChatImageBytes caps the pictures attached to the questions of one account.
	MaxChatImageBytes = 200 << 20
)

// ChatSession is one conversation about a material. The sessions of a
// material are one tree.
type ChatSession struct {
	ID         int64
	CourseID   int64
	MaterialID int64
	StartPage  int // the page on screen when it was started; a branch's is that of the session it goes on from
	Title      string
	Named      bool  // the student named it; questions no longer rename it
	ParentID   int64 // the session above it in the tree, 0 at a root
	// BranchMessageID is the answer of another session this one goes on
	// from, 0 for a new conversation. That session may be deleted and kept
	// out of sight; the reference still holds.
	BranchMessageID int64
	Collapsed       bool
	Messages        int // its own messages
	CreatedAt       int64
	UpdatedAt       int64
}

// ChatMessage is one turn of a conversation.
type ChatMessage struct {
	ID           int64
	SessionID    int64
	Role         string // user or assistant
	Text         string
	Page         int       // a question: the page on screen when it was asked
	Status       string    // done, stopped or failed
	Error        string    // a failed answer: the reason code
	ReadPages    []int     // an answer: the pages of the material the model was given
	Cites        []int     // an answer: the pages it cites, every one in ReadPages
	Refs         []ChatRef // an answer: the excerpts of the course's other materials it was given
	RefCites     []ChatRef // an answer: the excerpts it cites, every one in Refs
	Provider     string
	Model        string
	InputTokens  int
	OutputTokens int
	CreatedAt    int64
	Attachments  []ChatAttachment
}

// ChatRef is an excerpt of another material of the course given with a
// question: a page of its text, of its lecture note or of what a transcript
// says on it.
type ChatRef struct {
	MaterialID int64  `json:"material_id"`
	Name       string `json:"name"`   // the material's name when it was given; of a past exam question, "2024 2학기 기말 3번"
	Page       int    `json:"page"`   // 0: a piece of a text file, which has no pages
	Source     string `json:"source"` // material, note or transcript (SearchMaterial, ...), or exam (SearchExam)
	// ExamID and QuestionID are the past exam question an excerpt of source
	// exam is; MaterialID is 0 then.
	ExamID     int64 `json:"exam_id,omitempty"`
	QuestionID int64 `json:"question_id,omitempty"`
}

// ChatAttachment is what a question was asked about.
type ChatAttachment struct {
	ID        int64
	Kind      string // text or image
	Source    string // pdf, note or transcript
	Page      int
	Text      string
	MediaType string
	Data      []byte // only when asked for
	Size      int
}

const chatSessionColumns = `s.id, s.course_id, s.material_id, s.page, s.title, s.named, COALESCE(s.parent_id, 0), COALESCE(s.branch_message_id, 0), s.collapsed,
	(SELECT COUNT(*) FROM chat_messages m WHERE m.user_id = s.user_id AND m.session_id = s.id), s.created_at, s.updated_at`

func scanChatSession(row interface{ Scan(...any) error }) (ChatSession, error) {
	var c ChatSession
	err := row.Scan(&c.ID, &c.CourseID, &c.MaterialID, &c.StartPage, &c.Title, &c.Named, &c.ParentID, &c.BranchMessageID, &c.Collapsed,
		&c.Messages, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatSession{}, ErrNotFound
	}
	return c, err
}

// liveSession reads a session the student has not deleted.
func liveSession(ctx context.Context, db tenant.DB, id int64) (ChatSession, error) {
	return scanChatSession(db.QueryRow(ctx, `SELECT `+chatSessionColumns+` FROM chat_sessions s WHERE s.user_id = ?1 AND s.id = ?2 AND s.deleted_at = 0`, id))
}

// CreateChatSession starts a conversation about the user's material, on
// startPage. ErrNotFound when the material is not the user's, ErrLimit when it
// has as many conversations as allowed.
func (u *UserStore) CreateChatSession(ctx context.Context, materialID int64, startPage int, title string) (ChatSession, error) {
	var out ChatSession
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var courseID int64
		var count int
		err := tx.QueryRow(ctx, `SELECT m.course_id, (SELECT COUNT(*) FROM chat_sessions s WHERE s.user_id = m.user_id AND s.material_id = m.id AND s.deleted_at = 0)
			FROM materials m WHERE m.user_id = ?1 AND m.id = ?2`, materialID).Scan(&courseID, &count)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if count >= MaxChatSessionsPerMaterial {
			return ErrLimit
		}
		t := now()
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO chat_sessions (user_id, course_id, material_id, page, title, created_at, updated_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?6) RETURNING id`, courseID, materialID, startPage, title, t).Scan(&id); err != nil {
			return err
		}
		out, err = liveSession(ctx, tx, id)
		return err
	})
	return out, err
}

// BranchChatSession starts a session that goes on from an answer of the
// user's session: its context is that session's conversation up to the
// answer. It hangs below that session in the tree and has its start page.
// ErrNotFound when the session or the answer is not there, ErrConflict when
// the message is a question or a failed answer, ErrLimit when the material
// has as many conversations as allowed or the branch would be too deep.
func (u *UserStore) BranchChatSession(ctx context.Context, sessionID, messageID int64, title string) (ChatSession, error) {
	var out ChatSession
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		parent, err := liveSession(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		var role, status string
		err = tx.QueryRow(ctx, `SELECT role, status FROM chat_messages WHERE user_id = ?1 AND id = ?2 AND session_id = ?3`, messageID, sessionID).Scan(&role, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if role != "assistant" || status == "failed" {
			return ErrConflict
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM chat_sessions WHERE user_id = ?1 AND material_id = ?2 AND deleted_at = 0`, parent.MaterialID).Scan(&count); err != nil {
			return err
		}
		if count >= MaxChatSessionsPerMaterial {
			return ErrLimit
		}
		depth, err := branchDepth(ctx, tx, parent.BranchMessageID)
		if err != nil {
			return err
		}
		if depth+1 > MaxChatDepth {
			return ErrLimit
		}
		t := now()
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO chat_sessions (user_id, course_id, material_id, page, title, parent_id, branch_message_id, created_at, updated_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?8) RETURNING id`,
			parent.CourseID, parent.MaterialID, parent.StartPage, title, parent.ID, messageID, t).Scan(&id); err != nil {
			return err
		}
		out, err = liveSession(ctx, tx, id)
		return err
	})
	return out, err
}

// branchDepth counts the references from base up to a new conversation.
func branchDepth(ctx context.Context, db tenant.DB, base int64) (int, error) {
	depth := 0
	for base != 0 {
		depth++
		if depth > MaxChatDepth {
			return depth, nil
		}
		next, _, err := branchOrigin(ctx, db, base)
		if err != nil {
			return 0, err
		}
		base = next
	}
	return depth, nil
}

// branchOrigin returns, for a message a branch goes on from, the session it
// is in and that session's own branch reference.
func branchOrigin(ctx context.Context, db tenant.DB, messageID int64) (base, sessionID int64, err error) {
	err = db.QueryRow(ctx, `SELECT COALESCE(s.branch_message_id, 0), s.id FROM chat_messages m
		JOIN chat_sessions s ON s.user_id = m.user_id AND s.id = m.session_id
		WHERE m.user_id = ?1 AND m.id = ?2`, messageID).Scan(&base, &sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		// Deleting keeps every message a branch reads; a missing one is a bug.
		return 0, 0, fmt.Errorf("store: chat message %d that a branch reads is missing", messageID)
	}
	return base, sessionID, err
}

// ChatSession returns one of the user's sessions that is not deleted.
func (u *UserStore) ChatSession(ctx context.Context, id int64) (ChatSession, error) {
	return liveSession(ctx, u.db, id)
}

// ChatSessions lists the user's sessions of a material, whatever page they
// were started on, the one talked in last first: that one opens when the
// material is opened again. Deleted sessions are left out.
func (u *UserStore) ChatSessions(ctx context.Context, materialID int64) ([]ChatSession, error) {
	rows, err := u.db.Query(ctx, `SELECT `+chatSessionColumns+` FROM chat_sessions s
		WHERE s.user_id = ?1 AND s.material_id = ?2 AND s.deleted_at = 0
		ORDER BY s.updated_at DESC, s.id DESC`, materialID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatSession
	for rows.Next() {
		c, err := scanChatSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

const chatMessageColumns = `id, session_id, role, text, page, status, error, read_pages, cites, refs, ref_cites, provider, model, input_tokens, output_tokens, created_at`

// chatMessages returns the messages of a session up to and with upTo, in
// order, with their attachments; data says whether pictures come with their bytes.
func chatMessages(ctx context.Context, db tenant.DB, sessionID, upTo int64, data bool) ([]ChatMessage, error) {
	rows, err := db.Query(ctx, `SELECT `+chatMessageColumns+` FROM chat_messages WHERE user_id = ?1 AND session_id = ?2 AND id <= ?3 ORDER BY id`, sessionID, upTo)
	if err != nil {
		return nil, err
	}
	var out []ChatMessage
	index := map[int64]int{}
	for rows.Next() {
		var m ChatMessage
		var read, cites, refs, refCites string
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Text, &m.Page, &m.Status, &m.Error, &read, &cites, &refs, &refCites, &m.Provider, &m.Model,
			&m.InputTokens, &m.OutputTokens, &m.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal([]byte(read), &m.ReadPages)
		_ = json.Unmarshal([]byte(cites), &m.Cites)
		_ = json.Unmarshal([]byte(refs), &m.Refs)
		_ = json.Unmarshal([]byte(refCites), &m.RefCites)
		index[m.ID] = len(out)
		out = append(out, m)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	rows, err = db.Query(ctx, `SELECT a.id, a.message_id, a.kind, a.source, a.page, a.text, a.media_type, a.size, CASE WHEN ?4 THEN a.data END
		FROM chat_attachments a JOIN chat_messages m ON m.user_id = a.user_id AND m.id = a.message_id
		WHERE a.user_id = ?1 AND m.session_id = ?2 AND m.id <= ?3 ORDER BY a.id`, sessionID, upTo, data)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a ChatAttachment
		var messageID int64
		if err := rows.Scan(&a.ID, &messageID, &a.Kind, &a.Source, &a.Page, &a.Text, &a.MediaType, &a.Size, &a.Data); err != nil {
			return nil, err
		}
		if i, ok := index[messageID]; ok {
			out[i].Attachments = append(out[i].Attachments, a)
		}
	}
	return out, rows.Err()
}

// ChatContext returns the conversation of one of the user's sessions: the
// messages it inherits through its branch reference, oldest first, and its
// own. The inherited part is rebuilt from the references each time: a branch
// reads the session it goes on from up to the answer it names, that session
// reads the one it goes on from, and so on. data says whether attached
// pictures come with their bytes.
func (u *UserStore) ChatContext(ctx context.Context, sessionID int64, data bool) (session ChatSession, inherited, own []ChatMessage, err error) {
	err = u.db.Tx(ctx, func(tx tenant.DB) error {
		session, err = liveSession(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		own, err = chatMessages(ctx, tx, session.ID, math.MaxInt64, data)
		if err != nil {
			return err
		}
		inherited = nil
		base := session.BranchMessageID
		for depth := 0; base != 0; depth++ {
			if depth > MaxChatDepth {
				return fmt.Errorf("store: chat session %d: branch references go deeper than %d", sessionID, MaxChatDepth)
			}
			next, from, err := branchOrigin(ctx, tx, base)
			if err != nil {
				return err
			}
			part, err := chatMessages(ctx, tx, from, base, data)
			if err != nil {
				return err
			}
			inherited = append(part, inherited...)
			base = next
		}
		return nil
	})
	return session, inherited, own, err
}

// ChatAttachmentData returns one of the user's attached pictures.
func (u *UserStore) ChatAttachmentData(ctx context.Context, id int64) (ChatAttachment, error) {
	var a ChatAttachment
	err := u.db.QueryRow(ctx, `SELECT id, kind, source, page, text, media_type, size, data FROM chat_attachments WHERE user_id = ?1 AND id = ?2 AND kind = 'image'`, id).
		Scan(&a.ID, &a.Kind, &a.Source, &a.Page, &a.Text, &a.MediaType, &a.Size, &a.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatAttachment{}, ErrNotFound
	}
	return a, err
}

// AddChatMessage appends a message, with its attachments, to one of the
// user's sessions. A question of a session the student has not named names
// it, if it is the session's first: title is that name. ErrNotFound when the
// session is not there, ErrLimit when it is full, ErrFull when the pictures
// would pass MaxChatImageBytes.
func (u *UserStore) AddChatMessage(ctx context.Context, sessionID int64, m ChatMessage, title string) (ChatMessage, error) {
	var out ChatMessage
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var err error
		out, err = addChatMessage(ctx, tx, sessionID, m, title)
		return err
	})
	return out, err
}

func addChatMessage(ctx context.Context, tx tenant.DB, sessionID int64, m ChatMessage, title string) (ChatMessage, error) {
	var count, questions int
	var named bool
	err := tx.QueryRow(ctx, `SELECT s.named,
		(SELECT COUNT(*) FROM chat_messages m WHERE m.user_id = s.user_id AND m.session_id = s.id),
		(SELECT COUNT(*) FROM chat_messages m WHERE m.user_id = s.user_id AND m.session_id = s.id AND m.role = 'user')
		FROM chat_sessions s WHERE s.user_id = ?1 AND s.id = ?2 AND s.deleted_at = 0`, sessionID).Scan(&named, &count, &questions)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatMessage{}, ErrNotFound
	}
	if err != nil {
		return ChatMessage{}, err
	}
	if count >= MaxChatMessages {
		return ChatMessage{}, ErrLimit
	}
	size := 0
	for _, a := range m.Attachments {
		size += len(a.Data)
	}
	if size > 0 {
		var stored int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(size), 0) FROM chat_attachments WHERE user_id = ?1`).Scan(&stored); err != nil {
			return ChatMessage{}, err
		}
		if stored+int64(size) > MaxChatImageBytes {
			return ChatMessage{}, ErrFull
		}
	}
	read, _ := json.Marshal(nonNil(m.ReadPages))
	cites, _ := json.Marshal(nonNil(m.Cites))
	refs, _ := json.Marshal(nonNilRefs(m.Refs))
	refCites, _ := json.Marshal(nonNilRefs(m.RefCites))
	status := m.Status
	if status == "" {
		status = "done"
	}
	t := now()
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO chat_messages (user_id, session_id, role, text, page, status, error, read_pages, cites, refs, ref_cites, provider, model, input_tokens, output_tokens, created_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16) RETURNING id`,
		sessionID, m.Role, m.Text, m.Page, status, m.Error, string(read), string(cites), string(refs), string(refCites), m.Provider, m.Model, m.InputTokens, m.OutputTokens, t).Scan(&id); err != nil {
		return ChatMessage{}, err
	}
	for _, a := range m.Attachments {
		var data any
		if a.Kind == "image" {
			data = a.Data
		}
		if _, err := tx.Exec(ctx, `INSERT INTO chat_attachments (user_id, message_id, kind, source, page, text, media_type, data, size)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`, id, a.Kind, a.Source, a.Page, a.Text, a.MediaType, data, len(a.Data)); err != nil {
			return ChatMessage{}, err
		}
	}
	rename := m.Role == "user" && !named && questions == 0 && title != ""
	if _, err := tx.Exec(ctx, `UPDATE chat_sessions SET updated_at = ?3, title = CASE WHEN ?4 THEN ?5 ELSE title END WHERE user_id = ?1 AND id = ?2`,
		sessionID, t, rename, title); err != nil {
		return ChatMessage{}, err
	}
	list, err := chatMessages(ctx, tx, sessionID, id, false)
	if err != nil {
		return ChatMessage{}, err
	}
	return list[len(list)-1], nil
}

// ReaskChatSession asks the last question of one of the user's sessions
// again in a new session, leaving the session as it is: the new session's
// context is the conversation before that question. When an answer of the
// session comes before the question, the new session is a branch at the last
// such answer, below the session; when the question is the session's first,
// the new session goes on from where the session does (its branch reference,
// none for a new conversation) and hangs where it does, or below it if it is
// a root, so the versions of a question stay side by side in the tree.
//
// The question is saved in the new session, unanswered, with text in place of
// its own; title names the new session until it is answered. ErrNotFound
// when the session or the question is not there, ErrConflict when the
// question is not the session's last, ErrLimit and ErrFull as for
// BranchChatSession and AddChatMessage.
func (u *UserStore) ReaskChatSession(ctx context.Context, sessionID, questionID int64, text, title string) (ChatSession, error) {
	var out ChatSession
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		session, err := liveSession(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		own, err := chatMessages(ctx, tx, sessionID, math.MaxInt64, true)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(own, func(m ChatMessage) bool { return m.ID == questionID })
		if at < 0 || own[at].Role != "user" {
			return ErrNotFound
		}
		if slices.ContainsFunc(own[at+1:], func(m ChatMessage) bool { return m.Role == "user" }) {
			return ErrConflict
		}
		parent, base := session.ParentID, session.BranchMessageID
		if parent == 0 {
			parent = session.ID
		}
		// A failed answer is no answer: the conversation it closes is not one
		// to go on from.
		for i := at - 1; i >= 0; i-- {
			if own[i].Role == "assistant" && own[i].Status != "failed" {
				parent, base = session.ID, own[i].ID
				break
			}
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM chat_sessions WHERE user_id = ?1 AND material_id = ?2 AND deleted_at = 0`, session.MaterialID).Scan(&count); err != nil {
			return err
		}
		if count >= MaxChatSessionsPerMaterial {
			return ErrLimit
		}
		depth, err := branchDepth(ctx, tx, base)
		if err != nil {
			return err
		}
		if depth > MaxChatDepth {
			return ErrLimit
		}
		var branch any
		if base != 0 {
			branch = base
		}
		t := now()
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO chat_sessions (user_id, course_id, material_id, page, title, parent_id, branch_message_id, created_at, updated_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?8) RETURNING id`,
			session.CourseID, session.MaterialID, session.StartPage, title, parent, branch, t).Scan(&id); err != nil {
			return err
		}
		question := ChatMessage{Role: "user", Text: text, Page: own[at].Page, Attachments: own[at].Attachments}
		if _, err := addChatMessage(ctx, tx, id, question, title); err != nil {
			return err
		}
		out, err = liveSession(ctx, tx, id)
		return err
	})
	return out, err
}

func nonNil(pages []int) []int {
	if pages == nil {
		return []int{}
	}
	return pages
}

func nonNilRefs(refs []ChatRef) []ChatRef {
	if refs == nil {
		return []ChatRef{}
	}
	return refs
}

// DropFailedAnswer deletes the last message of one of the user's sessions if
// it is a failed answer, so the question can be answered again. Nothing to
// drop is not an error.
func (u *UserStore) DropFailedAnswer(ctx context.Context, sessionID int64) error {
	_, err := u.db.Exec(ctx, `DELETE FROM chat_messages WHERE user_id = ?1 AND role = 'assistant' AND status = 'failed'
		AND id = (SELECT MAX(id) FROM chat_messages WHERE user_id = ?1 AND session_id = ?2)`, sessionID)
	return err
}

// RenameChatSession names one of the user's sessions.
func (u *UserStore) RenameChatSession(ctx context.Context, id int64, title string) error {
	return u.updateSession(ctx, `UPDATE chat_sessions SET title = ?3, named = 1 WHERE user_id = ?1 AND id = ?2 AND deleted_at = 0`, id, title)
}

// TitleChatSession gives one of the user's sessions a title made from its
// conversation, unless the student has named it: a name the student gave is
// never overwritten, even one given while the title was being made. It
// reports whether the title was set; it does not count as the student naming
// the session.
func (u *UserStore) TitleChatSession(ctx context.Context, id int64, title string) (bool, error) {
	res, err := u.db.Exec(ctx, `UPDATE chat_sessions SET title = ?3 WHERE user_id = ?1 AND id = ?2 AND deleted_at = 0 AND named = 0`, id, title)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CollapseChatSession folds or unfolds the branches below one of the user's
// sessions in the tree.
func (u *UserStore) CollapseChatSession(ctx context.Context, id int64, collapsed bool) error {
	return u.updateSession(ctx, `UPDATE chat_sessions SET collapsed = ?3 WHERE user_id = ?1 AND id = ?2 AND deleted_at = 0`, id, collapsed)
}

func (u *UserStore) updateSession(ctx context.Context, query string, id int64, value any) error {
	res, err := u.db.Exec(ctx, query, id, value)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteChatSession deletes one of the user's sessions. Its branches stay:
// they move up to the deleted session's parent (to the top for a root). A
// branch's context still reads the deleted session up to the answer it goes
// on from, so while any branch does, the session is kept out of sight with
// the messages up to the last one a branch reads; the rest go. A session kept
// that way is deleted for good when the last branch reading it is.
func (u *UserStore) DeleteChatSession(ctx context.Context, id int64) error {
	return u.db.Tx(ctx, func(tx tenant.DB) error {
		session, err := liveSession(ctx, tx, id)
		if err != nil {
			return err
		}
		var parent any
		if session.ParentID != 0 {
			parent = session.ParentID
		}
		if _, err := tx.Exec(ctx, `UPDATE chat_sessions SET parent_id = ?3 WHERE user_id = ?1 AND parent_id = ?2`, id, parent); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE chat_sessions SET deleted_at = ?3, parent_id = NULL WHERE user_id = ?1 AND id = ?2`, id, now()); err != nil {
			return err
		}
		// Prune the deleted session, then each deleted one up the chain of
		// references that may have been kept only for it.
		for next := id; next != 0; {
			if next, err = pruneSession(ctx, tx, next); err != nil {
				return err
			}
		}
		return nil
	})
}

// pruneSession trims a deleted session to what branches still read, or
// deletes it when none does. It returns the deleted session the removed one
// went on from, which may now be read by nobody, or 0.
func pruneSession(ctx context.Context, tx tenant.DB, id int64) (int64, error) {
	var deletedAt, base int64
	err := tx.QueryRow(ctx, `SELECT deleted_at, COALESCE(branch_message_id, 0) FROM chat_sessions WHERE user_id = ?1 AND id = ?2`, id).Scan(&deletedAt, &base)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil || deletedAt == 0 {
		return 0, err
	}
	var last sql.NullInt64
	if err := tx.QueryRow(ctx, `SELECT MAX(s.branch_message_id) FROM chat_sessions s
		JOIN chat_messages m ON m.user_id = s.user_id AND m.id = s.branch_message_id
		WHERE s.user_id = ?1 AND m.session_id = ?2`, id).Scan(&last); err != nil {
		return 0, err
	}
	if last.Valid {
		_, err := tx.Exec(ctx, `DELETE FROM chat_messages WHERE user_id = ?1 AND session_id = ?2 AND id > ?3`, id, last.Int64)
		return 0, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM chat_sessions WHERE user_id = ?1 AND id = ?2`, id); err != nil {
		return 0, err
	}
	if base == 0 {
		return 0, nil
	}
	_, from, err := branchOrigin(ctx, tx, base)
	return from, err
}
