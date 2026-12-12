-- Checks on the course's home (아이템 94 후속): a material the student has
-- studied, an exam or assignment that is over. A row is a check; taking the
-- check off deletes it. A check goes with its material or event.
CREATE TABLE IF NOT EXISTS study_marks (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER NOT NULL,
    course_id   INTEGER NOT NULL,
    material_id INTEGER,
    event_id    INTEGER,
    created_at  INTEGER NOT NULL,
    CHECK ((material_id IS NULL) != (event_id IS NULL)),
    UNIQUE (user_id, material_id),
    UNIQUE (user_id, event_id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, material_id) REFERENCES materials (user_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, event_id) REFERENCES course_events (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS study_marks_by_course ON study_marks (user_id, course_id);
