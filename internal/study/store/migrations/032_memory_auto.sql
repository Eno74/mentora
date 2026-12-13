-- Memory the AI keeps by itself (item 120).
--
-- A memory is no longer only what the student wrote or accepted: after a
-- conversation with the tutor ends and after past exam answers are marked, a
-- small model adds, changes and deletes memories on its own, and a request in
-- a chat ("기억해", "잊어") is done at once. What it keeps:
--   every course (course_id NULL): profile (major, year), style (how the
--   student likes explanations), habit (how and when they study);
--   one course: concept (how well a concept is understood: level known,
--   confused or unknown, with the conversations and questions that showed
--   it), mistake (what they keep getting wrong), exam (how the professor sets
--   the exam);
--   either: note_rule (how lecture notes are written), other.
-- source is where it came from: the student wrote it (user), or the AI took it
-- from a conversation (chat), from marked past exam answers (exam), from a
-- transcript or a lecture note job. evidence is JSON: what showed it
-- (store.MemoryRef). A locked memory is never changed or deleted by the AI.
--
-- SQLite cannot change a CHECK constraint: the table is built again. Every
-- memory there is now was written or accepted by the student: they are
-- locked. Suggestions waiting for the student's yes go; the AI decides now.
CREATE TABLE memories_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER, -- NULL: every course
    kind       TEXT NOT NULL CHECK (kind IN ('profile', 'style', 'habit', 'concept', 'mistake', 'exam', 'note_rule', 'other')),
    concept    TEXT NOT NULL DEFAULT '', -- concept and mistake: what it is about
    level      TEXT NOT NULL DEFAULT '' CHECK (level IN ('', 'known', 'confused', 'unknown')),
    text       TEXT NOT NULL,
    evidence   TEXT NOT NULL DEFAULT '[]',
    source     TEXT NOT NULL CHECK (source IN ('user', 'chat', 'exam', 'transcript', 'note')),
    locked     INTEGER NOT NULL DEFAULT 0,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
INSERT INTO memories_new (id, user_id, course_id, kind, text, source, locked, enabled, created_at, updated_at)
SELECT id, user_id, course_id, kind, text, source, 1, enabled, created_at, updated_at FROM memories;
DROP TABLE memories;
ALTER TABLE memories_new RENAME TO memories;
CREATE INDEX IF NOT EXISTS memories_by_course ON memories (user_id, course_id, id);

DROP TABLE memory_suggestions;

-- Per account: whether the AI keeps the memory by itself, and how far it has
-- read: the last chat message and past exam answer it reviewed. A user
-- without a row has it on and has read nothing.
CREATE TABLE IF NOT EXISTS memory_state (
    user_id      INTEGER PRIMARY KEY,
    auto         INTEGER NOT NULL DEFAULT 1,
    chat_seen    INTEGER NOT NULL DEFAULT 0,
    attempt_seen INTEGER NOT NULL DEFAULT 0,
    updated_at   INTEGER NOT NULL DEFAULT 0
);
-- What was said and answered before this is not read again.
INSERT INTO memory_state (user_id, chat_seen, attempt_seen, updated_at)
SELECT id,
       (SELECT COALESCE(MAX(id), 0) FROM chat_messages WHERE user_id = users.id),
       (SELECT COALESCE(MAX(id), 0) FROM past_attempts WHERE user_id = users.id),
       0
FROM users;

-- What the AI changed, newest last, for the memory page and for the mark in
-- the conversation it came from. text is the memory after the change (of a
-- deletion: what was deleted), before and before_level what it said and the
-- level it gave until then. session_id
-- and message_id name the conversation and the message the change is shown
-- under (0 when it came from elsewhere).
CREATE TABLE IF NOT EXISTS memory_log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER, -- NULL: every course
    memory_id  INTEGER NOT NULL,
    action     TEXT NOT NULL CHECK (action IN ('add', 'update', 'delete')),
    kind       TEXT NOT NULL,
    concept    TEXT NOT NULL DEFAULT '',
    level      TEXT NOT NULL DEFAULT '',
    text       TEXT NOT NULL,
    before     TEXT NOT NULL DEFAULT '',
    before_level TEXT NOT NULL DEFAULT '',
    source     TEXT NOT NULL,
    session_id INTEGER NOT NULL DEFAULT 0,
    message_id INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS memory_log_by_session ON memory_log (user_id, session_id, id);
