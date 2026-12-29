-- Undoes migrations/027_past_exams.sql. Not applied by the server: run it by
-- hand on a stopped server's database, after a backup, when going back to a
-- build before it (docs/features.md "기출문제"):
--
--   sqlite3 data/study.db < internal/study/store/rollback/027_past_exams.sql
--
-- It deletes the past exams with their questions and the answers given to
-- them; the backup is the only copy of those afterwards. The stored files of
-- the past exams stay in data/materials as files no row names: list them
-- before running this, and remove them after:
--
--   sqlite3 data/study.db "SELECT file FROM past_exam_files WHERE file != '' UNION SELECT source_file FROM past_exam_files WHERE source_file != ''"
--
-- A question to the AI tutor that quoted a past exam question keeps its
-- quote, as a quote of the conversation: a build before 027 knows no other.
-- Starting a build with 027 again applies it again, on empty tables.
BEGIN;
DROP TABLE IF EXISTS past_attempts;
DROP TABLE IF EXISTS past_runs;
DROP TABLE IF EXISTS past_questions;
DROP TABLE IF EXISTS past_exam_files;
DROP TABLE IF EXISTS past_exams;

CREATE TABLE chat_attachments_old (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    message_id INTEGER NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('text', 'image')),
    source     TEXT NOT NULL CHECK (source IN ('pdf', 'note', 'transcript', 'chat')),
    page       INTEGER NOT NULL DEFAULT 0,
    text       TEXT NOT NULL DEFAULT '',
    media_type TEXT NOT NULL DEFAULT '',
    data       BLOB,
    size       INTEGER NOT NULL DEFAULT 0, -- bytes of data
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, message_id) REFERENCES chat_messages (user_id, id) ON DELETE CASCADE
);
INSERT INTO chat_attachments_old
    SELECT id, user_id, message_id, kind, CASE source WHEN 'exam' THEN 'chat' ELSE source END, page, text, media_type, data, size FROM chat_attachments;
DROP TABLE chat_attachments;
ALTER TABLE chat_attachments_old RENAME TO chat_attachments;
CREATE INDEX IF NOT EXISTS chat_attachments_by_message ON chat_attachments (user_id, message_id);

DELETE FROM schema_migrations WHERE name = '027_past_exams.sql';
COMMIT;
