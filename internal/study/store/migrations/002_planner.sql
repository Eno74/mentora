-- Course information and the planner (item: 과목 정보 → 플래너).
--
-- Dates are 'YYYY-MM-DD' in the user's own calendar, or '' when unknown;
-- times of day are minutes after midnight, or 'HH:MM' text where a person
-- typed them. Every row names its course by (user_id, course_id), so a course
-- deleted takes its information and plan with it.

-- One row per course: what its home screen shows above the week table.
CREATE TABLE IF NOT EXISTS course_info (
    user_id    INTEGER NOT NULL,
    course_id  INTEGER NOT NULL,
    overview   TEXT NOT NULL DEFAULT '',
    textbook   TEXT NOT NULL DEFAULT '',
    -- The student's own target: 'a_plus', 'pass' or '' (not set).
    goal       TEXT NOT NULL DEFAULT '' CHECK (goal IN ('', 'a_plus', 'pass')),
    grading    TEXT NOT NULL DEFAULT '[]', -- JSON [{"name": "중간고사", "weight": 30}]
    meetings   TEXT NOT NULL DEFAULT '[]', -- JSON [{"weekday": 1, "start": "09:00", "end": "10:15", "place": ""}]
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, course_id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);

-- The week table: week, date, topic, key question and the materials of that week.
CREATE TABLE IF NOT EXISTS course_weeks (
    user_id      INTEGER NOT NULL,
    course_id    INTEGER NOT NULL,
    week         INTEGER NOT NULL CHECK (week BETWEEN 1 AND 30),
    date         TEXT NOT NULL DEFAULT '',
    topic        TEXT NOT NULL DEFAULT '',
    question     TEXT NOT NULL DEFAULT '',
    material_ids TEXT NOT NULL DEFAULT '[]', -- JSON [1, 2]
    PRIMARY KEY (user_id, course_id, week),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);

-- Exams, assignments and quizzes with their dates and, for an exam, its scope.
CREATE TABLE IF NOT EXISTS course_events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('exam', 'assignment', 'quiz', 'other')),
    title      TEXT NOT NULL,
    date       TEXT NOT NULL DEFAULT '',
    time       TEXT NOT NULL DEFAULT '',
    scope_from INTEGER NOT NULL DEFAULT 0, -- first week of the scope, 0 when none
    scope_to   INTEGER NOT NULL DEFAULT 0, -- last week of the scope
    scope_text TEXT NOT NULL DEFAULT '',
    minutes    INTEGER NOT NULL DEFAULT 0, -- the student's estimate for an assignment, 0 for the default
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS course_events_by_course ON course_events (user_id, course_id, date);

-- A date that a syllabus uploaded again says is different. Nothing is
-- overwritten until the student accepts it. The target is an event
-- (event_id) or a week of the table (week).
CREATE TABLE IF NOT EXISTS course_changes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER NOT NULL,
    event_id   INTEGER,                    -- NULL when the target is a week
    week       INTEGER NOT NULL DEFAULT 0, -- 0 when the target is an event
    title      TEXT NOT NULL,
    old_date   TEXT NOT NULL,
    old_time   TEXT NOT NULL,
    new_date   TEXT NOT NULL,
    new_time   TEXT NOT NULL,
    source     TEXT NOT NULL DEFAULT '', -- the upload that gave the new date
    status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'rejected')),
    created_at INTEGER NOT NULL,
    decided_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, event_id) REFERENCES course_events (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS course_changes_by_course ON course_changes (user_id, course_id, status);

-- A syllabus or timetable as uploaded, kept until it has been read. A picture
-- is kept here and not with the materials: it is input to one extraction, not
-- course material, and the database is the only place it lives.
CREATE TABLE IF NOT EXISTS course_imports (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER NOT NULL,
    name       TEXT NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('pdf', 'text', 'image')),
    media_type TEXT NOT NULL DEFAULT '', -- of a picture
    text       TEXT NOT NULL DEFAULT '', -- of a PDF or text file
    data       BLOB,                     -- a picture
    tokens     INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);

-- Weekly times the planner must leave alone: sleep, a job, anything else.
-- days is a bit set of weekdays (bit 0 Sunday ... bit 6 Saturday). A block
-- whose end is before its start runs past midnight into the next day.
CREATE TABLE IF NOT EXISTS blocked_times (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    label      TEXT NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('sleep', 'work', 'other')),
    days       INTEGER NOT NULL CHECK (days BETWEEN 1 AND 127),
    start_min  INTEGER NOT NULL CHECK (start_min BETWEEN 0 AND 1439),
    end_min    INTEGER NOT NULL CHECK (end_min BETWEEN 1 AND 1440),
    created_at INTEGER NOT NULL
);

-- The planner's settings and what its last run could not place.
CREATE TABLE IF NOT EXISTS planner_settings (
    user_id    INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    day_start  INTEGER NOT NULL DEFAULT 540,  -- 09:00
    day_end    INTEGER NOT NULL DEFAULT 1380, -- 23:00
    daily_max  INTEGER NOT NULL DEFAULT 240,  -- minutes of study a day at most
    unplaced   TEXT NOT NULL DEFAULT '[]',    -- JSON, from the last run
    built_on   TEXT NOT NULL DEFAULT '',      -- the day the last run planned from
    updated_at INTEGER NOT NULL
);

-- The plan: one row per stretch of time. A task (one unit of an exam's
-- scope, one piece of an assignment) may take several stretches of one day;
-- they share its key, and done is set on all of them together.
CREATE TABLE IF NOT EXISTS plan_items (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER NOT NULL,
    event_id   INTEGER NOT NULL,
    task       TEXT NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('study', 'assignment')),
    title      TEXT NOT NULL,
    date       TEXT NOT NULL,
    start_min  INTEGER NOT NULL,
    end_min    INTEGER NOT NULL,
    done       INTEGER NOT NULL DEFAULT 0,
    done_at    INTEGER NOT NULL DEFAULT 0,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, event_id) REFERENCES course_events (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS plan_items_by_date ON plan_items (user_id, date, start_min);
