-- Files dropped in all at once (item: 여러 파일 끌어놓기 + 과목·주차 정리).
--
-- An upload first waits here, in no course, until the student confirms where
-- it goes: what it is (kind), the course, the week, and for a transcript the
-- lecture PDF it goes with. What the student chose is in the set_ columns
-- (NULL: not chosen); a model's suggestion, asked only for what the rules
-- could not tell, is in the model_ columns. The rules' own guess is not
-- stored: it is worked out again from the current course information each
-- time the list is read. course and material IDs have no foreign keys: the
-- course or material may be deleted while the file waits, and the file then
-- simply has no choice.
CREATE TABLE IF NOT EXISTS inbox_items (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id          INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    format           TEXT NOT NULL CHECK (format IN ('pdf', 'text', 'srt', 'vtt', 'image')),
    file             TEXT NOT NULL UNIQUE, -- random name of the original under the data directory
    size             INTEGER NOT NULL,
    sha256           TEXT NOT NULL,        -- of the original, to skip a file uploaded twice
    pages            INTEGER NOT NULL DEFAULT 0,
    text_pages       INTEGER NOT NULL DEFAULT 0,
    chars            INTEGER NOT NULL DEFAULT 0,
    tokens           INTEGER NOT NULL DEFAULT 0,
    text             TEXT NOT NULL DEFAULT '', -- extracted text of a PDF or text file
    excerpt          TEXT NOT NULL DEFAULT '', -- the first pages (of a transcript with names masked): what sorting reads
    media_type       TEXT NOT NULL DEFAULT '', -- of a picture
    modified         TEXT NOT NULL DEFAULT '', -- the file's time on the student's computer, 'YYYY-MM-DDTHH:MM'
    set_kind         TEXT CHECK (set_kind IN ('material', 'transcript', 'syllabus', 'timetable')),
    set_course_id    INTEGER,
    set_week         INTEGER CHECK (set_week BETWEEN 0 AND 30), -- 0: no week
    set_material_id  INTEGER,
    model_course_id  INTEGER NOT NULL DEFAULT 0,
    model_week       INTEGER NOT NULL DEFAULT 0,
    model_reason     TEXT NOT NULL DEFAULT '',
    model_confidence REAL NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL,
    UNIQUE (user_id, id)
);
CREATE INDEX IF NOT EXISTS inbox_items_by_hash ON inbox_items (user_id, sha256);

-- The same file uploaded again is skipped.
ALTER TABLE materials ADD COLUMN sha256 TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS materials_by_hash ON materials (user_id, sha256);
ALTER TABLE transcripts ADD COLUMN sha256 TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS transcripts_by_hash ON transcripts (user_id, sha256);
