-- Changing a course's importance makes the plan again at once; the plan it
-- replaced, with the importance of the courses before, is kept here so the
-- change can be undone once. One row per user, replaced by the next such
-- change and dropped by any other replan.
CREATE TABLE IF NOT EXISTS plan_undo (
    user_id    INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    before     TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
