-- Where the student last read each material (아이템 94 후속: 보던 곳 이어보기):
-- the PDF page and how far down it, the paragraph of the note (block -1: none
-- yet), and the view (the original, the note, or both side by side). One row
-- per material, written again as the student reads, so a lecture opens where
-- it was left on any device, and the course home's "이어서 공부하기" opens the
-- course's newest one.
CREATE TABLE IF NOT EXISTS reading_places (
    user_id     INTEGER NOT NULL,
    material_id INTEGER NOT NULL,
    course_id   INTEGER NOT NULL,
    page        INTEGER NOT NULL,
    within      REAL NOT NULL DEFAULT 0, -- 0 to 1: how far down the page the top of the screen is
    block       INTEGER NOT NULL DEFAULT -1,
    paragraph   INTEGER NOT NULL DEFAULT 0,
    view        TEXT NOT NULL CHECK (view IN ('pdf', 'note', 'split')),
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (user_id, material_id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, material_id) REFERENCES materials (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS reading_places_by_course ON reading_places (user_id, course_id, updated_at);
