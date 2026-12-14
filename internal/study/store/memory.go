package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"harness/internal/tenant"
)

// How much memory one account may keep.
const (
	MaxMemories = 300
	// MaxMemoryRefs is how many pieces of evidence one memory keeps, the
	// newest.
	MaxMemoryRefs = 5
	// maxMemoryLog is how many changes of the AI one account keeps.
	maxMemoryLog = 300
)

// Memory is one thing the models are given about the student, for every
// course (CourseID 0) or for one (see migrations/032_memory_auto.sql).
type Memory struct {
	ID        int64
	CourseID  int64 // 0: every course
	Kind      string
	Concept   string // concept and mistake: what it is about
	Level     string // concept: known, confused or unknown
	Text      string
	Evidence  []MemoryRef
	Source    string // user, chat, exam, transcript or note
	Locked    bool   // the AI may not change or delete it
	Enabled   bool
	CreatedAt int64
	UpdatedAt int64
}

// MemoryRef is what showed a memory: a conversation with the tutor (chat: ID
// is the session, Material and Page where it was started) or an answer to a
// past exam question (exam: ID is the question, Exam its set).
type MemoryRef struct {
	Kind     string `json:"kind"`
	ID       int64  `json:"id"`
	Material int64  `json:"material,omitempty"`
	Page     int    `json:"page,omitempty"`
	Exam     int64  `json:"exam,omitempty"`
	Label    string `json:"label"`
	At       int64  `json:"at"`
}

// MemoryChange is one change the AI made to the memory, as logged.
type MemoryChange struct {
	ID          int64
	CourseID    int64
	MemoryID    int64
	Action      string // add, update or delete
	Kind        string
	Concept     string
	Level       string
	Text        string // after the change; of a deletion, what was deleted
	Before      string // what it said until then, for an update
	BeforeLevel string // the level it gave until then, for an update of a concept
	Source      string // chat, exam, transcript or note
	SessionID   int64  // the conversation it came from, or 0
	MessageID   int64  // the message of that conversation it is shown under, or 0
	CreatedAt   int64
}

// MemoryOp is a change the AI asks for. Add keeps Memory (its CourseID is the
// scope); Update changes memory ID to Memory's kind, concept, level and text
// and adds its evidence; Delete removes memory ID. From is where it came
// from, for the log.
type MemoryOp struct {
	Op     string // add, update or delete
	ID     int64
	Memory Memory
	From   MemoryFrom
}

// MemoryFrom says where a change of the AI came from.
type MemoryFrom struct {
	Source    string
	SessionID int64
	MessageID int64
}

// MemoryState is how the AI keeps an account's memory.
type MemoryState struct {
	Auto        bool  // the AI keeps it by itself
	ChatSeen    int64 // the last chat message it reviewed
	AttemptSeen int64 // the last past exam answer it reviewed
	AppealSeen  int64 // the last appeal of a marking it reviewed
}

