-- Memory (item: 강의 노트 규칙·자료 밖 출제 여부를 메모리로).
--
-- A memory is one short sentence the student wants the app's models to keep in
-- mind, for every course (course_id NULL) or for one course. kind says what it
-- is about: note_rule (how lecture notes are written), exam (how the exam is
-- made: "자료 밖 내용도 시험에 나옴"), other (any other preference). source is
-- where it came from: the student wrote it (user), or the student accepted a
-- suggestion found in a chat, a transcript or a lecture note job. A memory
-- that is off (enabled 0) is kept but given to no model.
CREATE TABLE IF NOT EXISTS memories (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER, -- NULL: every course
    kind       TEXT NOT NULL CHECK (kind IN ('note_rule', 'exam', 'other')),
    text       TEXT NOT NULL,
    source     TEXT NOT NULL CHECK (source IN ('user', 'chat', 'transcript', 'note')),
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS memories_by_course ON memories (user_id, course_id, id);

-- A memory proposed to the student: what they asked in a chat to keep in mind,
-- what a professor said about the exam in a transcript, what a model noticed
-- in a job that was running anyway. No model is given it: accepting it makes
-- it a memory, declining deletes it. origin says where it was found, for the
-- student to judge it by.
CREATE TABLE IF NOT EXISTS memory_suggestions (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER, -- NULL: every course
    kind       TEXT NOT NULL CHECK (kind IN ('note_rule', 'exam', 'other')),
    text       TEXT NOT NULL,
    source     TEXT NOT NULL CHECK (source IN ('chat', 'transcript', 'note')),
    origin     TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS memory_suggestions_by_course ON memory_suggestions (user_id, course_id, id);

-- The course's note rules (003) and its note on off-material questions (005)
-- become memories of the course, one per line they have, and their table goes.
-- internal/desktop/sync.go does the same to a Drive copy made before this.
WITH RECURSIVE lines (user_id, course_id, kind, line, rest, at) AS (
    SELECT user_id, course_id, kind, '', value || char(10), updated_at FROM (
        SELECT user_id, course_id, 'note_rule' AS kind, note_rules AS value, updated_at FROM course_settings WHERE note_rules != ''
        UNION ALL
        SELECT user_id, course_id, 'exam', off_material, updated_at FROM course_settings WHERE off_material != ''
    )
    UNION ALL
    SELECT user_id, course_id, kind, substr(rest, 1, instr(rest, char(10)) - 1), substr(rest, instr(rest, char(10)) + 1), at
    FROM lines WHERE rest != ''
)
INSERT INTO memories (user_id, course_id, kind, text, source, created_at, updated_at)
SELECT user_id, course_id, kind,
       CASE WHEN substr(trim(line), 1, 2) IN ('- ', '* ', '• ') THEN trim(substr(trim(line), 3)) ELSE trim(line) END,
       'user', at, at
FROM lines WHERE trim(line) NOT IN ('', '-', '*', '•');

DROP TABLE course_settings;

-- A lecture note keeps what it was started with, which a resumed one goes on
-- with: from now on that is the memory as the model reads it.
UPDATE lecture_notes SET rules = '=== memory ===' || char(10) || 'This course:' || char(10) || rules || char(10) || '=== end of memory ==='
WHERE rules != '';
