-- Class transcripts (item 85: 수업 녹취 → 쪽마다 교수님 말씀).

-- What the student knows about whether the exam asks what the slides do not
-- have ("자료 밖 내용 출제 여부"), in their own words. Courses differ.
ALTER TABLE course_settings ADD COLUMN off_material TEXT NOT NULL DEFAULT '';

-- A transcript of one class, paired with the lecture PDF it was about. Only
-- its paragraphs are kept, after the roll call was taken out and names were
-- masked; the uploaded file itself is not stored. finished_at is set once no
-- paragraph is left for a model to place.
CREATE TABLE IF NOT EXISTS transcripts (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL,
    material_id   INTEGER NOT NULL,
    name          TEXT NOT NULL,
    format        TEXT NOT NULL CHECK (format IN ('srt', 'vtt', 'txt')),
    roll_calls    INTEGER NOT NULL DEFAULT 0, -- roll-call stretches taken out
    names         INTEGER NOT NULL DEFAULT 0, -- distinct names in them
    masked        INTEGER NOT NULL DEFAULT 0, -- names masked elsewhere
    job_id        INTEGER NOT NULL DEFAULT 0, -- the latest job placing paragraphs; 0 before the first
    provider      TEXT NOT NULL DEFAULT '',
    model         TEXT NOT NULL DEFAULT '',
    input_tokens  INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, material_id) REFERENCES materials (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS transcripts_by_material ON transcripts (user_id, material_id, id);

-- A paragraph of a transcript and the page of the material it was said at.
-- decided says how: by its text, by its place between paragraphs of one page,
-- by a model, or pending (a guess; page_from to page_to are the pages a model
-- chooses from). kind: explain (what the page says), extra (not in the
-- material), exam (about the exam). Times are milliseconds, -1 without.
CREATE TABLE IF NOT EXISTS transcript_paragraphs (
    user_id       INTEGER NOT NULL,
    transcript_id INTEGER NOT NULL,
    seq           INTEGER NOT NULL,
    start_ms      INTEGER NOT NULL,
    end_ms        INTEGER NOT NULL,
    text          TEXT NOT NULL,
    page          INTEGER NOT NULL,
    kind          TEXT NOT NULL CHECK (kind IN ('explain', 'extra', 'exam')),
    decided       TEXT NOT NULL CHECK (decided IN ('text', 'order', 'model', 'pending')),
    page_from     INTEGER NOT NULL,
    page_to       INTEGER NOT NULL,
    PRIMARY KEY (user_id, transcript_id, seq),
    FOREIGN KEY (user_id, transcript_id) REFERENCES transcripts (user_id, id) ON DELETE CASCADE,
    CHECK (page >= 1 AND page_from >= 1 AND page_to >= page_from)
);
-- What a course's exam mentions and off-material remarks are read by.
CREATE INDEX IF NOT EXISTS transcript_paragraphs_by_kind ON transcript_paragraphs (user_id, kind, transcript_id);
