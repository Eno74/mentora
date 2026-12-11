-- AI chat beside a lecture (item: AI 대화 패널 + 세션 나무).
--
-- A session is one conversation, kept with the course, the material and the
-- page it was started on. A branch is a session that goes on from an answer
-- of another one: branch_message_id names that answer, and the branch's
-- context is the conversation up to it, read through the reference every
-- time and never copied. parent_id is where the session hangs in the tree;
-- deleting a session moves its branches up to its own parent, so parent_id
-- can change. branch_message_id never changes.
--
-- parent_id and branch_message_id have no foreign keys: the code keeps them,
-- and a branch must outlive the deletion of the session it goes on from.
CREATE TABLE IF NOT EXISTS chat_sessions (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id           INTEGER NOT NULL,
    course_id         INTEGER NOT NULL,
    material_id       INTEGER NOT NULL,
    page              INTEGER NOT NULL CHECK (page >= 1),
    title             TEXT NOT NULL,
    named             INTEGER NOT NULL DEFAULT 0, -- 1 once the student named it
    parent_id         INTEGER,                    -- the session above it in the tree, NULL at a root
    branch_message_id INTEGER,                    -- the answer it goes on from, NULL for a new conversation
    collapsed         INTEGER NOT NULL DEFAULT 0, -- its branches are folded in the tree
    -- Set when the student deleted it while a branch still reads its
    -- messages: it is kept out of sight, with only the messages up to the last
    -- one a branch reads.
    deleted_at        INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, material_id) REFERENCES materials (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS chat_sessions_by_page ON chat_sessions (user_id, material_id, page, updated_at);
CREATE INDEX IF NOT EXISTS chat_sessions_by_branch ON chat_sessions (user_id, branch_message_id);

-- One turn of a conversation. An answer that was stopped or failed keeps the
-- text written until then.
CREATE TABLE IF NOT EXISTS chat_messages (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL,
    session_id    INTEGER NOT NULL,
    role          TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
    text          TEXT NOT NULL,
    page          INTEGER NOT NULL DEFAULT 0, -- a question: the page on screen when it was asked
    status        TEXT NOT NULL DEFAULT 'done' CHECK (status IN ('done', 'stopped', 'failed')),
    error         TEXT NOT NULL DEFAULT '', -- a failed answer: the reason code
    read_pages    TEXT NOT NULL DEFAULT '[]', -- JSON: the pages of the material the model was given
    cites         TEXT NOT NULL DEFAULT '[]', -- JSON: the pages the answer cites, all of them in read_pages
    provider      TEXT NOT NULL DEFAULT '',
    model         TEXT NOT NULL DEFAULT '',
    input_tokens  INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, session_id) REFERENCES chat_sessions (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS chat_messages_by_session ON chat_messages (user_id, session_id, id);

-- What a question was asked about: text selected in the original, the note
-- or a transcript, or a region of the original cut out as a picture.
CREATE TABLE IF NOT EXISTS chat_attachments (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    message_id INTEGER NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('text', 'image')),
    source     TEXT NOT NULL CHECK (source IN ('pdf', 'note', 'transcript')),
    page       INTEGER NOT NULL DEFAULT 0,
    text       TEXT NOT NULL DEFAULT '',
    media_type TEXT NOT NULL DEFAULT '',
    data       BLOB,
    size       INTEGER NOT NULL DEFAULT 0, -- bytes of data
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, message_id) REFERENCES chat_messages (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS chat_attachments_by_message ON chat_attachments (user_id, message_id);
