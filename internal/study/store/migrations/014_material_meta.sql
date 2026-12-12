-- The ⋯ menu of a material and "자동 정리" of materials already uploaded.
--
-- category is what the student says the file is, shown beside it; the file
-- itself stays a PDF or text material. course_by and week_by say who placed it
-- in its course and its week: 'user' when the student chose it by hand (the
-- automatic sorting then leaves it alone), '' otherwise.
ALTER TABLE materials ADD COLUMN category TEXT NOT NULL DEFAULT 'lecture'
    CHECK (category IN ('lecture', 'transcript', 'syllabus', 'other'));
ALTER TABLE materials ADD COLUMN course_by TEXT NOT NULL DEFAULT '' CHECK (course_by IN ('', 'user'));
ALTER TABLE materials ADD COLUMN week_by TEXT NOT NULL DEFAULT '' CHECK (week_by IN ('', 'user'));

-- What the last "자동 정리" changed, so it can be undone once: a JSON list of
-- each material's course and week before. One row per user, replaced by the
-- next run.
CREATE TABLE IF NOT EXISTS organize_undo (
    user_id    INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    before     TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
