-- The LMS read inside each course's classroom (item 96): the online lectures
-- of a course's weeks are kept by title and week (kind 'video'), and a course
-- that could not be read keeps why (problem, a code; '' when its last read
-- went through), shown beside it.
ALTER TABLE lms_courses ADD COLUMN problem TEXT NOT NULL DEFAULT '';

-- SQLite cannot change a CHECK: lms_items is made again with 'video' allowed.
--   video: new (title and week only; its page is never opened)
CREATE TABLE lms_items_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    lms_course    TEXT NOT NULL,
    kind          TEXT NOT NULL CHECK (kind IN ('file', 'read', 'deadline', 'notice', 'caption', 'video')),
    lms_id        TEXT NOT NULL,
    title         TEXT NOT NULL DEFAULT '',
    url           TEXT NOT NULL DEFAULT '',
    view_url      TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL,
    reason        TEXT NOT NULL DEFAULT '',
    at            TEXT NOT NULL DEFAULT '',
    deadline_kind TEXT NOT NULL DEFAULT '',
    week          INTEGER NOT NULL DEFAULT 0,
    sha256        TEXT NOT NULL DEFAULT '',
    material_id   INTEGER NOT NULL DEFAULT 0,
    event_id      INTEGER NOT NULL DEFAULT 0,
    data          BLOB,
    created_at    INTEGER NOT NULL,
    UNIQUE (user_id, lms_course, kind, lms_id)
);
INSERT INTO lms_items_new SELECT id, user_id, lms_course, kind, lms_id, title, url, view_url, status, reason, at, deadline_kind,
    week, sha256, material_id, event_id, data, created_at FROM lms_items;
DROP TABLE lms_items;
ALTER TABLE lms_items_new RENAME TO lms_items;
CREATE INDEX IF NOT EXISTS lms_items_by_hash ON lms_items (user_id, sha256) WHERE sha256 != '';
