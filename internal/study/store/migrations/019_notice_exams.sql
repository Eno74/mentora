-- Exams read from the LMS's notices (item 109).
--
-- A notice keeps its text (body) and the hash of the title and text it was
-- last read for exams with (screened; '' before), so a new or changed notice
-- is read once and one whose reading failed is read again at the next sync.
ALTER TABLE lms_items ADD COLUMN body TEXT NOT NULL DEFAULT '';
ALTER TABLE lms_items ADD COLUMN screened TEXT NOT NULL DEFAULT '';

-- What an exam has besides its date and scope: the room (place), how it is
-- taken (format: 오픈북, 계산기, 온라인, ...), its part of the grade in
-- percent (weight, 0 when not known), and the notice the values came from
-- (source_*: its address, title and 'YYYY-MM-DD HH:MM'). edited is 1 once the
-- student changed the event's date, time, scope, place, format or weight by
-- hand, or added it by hand: a notice then only proposes.
ALTER TABLE course_events ADD COLUMN place TEXT NOT NULL DEFAULT '';
ALTER TABLE course_events ADD COLUMN format TEXT NOT NULL DEFAULT '';
ALTER TABLE course_events ADD COLUMN weight REAL NOT NULL DEFAULT 0;
ALTER TABLE course_events ADD COLUMN source_url TEXT NOT NULL DEFAULT '';
ALTER TABLE course_events ADD COLUMN source_title TEXT NOT NULL DEFAULT '';
ALTER TABLE course_events ADD COLUMN source_at TEXT NOT NULL DEFAULT '';
ALTER TABLE course_events ADD COLUMN edited INTEGER NOT NULL DEFAULT 0;

-- An exam, quiz, presentation or deadline a notice announces, waiting for
-- the student: applied to the course's event (event_id, matched when it was
-- read; 0 for a new one), or dismissed. estimated is 1 when it was read by
-- rules, without a model. A notice of results is never one: no score is kept.
CREATE TABLE IF NOT EXISTS notice_exams (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id      INTEGER NOT NULL,
    course_id    INTEGER NOT NULL,
    lms_course   TEXT NOT NULL,
    notice       TEXT NOT NULL, -- the notice's id in the LMS
    notice_title TEXT NOT NULL,
    notice_url   TEXT NOT NULL DEFAULT '',
    posted       TEXT NOT NULL DEFAULT '', -- 'YYYY-MM-DD HH:MM', '' when unknown
    kind         TEXT NOT NULL CHECK (kind IN ('exam', 'assignment', 'quiz', 'other')),
    title        TEXT NOT NULL,
    date         TEXT NOT NULL DEFAULT '',
    time         TEXT NOT NULL DEFAULT '',
    place        TEXT NOT NULL DEFAULT '',
    scope_from   INTEGER NOT NULL DEFAULT 0,
    scope_to     INTEGER NOT NULL DEFAULT 0,
    scope_text   TEXT NOT NULL DEFAULT '',
    format       TEXT NOT NULL DEFAULT '',
    weight       REAL NOT NULL DEFAULT 0,
    estimated    INTEGER NOT NULL DEFAULT 0,
    event_id     INTEGER NOT NULL DEFAULT 0,
    status       TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'applied', 'dismissed')),
    created_at   INTEGER NOT NULL,
    decided_at   INTEGER NOT NULL DEFAULT 0,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS notice_exams_by_course ON notice_exams (user_id, course_id, status);
