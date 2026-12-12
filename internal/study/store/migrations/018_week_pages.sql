-- A lecture PDF that runs over several weeks (item 106: 강의노트를 실제 진도대로
-- 잘라 주차노트에 반영). The professor hands out one file for many weeks and
-- does not keep to the syllabus, so the pages each week went through are
-- worked out from the class transcripts, the LMS week list and the topics of
-- the week table.
--
-- One row per week of a material that runs over weeks: pages page_from to
-- page_to were that week's. Two weeks may share pages (a class that did not
-- finish what it started). set_by is 'user' when the student set the pages by
-- hand: working the pages out again leaves that row alone. basis says what an
-- automatic row went by: transcript, lms, model, topic (an estimate by the
-- topic's words) or even (an estimate that shares the pages out evenly);
-- reason says it in the student's words. A material without rows is whole in
-- the weeks of the week table that list it.
CREATE TABLE IF NOT EXISTS week_pages (
    user_id     INTEGER NOT NULL,
    course_id   INTEGER NOT NULL,
    material_id INTEGER NOT NULL,
    week        INTEGER NOT NULL CHECK (week BETWEEN 1 AND 30),
    page_from   INTEGER NOT NULL,
    page_to     INTEGER NOT NULL,
    set_by      TEXT NOT NULL DEFAULT '' CHECK (set_by IN ('', 'user')),
    basis       TEXT NOT NULL CHECK (basis IN ('user', 'transcript', 'lms', 'model', 'topic', 'even')),
    reason      TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, material_id, week),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, material_id) REFERENCES materials (user_id, id) ON DELETE CASCADE,
    CHECK (page_from >= 1 AND page_to >= page_from)
);
CREATE INDEX IF NOT EXISTS week_pages_by_course ON week_pages (user_id, course_id, week);

-- split_weeks is the student's word on a material: 0 lets the pages be worked
-- out on their own, -1 keeps the material whole in its week, a week N splits
-- it over its weeks up to week N at least. week_hints is what a model said of
-- the first page of each week ('[{"week": 3, "page": 12, "reason": "..."}]'),
-- kept as a clue for every time the pages are worked out again.
ALTER TABLE materials ADD COLUMN split_weeks INTEGER NOT NULL DEFAULT 0 CHECK (split_weeks BETWEEN -1 AND 30);
ALTER TABLE materials ADD COLUMN week_hints TEXT NOT NULL DEFAULT '[]';

-- A transcript waiting for its turn to be placed by a model: the provider the
-- student chose, '' when it is not waiting. Transcripts uploaded together are
-- placed one after another, so the jobs do not crowd the queue.
ALTER TABLE transcripts ADD COLUMN place_wait TEXT NOT NULL DEFAULT '';
