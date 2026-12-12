-- Assignments, exams and projects at the top of a course's home (owner's
-- request with item 109).
--
-- A material may belong to one of the course's events (event_id; 0 none): an
-- assignment's handout or an exam notice's file is shown with it, not with the
-- weeks. event_by is 'user' when the student chose it in the material's ⋯ menu
-- (the attachment, or that it has none): automatic sorting then leaves it
-- alone. A deleted event lets its materials go (SaveCourse).
ALTER TABLE materials ADD COLUMN event_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE materials ADD COLUMN event_by TEXT NOT NULL DEFAULT '' CHECK (event_by IN ('', 'user'));

-- What the LMS shows of a deadline's submission: 'submitted', 'missing' or ''
-- when it shows nothing.
ALTER TABLE lms_items ADD COLUMN state TEXT NOT NULL DEFAULT '';
