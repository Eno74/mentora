-- School LMS sync (item 96): the server signs in to the student's school LMS
-- and brings its files, deadlines, notices and lecture captions in.
--
-- One connection per user. Its secrets are sealed under a data key of its
-- own (data_key, itself sealed under the server's master key and bound to the
-- user): the session the LMS gave (session), and the school account only when
-- the student asked for signing in again by itself (account). Disconnecting
-- deletes the row. recipe is a learned way to read an LMS without an adapter;
-- learn_state a learning run that stopped part way. done/total/problem/
-- learned are what the last background job of the connection reports.
CREATE TABLE IF NOT EXISTS lms_connections (
    user_id        INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    url            TEXT NOT NULL,
    kind           TEXT NOT NULL CHECK (kind IN ('ilos', 'canvas', 'recipe')),
    recipe         TEXT NOT NULL DEFAULT '',
    data_key       BLOB NOT NULL,
    session        BLOB,
    account        BLOB,
    interval_hours INTEGER NOT NULL DEFAULT 6,
    synced_at      INTEGER NOT NULL DEFAULT 0,
    learn_state    TEXT NOT NULL DEFAULT '',
    done           INTEGER NOT NULL DEFAULT 0,
    total          INTEGER NOT NULL DEFAULT 0,
    problem        TEXT NOT NULL DEFAULT '',
    learned        TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS lms_connections_due ON lms_connections (synced_at) WHERE session IS NOT NULL;

-- The LMS's courses. course_id is the Mentora course one fills: 0 to match
-- (by course number or name) or make one at the next sync, -1 to make a new
-- one. The rows stay after a disconnect, so connecting again finds the same
-- courses.
CREATE TABLE IF NOT EXISTS lms_courses (
    user_id   INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    lms_id    TEXT NOT NULL,
    name      TEXT NOT NULL,
    code      TEXT NOT NULL DEFAULT '',
    professor TEXT NOT NULL DEFAULT '',
    selected  INTEGER NOT NULL DEFAULT 0,
    course_id INTEGER NOT NULL DEFAULT 0,
    listed    INTEGER NOT NULL DEFAULT 1,
    position  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, lms_id)
);

-- What was found in the LMS, by its own ids. Files stay after a disconnect,
-- so nothing is taken twice.
--   file:     new, imported, duplicate, link (reason says why), failed (tried again)
--   read:     a post or module whose files were all listed
--   deadline: pending, accepted (event_id), rejected
--   notice:   new
--   caption:  pending (data holds it), imported
CREATE TABLE IF NOT EXISTS lms_items (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    lms_course    TEXT NOT NULL,
    kind          TEXT NOT NULL CHECK (kind IN ('file', 'read', 'deadline', 'notice', 'caption')),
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
CREATE INDEX IF NOT EXISTS lms_items_by_hash ON lms_items (user_id, sha256) WHERE sha256 != '';
