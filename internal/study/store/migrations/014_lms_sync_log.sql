-- The log of the LMS's reads (item 96): each run (a scan or a sync) with its
-- start, end and outcome, and the steps it took, course by course, for the
-- settings screen. A line holds a step's code, a count and a short code of
-- detail (a reason); never an address, a cookie or a page's text. Only the
-- last few runs of a user are kept (store.KeepLMSRuns).
CREATE TABLE IF NOT EXISTS lms_runs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    ended_at   INTEGER NOT NULL DEFAULT 0,
    problem    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS lms_runs_by_user ON lms_runs (user_id, id);

CREATE TABLE IF NOT EXISTS lms_run_lines (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    run_id  INTEGER NOT NULL REFERENCES lms_runs (id) ON DELETE CASCADE,
    at      INTEGER NOT NULL,
    course  TEXT NOT NULL DEFAULT '',
    step    TEXT NOT NULL,
    n       INTEGER NOT NULL DEFAULT 0,
    detail  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS lms_run_lines_by_run ON lms_run_lines (run_id, id);

-- Until now ILOS's attachments were asked at an address the real e-Class
-- does not serve (/ilos/co/efile_list.acl), so every post was marked read
-- with no file found. The marks go: the next sync opens each post once more
-- and takes its files. A file found before is not taken twice (lms_items
-- keeps it by its own id).
DELETE FROM lms_items WHERE kind = 'read';
