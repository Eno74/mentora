-- Lecture notes (item: 강의 노트 생성 + 원문 PDF ↔ 노트 전환) and the course's
-- note rules they are written with.

-- A course's settings the student writes. note_rules is added to the
-- instructions of every lecture note of the course.
CREATE TABLE IF NOT EXISTS course_settings (
    user_id    INTEGER NOT NULL,
    course_id  INTEGER NOT NULL,
    note_rules TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, course_id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);

-- Lecture notes of a PDF material, page by page. Every generation is a new
-- version; a version is never overwritten. A version is written part by part,
-- in page order: pages 1 to pages_done are in its blocks, and a retry goes on
-- from there. finished_at is set when the last page is written.
CREATE TABLE IF NOT EXISTS lecture_notes (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL,
    material_id   INTEGER NOT NULL,
    version       INTEGER NOT NULL,
    job_id        INTEGER NOT NULL DEFAULT 0, -- the latest job writing it
    pages         INTEGER NOT NULL,
    pages_done    INTEGER NOT NULL DEFAULT 0,
    title         TEXT NOT NULL DEFAULT '',
    provider      TEXT NOT NULL,
    model         TEXT NOT NULL DEFAULT '',
    rules         TEXT NOT NULL DEFAULT '', -- the course's note rules it was started with
    input_tokens  INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0,
    UNIQUE (user_id, id),
    UNIQUE (user_id, material_id, version),
    FOREIGN KEY (user_id, material_id) REFERENCES materials (user_id, id) ON DELETE CASCADE
);

-- One block of a lecture note: one or more paragraphs written from pages
-- page_from to page_to of the original. A page the note leaves out on purpose
-- (a cover page) is a block with the reason in skipped and no markdown.
CREATE TABLE IF NOT EXISTS lecture_note_blocks (
    user_id   INTEGER NOT NULL,
    note_id   INTEGER NOT NULL,
    seq       INTEGER NOT NULL,
    page_from INTEGER NOT NULL,
    page_to   INTEGER NOT NULL,
    markdown  TEXT NOT NULL,
    skipped   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, note_id, seq),
    FOREIGN KEY (user_id, note_id) REFERENCES lecture_notes (user_id, id) ON DELETE CASCADE,
    CHECK (page_from >= 1 AND page_to >= page_from)
);
CREATE INDEX IF NOT EXISTS lecture_note_blocks_by_page ON lecture_note_blocks (user_id, note_id, page_from);
