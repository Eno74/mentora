-- Undoes migrations/032_memory_auto.sql. Not applied by the server: run it by
-- hand on a stopped server's database, after a backup, when going back to a
-- build before it:
--
--   sqlite3 data/study.db < internal/study/store/rollback/032_memory_auto.sql
--
-- A build before it knows three kinds of memory (note_rule, exam, other) and
-- four sources (user, chat, transcript, note). Every memory stays: what the AI
-- kept about the student (profile, style, habit, concept, mistake) becomes
-- "other", a concept with its name and level in front ("포인터: confused —
-- ..."), and what it took from past exam answers counts as from a chat.
-- Whether a memory was locked, its evidence, the AI's log and whether it
-- keeps the memory by itself go. The suggestions table comes back empty.
-- Starting a build with 032 again applies it again: every memory is then
-- locked.
BEGIN;
CREATE TABLE memories_old (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER,
    kind       TEXT NOT NULL CHECK (kind IN ('note_rule', 'exam', 'other')),
    text       TEXT NOT NULL,
    source     TEXT NOT NULL CHECK (source IN ('user', 'chat', 'transcript', 'note')),
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
INSERT INTO memories_old (id, user_id, course_id, kind, text, source, enabled, created_at, updated_at)
SELECT id, user_id, course_id,
       CASE WHEN kind IN ('note_rule', 'exam', 'other') THEN kind ELSE 'other' END,
       CASE WHEN concept = '' THEN text
            WHEN level = '' THEN concept || ': ' || text
            ELSE concept || ': ' || level || ' — ' || text END,
       CASE WHEN source = 'exam' THEN 'chat' ELSE source END,
       enabled, created_at, updated_at
FROM memories;
DROP TABLE memories;
ALTER TABLE memories_old RENAME TO memories;
CREATE INDEX memories_by_course ON memories (user_id, course_id, id);

CREATE TABLE memory_suggestions (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER,
    kind       TEXT NOT NULL CHECK (kind IN ('note_rule', 'exam', 'other')),
    text       TEXT NOT NULL,
    source     TEXT NOT NULL CHECK (source IN ('chat', 'transcript', 'note')),
    origin     TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
CREATE INDEX memory_suggestions_by_course ON memory_suggestions (user_id, course_id, id);

DROP TABLE memory_state;
DROP TABLE memory_log;
DELETE FROM schema_migrations WHERE name = '032_memory_auto.sql';
COMMIT;
