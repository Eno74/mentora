-- Past exams of a course ("기출문제", item 116): what the student uploads of
-- earlier years' exams, the questions a model takes out of them, and the
-- student's answers to those questions.
--
-- past_exams is one set: an exam of a year and semester, of a kind. origin
-- says how it came: 'upload' (files), 'paste' (text typed or pasted in) or
-- 'generated' (questions a model wrote from the course; nothing makes those
-- yet, but they are kept and solved the same way). credit is where the
-- student says it is from ("에타", "직접 정리"), shown beside it. job_id is the
-- job that last read its questions (0: none yet).
CREATE TABLE IF NOT EXISTS past_exams (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER NOT NULL,
    name       TEXT NOT NULL,
    year       INTEGER NOT NULL DEFAULT 0,  -- 0: not said
    term       TEXT NOT NULL DEFAULT '' CHECK (term IN ('', '1', 'summer', '2', 'winter')),
    kind       TEXT NOT NULL DEFAULT 'other' CHECK (kind IN ('midterm', 'final', 'quiz', 'other')),
    origin     TEXT NOT NULL DEFAULT 'upload' CHECK (origin IN ('upload', 'paste', 'generated')),
    credit     TEXT NOT NULL DEFAULT '',
    job_id     INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS past_exams_by_course ON past_exams (user_id, course_id, id);

-- The sources of a set, in order: one document (a PDF, or an HWP document or
-- presentation with its PDF when it could be converted), one text (a text or
-- Markdown file, or what was pasted), or pictures of its pages, one a page.
-- file is the stored file the page shows ('' for a text, which is kept in
-- text only); source_file the original of a converted document. text is what
-- a model reads of a document: its text with "--- page N ---" markers, or
-- the text itself; '' for a picture and for a PDF of scanned pages.
CREATE TABLE IF NOT EXISTS past_exam_files (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER NOT NULL,
    exam_id     INTEGER NOT NULL,
    position    INTEGER NOT NULL,
    name        TEXT NOT NULL,
    kind        TEXT NOT NULL CHECK (kind IN ('pdf', 'image', 'text')),
    media_type  TEXT NOT NULL DEFAULT '',   -- of a picture
    file        TEXT NOT NULL DEFAULT '',
    size        INTEGER NOT NULL,           -- bytes of file, or of the text
    source_file TEXT NOT NULL DEFAULT '',
    source_size INTEGER NOT NULL DEFAULT 0,
    pages       INTEGER NOT NULL DEFAULT 0, -- 0 for a text
    text        TEXT NOT NULL DEFAULT '',
    sha256      TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, exam_id) REFERENCES past_exams (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS past_exam_files_by_exam ON past_exam_files (user_id, exam_id, position);
CREATE UNIQUE INDEX IF NOT EXISTS past_exam_files_file ON past_exam_files (file) WHERE file != '';

-- One question of a set. body is the question as Markdown (its passage, code
-- and tables); choices a JSON list of the choices of a multiple-choice one.
-- answer and explanation are the source's own, or the student's; '' when the
-- source gives none. est_answer is a model answer a model wrote from the
-- course's materials when there was none ("추정"), kept so it is written once.
-- Where the question is in the source: regions, a JSON list of
-- {page, x, y, w, h} (fractions of the page) for a paged source, and
-- line_from to line_to (1-based, inclusive; 0: none) for a text.
CREATE TABLE IF NOT EXISTS past_questions (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER NOT NULL,
    exam_id     INTEGER NOT NULL,
    position    INTEGER NOT NULL,
    number      TEXT NOT NULL DEFAULT '',
    kind        TEXT NOT NULL CHECK (kind IN ('choice', 'ox', 'short', 'blank', 'essay', 'code_output', 'code')),
    topic       TEXT NOT NULL DEFAULT '',
    points      REAL NOT NULL DEFAULT 0,
    body        TEXT NOT NULL,
    choices     TEXT NOT NULL DEFAULT '[]',
    answer      TEXT NOT NULL DEFAULT '',
    explanation TEXT NOT NULL DEFAULT '',
    est_answer  TEXT NOT NULL DEFAULT '',
    regions     TEXT NOT NULL DEFAULT '[]',
    line_from   INTEGER NOT NULL DEFAULT 0,
    line_to     INTEGER NOT NULL DEFAULT 0,
    edited      INTEGER NOT NULL DEFAULT 0, -- the student changed it
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, exam_id) REFERENCES past_exams (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS past_questions_by_exam ON past_questions (user_id, exam_id, position);

-- One sitting: the questions of a set ('set'), of several sets mixed ('mix')
-- or those answered wrong before ('wrong'), in the order they are asked
-- (questions, a JSON list of question ids). exam_id is the set of a 'set'
-- sitting, else 0.
CREATE TABLE IF NOT EXISTS past_runs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER NOT NULL,
    mode       TEXT NOT NULL CHECK (mode IN ('set', 'mix', 'wrong')),
    exam_id    INTEGER NOT NULL DEFAULT 0,
    title      TEXT NOT NULL,
    questions  TEXT NOT NULL DEFAULT '[]',
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS past_runs_by_course ON past_runs (user_id, course_id, id);

-- An answer the student gave to a question in a sitting, and how it was
-- marked: by comparing it with the answer ('exact'), by a model ('model') or
-- by the student ('self'). estimated says it was marked against a model
-- answer a model wrote, not the source's. refs are the pages of the course's
-- materials the marking was given, a JSON list as chat_messages.refs.
CREATE TABLE IF NOT EXISTS past_attempts (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL,
    run_id        INTEGER NOT NULL,
    question_id   INTEGER NOT NULL,
    answer        TEXT NOT NULL,
    result        TEXT NOT NULL CHECK (result IN ('correct', 'partial', 'wrong')),
    score         INTEGER NOT NULL CHECK (score BETWEEN 0 AND 100),
    graded_by     TEXT NOT NULL CHECK (graded_by IN ('exact', 'model', 'self')),
    estimated     INTEGER NOT NULL DEFAULT 0,
    feedback      TEXT NOT NULL DEFAULT '',
    model_answer  TEXT NOT NULL DEFAULT '',
    refs          TEXT NOT NULL DEFAULT '[]',
    provider      TEXT NOT NULL DEFAULT '',
    model         TEXT NOT NULL DEFAULT '',
    input_tokens  INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, run_id) REFERENCES past_runs (user_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, question_id) REFERENCES past_questions (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS past_attempts_by_question ON past_attempts (user_id, question_id, id);
CREATE INDEX IF NOT EXISTS past_attempts_by_run ON past_attempts (user_id, run_id, id);

-- "AI 튜터에 묻기": a question to the AI tutor can quote a past exam question
-- (source 'exam', text, page 0), the way it quotes the conversation.
--
-- SQLite cannot change a CHECK: chat_attachments is made again with 'exam'
-- allowed, as 025_chat_quote.sql did for 'chat'. No table refers to it.
CREATE TABLE chat_attachments_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    message_id INTEGER NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('text', 'image')),
    source     TEXT NOT NULL CHECK (source IN ('pdf', 'note', 'transcript', 'chat', 'exam')),
    page       INTEGER NOT NULL DEFAULT 0,
    text       TEXT NOT NULL DEFAULT '',
    media_type TEXT NOT NULL DEFAULT '',
    data       BLOB,
    size       INTEGER NOT NULL DEFAULT 0, -- bytes of data
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, message_id) REFERENCES chat_messages (user_id, id) ON DELETE CASCADE
);
INSERT INTO chat_attachments_new SELECT id, user_id, message_id, kind, source, page, text, media_type, data, size FROM chat_attachments;
DROP TABLE chat_attachments;
ALTER TABLE chat_attachments_new RENAME TO chat_attachments;
CREATE INDEX IF NOT EXISTS chat_attachments_by_message ON chat_attachments (user_id, message_id);