// courseRef is a course ID as stored: NULL for every course.
func courseRef(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

const memoryColumns = `id, COALESCE(course_id, 0), kind, concept, level, text, evidence, source, locked, enabled, created_at, updated_at`

func scanMemory(row interface{ Scan(...any) error }) (Memory, error) {
	var m Memory
	var evidence string
	err := row.Scan(&m.ID, &m.CourseID, &m.Kind, &m.Concept, &m.Level, &m.Text, &evidence, &m.Source, &m.Locked, &m.Enabled, &m.CreatedAt, &m.UpdatedAt)
	if err == nil {
		_ = json.Unmarshal([]byte(evidence), &m.Evidence)
	}
	return m, err
}

func refsJSON(refs []MemoryRef) string {
	if len(refs) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(refs)
	return string(b)
}

func queryMemories(ctx context.Context, db tenant.DB, query string, args ...any) ([]Memory, error) {
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Memory
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// checkCourse returns ErrNotFound unless courseID is 0 or one of the user's
// courses.
func checkCourse(ctx context.Context, db tenant.DB, courseID int64) error {
	if courseID == 0 {
		return nil
	}
	var ok bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM courses WHERE user_id = ?1 AND id = ?2)`, courseID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// Memories lists the memories for every course (courseID 0) or those of one
// of the user's courses, oldest first.
func (u *UserStore) Memories(ctx context.Context, courseID int64) ([]Memory, error) {
	if err := checkCourse(ctx, u.db, courseID); err != nil {
		return nil, err
	}
	return queryMemories(ctx, u.db, `SELECT `+memoryColumns+` FROM memories WHERE user_id = ?1 AND course_id IS ?2 ORDER BY id`, courseRef(courseID))
}

// ActiveMemories lists the memories that are on and hold for a course: the
// course's own first, then those for every course; oldest first in each.
// courseID 0 gives only those for every course.
func (u *UserStore) ActiveMemories(ctx context.Context, courseID int64) ([]Memory, error) {
	return queryMemories(ctx, u.db, `SELECT `+memoryColumns+` FROM memories
		WHERE user_id = ?1 AND enabled = 1 AND (course_id IS NULL OR course_id = ?2)
		ORDER BY course_id IS NULL, id`, courseID)
}

// ScopeMemories lists every memory that holds for a course, on or off, as
// ActiveMemories orders them: what the AI that keeps them reads.
func (u *UserStore) ScopeMemories(ctx context.Context, courseID int64) ([]Memory, error) {
	return queryMemories(ctx, u.db, `SELECT `+memoryColumns+` FROM memories
		WHERE user_id = ?1 AND (course_id IS NULL OR course_id = ?2)
		ORDER BY course_id IS NULL, id`, courseID)
}

// AddMemory keeps a new memory. ErrNotFound when its course is not the
// user's, ErrLimit when the user has MaxMemories.
func (u *UserStore) AddMemory(ctx context.Context, m Memory) (Memory, error) {
	var out Memory
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		var err error
		out, err = insertMemory(ctx, tx, m)
		return err
	})
	return out, err
}

func insertMemory(ctx context.Context, tx tenant.DB, m Memory) (Memory, error) {
	if err := checkCourse(ctx, tx, m.CourseID); err != nil {
		return Memory{}, err
	}
	at := now()
	out, err := scanMemory(tx.QueryRow(ctx, `INSERT INTO memories (user_id, course_id, kind, concept, level, text, evidence, source, locked, enabled, created_at, updated_at)
		SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?11 WHERE (SELECT COUNT(*) FROM memories WHERE user_id = ?1) < ?12
		RETURNING `+memoryColumns, courseRef(m.CourseID), m.Kind, m.Concept, m.Level, m.Text, refsJSON(m.Evidence), m.Source, m.Locked, m.Enabled, at, MaxMemories))
	if errors.Is(err, sql.ErrNoRows) {
		return Memory{}, ErrLimit
	}
	return out, err
}

// UpdateMemory changes what the student may change of a memory of theirs:
// its course, kind, concept, level, text, whether it is on and whether it is
// locked. Its source, evidence and creation stay.
func (u *UserStore) UpdateMemory(ctx context.Context, id int64, m Memory) (Memory, error) {
	var out Memory
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		if err := checkCourse(ctx, tx, m.CourseID); err != nil {
			return err
		}
		var err error
		out, err = scanMemory(tx.QueryRow(ctx, `UPDATE memories SET course_id = ?3, kind = ?4, concept = ?5, level = ?6, text = ?7, enabled = ?8, locked = ?9, updated_at = ?10
			WHERE user_id = ?1 AND id = ?2 RETURNING `+memoryColumns, id, courseRef(m.CourseID), m.Kind, m.Concept, m.Level, m.Text, m.Enabled, m.Locked, now()))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return out, err
}

// DeleteMemory removes a memory of the user.
func (u *UserStore) DeleteMemory(ctx context.Context, id int64) error {
	res, err := u.db.Exec(ctx, `DELETE FROM memories WHERE user_id = ?1 AND id = ?2`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MemoryState returns how the AI keeps the user's memory.
func (u *UserStore) MemoryState(ctx context.Context) (MemoryState, error) {
	st := MemoryState{Auto: true}
	err := u.db.QueryRow(ctx, `SELECT auto, chat_seen, attempt_seen, appeal_seen FROM memory_state WHERE user_id = ?1`).Scan(&st.Auto, &st.ChatSeen, &st.AttemptSeen, &st.AppealSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	return st, err
}

// SetMemoryAuto turns the AI's keeping of the memory on or off. Turned on, it
// starts from what is said and answered from then on.
func (u *UserStore) SetMemoryAuto(ctx context.Context, on bool) error {
	_, err := u.db.Exec(ctx, `INSERT INTO memory_state (user_id, auto, chat_seen, attempt_seen, appeal_seen, updated_at)
		VALUES (?1, ?2, (SELECT COALESCE(MAX(id), 0) FROM chat_messages WHERE user_id = ?1), (SELECT COALESCE(MAX(id), 0) FROM past_attempts WHERE user_id = ?1),
			(SELECT COALESCE(MAX(id), 0) FROM past_appeals WHERE user_id = ?1), ?3)
		ON CONFLICT (user_id) DO UPDATE SET auto = excluded.auto, updated_at = excluded.updated_at,
			chat_seen = CASE WHEN excluded.auto AND NOT memory_state.auto THEN excluded.chat_seen ELSE memory_state.chat_seen END,
			attempt_seen = CASE WHEN excluded.auto AND NOT memory_state.auto THEN excluded.attempt_seen ELSE memory_state.attempt_seen END,
			appeal_seen = CASE WHEN excluded.auto AND NOT memory_state.auto THEN excluded.appeal_seen ELSE memory_state.appeal_seen END
		WHERE user_id = ?1`, on, now())
	return err
}

// MemoryRead notes that the AI reviewed the user's chat messages up to chat,
// past exam answers up to attempt and appeals of their marking up to appeal.
// It never goes back.
func (u *UserStore) MemoryRead(ctx context.Context, chat, attempt, appeal int64) error {
	_, err := u.db.Exec(ctx, `INSERT INTO memory_state (user_id, chat_seen, attempt_seen, appeal_seen, updated_at) VALUES (?1, ?2, ?3, ?4, ?5)
		ON CONFLICT (user_id) DO UPDATE SET chat_seen = MAX(memory_state.chat_seen, excluded.chat_seen),
			attempt_seen = MAX(memory_state.attempt_seen, excluded.attempt_seen),
			appeal_seen = MAX(memory_state.appeal_seen, excluded.appeal_seen), updated_at = excluded.updated_at
		WHERE user_id = ?1`, chat, attempt, appeal, now())
	return err
}

// MemoryChat is a chat message after the last one the AI reviewed, with the
// conversation it is in.
type MemoryChat struct {
	ChatMessage
	CourseID     int64
	MaterialID   int64
	MaterialName string
	StartPage    int
	Title        string
	Quotes       []string // text the student selected and asked with
}

// MemoryChats lists up to limit of the user's chat messages after the
// message after, oldest first.
func (u *UserStore) MemoryChats(ctx context.Context, after int64, limit int) ([]MemoryChat, error) {
	rows, err := u.db.Query(ctx, `SELECT m.id, m.session_id, m.role, m.text, m.page, m.status, m.provider, m.model, m.created_at,
			s.course_id, s.material_id, s.page, s.title, mat.name,
			COALESCE((SELECT json_group_array(a.text) FROM chat_attachments a WHERE a.user_id = ?1 AND a.message_id = m.id AND a.kind = 'text'), '[]')
		FROM chat_messages m
		JOIN chat_sessions s ON s.user_id = m.user_id AND s.id = m.session_id
		JOIN materials mat ON mat.user_id = m.user_id AND mat.id = s.material_id
		WHERE m.user_id = ?1 AND m.id > ?2 ORDER BY m.id LIMIT ?3`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryChat
	for rows.Next() {
		var c MemoryChat
		var quotes string
		if err := rows.Scan(&c.ID, &c.SessionID, &c.Role, &c.Text, &c.Page, &c.Status, &c.Provider, &c.Model, &c.CreatedAt,
			&c.CourseID, &c.MaterialID, &c.StartPage, &c.Title, &c.MaterialName, &quotes); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(quotes), &c.Quotes)
		out = append(out, c)
	}
	return out, rows.Err()
}

// MemoryAttempts lists up to limit of the user's past exam answers after
// the answer after, oldest first.
func (u *UserStore) MemoryAttempts(ctx context.Context, after int64, limit int) ([]PastAttempt, error) {
	rows, err := u.db.Query(ctx, `SELECT `+pastAttemptColumns+` FROM past_attempts WHERE user_id = ?1 AND id > ?2 ORDER BY id LIMIT ?3`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PastAttempt
	for rows.Next() {
		a, err := scanPastAttempt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// MemoryDue is a user with something for the AI keeping the memory to read:
// chat messages of a conversation that ended (Chat), past exam answers or
// accepted appeals of their marking no more are being added to (Exam).
type MemoryDue struct {
	UserID     int64
	Chat, Exam bool
}

// DueMemories lists the users whose memory the AI keeps and who have
// something it has not read, all of which is over: chat messages, the last of
// them before chatQuiet, or past exam answers and accepted appeals of their
// marking, the last of either before examQuiet. Times are Unix milliseconds.
func (s *Store) DueMemories(ctx context.Context, chatQuiet, examQuiet int64) ([]MemoryDue, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, chat, exam FROM (
			SELECT u.id,
				EXISTS (SELECT 1 FROM chat_messages c WHERE c.user_id = u.id AND c.id > COALESCE(st.chat_seen, 0) AND c.role = 'assistant')
					AND (SELECT MAX(created_at) FROM chat_messages c WHERE c.user_id = u.id) < ?1 AS chat,
				(EXISTS (SELECT 1 FROM past_attempts a WHERE a.user_id = u.id AND a.id > COALESCE(st.attempt_seen, 0))
					OR EXISTS (SELECT 1 FROM past_appeals p WHERE p.user_id = u.id AND p.id > COALESCE(st.appeal_seen, 0) AND p.outcome = 'accepted'))
					AND MAX(COALESCE((SELECT MAX(created_at) FROM past_attempts a WHERE a.user_id = u.id), 0),
						COALESCE((SELECT MAX(created_at) FROM past_appeals p WHERE p.user_id = u.id), 0)) < ?2 AS exam
			FROM users u LEFT JOIN memory_state st ON st.user_id = u.id
			WHERE COALESCE(st.auto, 1) = 1)
		WHERE chat OR exam ORDER BY id`, chatQuiet, examQuiet)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryDue
	for rows.Next() {
		var d MemoryDue
		if err := rows.Scan(&d.UserID, &d.Chat, &d.Exam); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ApplyMemory makes the AI's changes to the memories that hold for course
// (its own and those for every course), as one step, and logs them. A change
// the AI may not make is passed over: to a locked memory, to a memory of
// another course or of no one, or one that changes nothing. An addition that
// names a concept (or the text) of a memory there already is changes that
// memory instead, unless it is locked. Additions past MaxMemories are passed
// over too.
func (u *UserStore) ApplyMemory(ctx context.Context, course int64, ops []MemoryOp) ([]MemoryChange, error) {
	var out []MemoryChange
	err := u.db.Tx(ctx, func(tx tenant.DB) error {
		out = nil
		if err := checkCourse(ctx, tx, course); err != nil {
			return err
		}
		list, err := queryMemories(ctx, tx, `SELECT `+memoryColumns+` FROM memories WHERE user_id = ?1 AND (course_id IS NULL OR course_id = ?2) ORDER BY id`, course)
		if err != nil {
			return err
		}
		for _, op := range ops {
			at := -1
			if op.Op == "add" {
				if op.Memory.CourseID != 0 && op.Memory.CourseID != course {
					continue
				}
				if at = slices.IndexFunc(list, func(x Memory) bool { return sameMemory(x, op.Memory) }); at >= 0 {
					op.Op = "update"
				}
			} else if at = slices.IndexFunc(list, func(x Memory) bool { return x.ID == op.ID }); at < 0 {
				continue
			}
			if at >= 0 && list[at].Locked {
				continue
			}
			change := MemoryChange{Action: op.Op, Source: op.From.Source, SessionID: op.From.SessionID, MessageID: op.From.MessageID, CreatedAt: now()}
			switch op.Op {
			case "add":
				added, err := insertMemory(ctx, tx, op.Memory)
				if errors.Is(err, ErrLimit) {
					continue
				}
				if err != nil {
					return err
				}
				list = append(list, added)
				change.CourseID, change.MemoryID, change.Kind, change.Concept, change.Level, change.Text = added.CourseID, added.ID, added.Kind, added.Concept, added.Level, added.Text
			case "update":
				m := &list[at]
				next := *m
				next.Kind, next.Concept, next.Level, next.Text = op.Memory.Kind, op.Memory.Concept, op.Memory.Level, op.Memory.Text
				if strings.EqualFold(strings.TrimSpace(next.Concept), strings.TrimSpace(m.Concept)) {
					next.Concept = m.Concept // the concept keeps the name it has
				}
				next.Evidence = mergeRefs(m.Evidence, op.Memory.Evidence)
				if next.Kind == m.Kind && next.Concept == m.Concept && next.Level == m.Level && next.Text == m.Text {
					// Only more evidence: kept, not logged.
					if len(next.Evidence) != len(m.Evidence) || refsJSON(next.Evidence) != refsJSON(m.Evidence) {
						if _, err := tx.Exec(ctx, `UPDATE memories SET evidence = ?3 WHERE user_id = ?1 AND id = ?2`, m.ID, refsJSON(next.Evidence)); err != nil {
							return err
						}
						m.Evidence = next.Evidence
					}
					continue
				}
				if _, err := tx.Exec(ctx, `UPDATE memories SET kind = ?3, concept = ?4, level = ?5, text = ?6, evidence = ?7, updated_at = ?8 WHERE user_id = ?1 AND id = ?2`,
					m.ID, next.Kind, next.Concept, next.Level, next.Text, refsJSON(next.Evidence), change.CreatedAt); err != nil {
					return err
				}
				change.Before, change.BeforeLevel = m.Text, m.Level
				*m = next
				change.CourseID, change.MemoryID, change.Kind, change.Concept, change.Level, change.Text = m.CourseID, m.ID, m.Kind, m.Concept, m.Level, m.Text
			case "delete":
				m := list[at]
				if _, err := tx.Exec(ctx, `DELETE FROM memories WHERE user_id = ?1 AND id = ?2`, m.ID); err != nil {
					return err
				}
				change.CourseID, change.MemoryID, change.Kind, change.Concept, change.Level, change.Text = m.CourseID, m.ID, m.Kind, m.Concept, m.Level, m.Text
				list = slices.Delete(list, at, at+1)
			default:
				continue
			}
			logged, err := logMemory(ctx, tx, change)
			if err != nil {
				return err
			}
			out = append(out, logged)
		}
		if len(out) > 0 {
			_, err = tx.Exec(ctx, `DELETE FROM memory_log WHERE user_id = ?1 AND id <= (SELECT id FROM memory_log WHERE user_id = ?1 ORDER BY id DESC LIMIT 1 OFFSET ?2)`, maxMemoryLog)
		}
		return err
	})
	return out, err
}

// sameMemory reports whether an addition is a memory there is already: the
// same kind and concept, of a concept or a mistake, or the same words.
func sameMemory(have, add Memory) bool {
	if have.CourseID != add.CourseID {
		return false
	}
	if add.Concept != "" && (add.Kind == "concept" || add.Kind == "mistake") {
		return have.Kind == add.Kind && strings.EqualFold(strings.TrimSpace(have.Concept), strings.TrimSpace(add.Concept))
	}
	return have.Text == add.Text
}

// mergeRefs adds the refs of more to have that are not in it, keeping the
// newest MaxMemoryRefs.
func mergeRefs(have, more []MemoryRef) []MemoryRef {
	out := slices.Clone(have)
	for _, r := range more {
		if !slices.ContainsFunc(out, func(x MemoryRef) bool { return x.Kind == r.Kind && x.ID == r.ID }) {
			out = append(out, r)
		}
	}
	if len(out) > MaxMemoryRefs {
		out = out[len(out)-MaxMemoryRefs:]
	}
	return out
}

const memoryLogColumns = `id, COALESCE(course_id, 0), memory_id, action, kind, concept, level, text, before, before_level, source, session_id, message_id, created_at`

func scanMemoryChange(row interface{ Scan(...any) error }) (MemoryChange, error) {
	var c MemoryChange
	err := row.Scan(&c.ID, &c.CourseID, &c.MemoryID, &c.Action, &c.Kind, &c.Concept, &c.Level, &c.Text, &c.Before, &c.BeforeLevel, &c.Source, &c.SessionID, &c.MessageID, &c.CreatedAt)
	return c, err
}

func logMemory(ctx context.Context, tx tenant.DB, c MemoryChange) (MemoryChange, error) {
	return scanMemoryChange(tx.QueryRow(ctx, `INSERT INTO memory_log (user_id, course_id, memory_id, action, kind, concept, level, text, before, before_level, source, session_id, message_id, created_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14) RETURNING `+memoryLogColumns,
		courseRef(c.CourseID), c.MemoryID, c.Action, c.Kind, c.Concept, c.Level, c.Text, c.Before, c.BeforeLevel, c.Source, c.SessionID, c.MessageID, c.CreatedAt))
}

func queryMemoryLog(ctx context.Context, db tenant.DB, query string, args ...any) ([]MemoryChange, error) {
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryChange
	for rows.Next() {
		c, err := scanMemoryChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// MemoryLog lists the AI's latest changes to the memories for every course
// (courseID 0) or to those of one of the user's courses, newest first, up to
// limit.
func (u *UserStore) MemoryLog(ctx context.Context, courseID int64, limit int) ([]MemoryChange, error) {
	if err := checkCourse(ctx, u.db, courseID); err != nil {
		return nil, err
	}
	return queryMemoryLog(ctx, u.db, `SELECT `+memoryLogColumns+` FROM memory_log WHERE user_id = ?1 AND course_id IS ?2 ORDER BY id DESC LIMIT ?3`, courseRef(courseID), limit)
}

// SessionMemoryLog lists the AI's changes that came from one of the user's
// conversations, oldest first.
func (u *UserStore) SessionMemoryLog(ctx context.Context, sessionID int64) ([]MemoryChange, error) {
	if _, err := u.ChatSession(ctx, sessionID); err != nil {
		return nil, err
	}
	return queryMemoryLog(ctx, u.db, `SELECT `+memoryLogColumns+` FROM memory_log WHERE user_id = ?1 AND session_id = ?2 ORDER BY id`, sessionID)
}
