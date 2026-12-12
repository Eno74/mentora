-- HWP and HWPX documents are read (item 107: 한글 파일 읽기). A waiting
-- upload of one has the format 'hwp'; a material made of one is kept as its
-- text (kind 'text') with pages, like a PDF's.

-- SQLite cannot change a CHECK: inbox_items is made again with 'hwp' allowed.
-- No table refers to it.
CREATE TABLE inbox_items_new (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id          INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    format           TEXT NOT NULL CHECK (format IN ('pdf', 'hwp', 'text', 'srt', 'vtt', 'image')),
    file             TEXT NOT NULL UNIQUE, -- random name of the original under the data directory
    size             INTEGER NOT NULL,
    sha256           TEXT NOT NULL,        -- of the original, to skip a file uploaded twice
    pages            INTEGER NOT NULL DEFAULT 0,
    text_pages       INTEGER NOT NULL DEFAULT 0,
    chars            INTEGER NOT NULL DEFAULT 0,
    tokens           INTEGER NOT NULL DEFAULT 0,
    text             TEXT NOT NULL DEFAULT '', -- extracted text of a PDF, HWP or text file
    excerpt          TEXT NOT NULL DEFAULT '', -- the first pages (of a transcript with names masked): what sorting reads
    media_type       TEXT NOT NULL DEFAULT '', -- of a picture
    modified         TEXT NOT NULL DEFAULT '', -- the file's time on the student's computer, 'YYYY-MM-DDTHH:MM'
    set_kind         TEXT CHECK (set_kind IN ('material', 'transcript', 'syllabus', 'timetable')),
    set_course_id    INTEGER,
    set_week         INTEGER CHECK (set_week BETWEEN 0 AND 30), -- 0: no week
    set_material_ids TEXT,                 -- JSON list of material IDs (015_transcript_week)
    model_course_id  INTEGER NOT NULL DEFAULT 0,
    model_week       INTEGER NOT NULL DEFAULT 0,
    model_reason     TEXT NOT NULL DEFAULT '',
    model_confidence REAL NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL,
    UNIQUE (user_id, id)
);
INSERT INTO inbox_items_new SELECT id, user_id, name, format, file, size, sha256, pages, text_pages, chars, tokens, text, excerpt,
    media_type, modified, set_kind, set_course_id, set_week, set_material_ids, model_course_id, model_week, model_reason,
    model_confidence, created_at FROM inbox_items;
DROP TABLE inbox_items;
ALTER TABLE inbox_items_new RENAME TO inbox_items;
CREATE INDEX IF NOT EXISTS inbox_items_by_hash ON inbox_items (user_id, sha256);

-- LMS files that stayed links because Mentora did not read their type: an
-- .hwp or .hwpx by its title, or a zip or OLE file by its content. The next
-- sync takes them again; one that is still not readable (a Word file) goes
-- back to being a link.
UPDATE lms_items SET status = 'new', reason = '', sha256 = ''
WHERE kind = 'file' AND status = 'link'
    AND ((reason = 'unsupported' AND (lower(title) LIKE '%.hwp' OR lower(title) LIKE '%.hwpx'))
        OR reason IN ('unsupported_type', 'office_file'));
