-- Class transcripts go with the lecture notes their words cover (item 106,
-- as the owner meant it): a note handed out in week 3 and taught in weeks 3
-- and 4 gets the transcripts of both weeks, and stays whole in week 3.
--
-- 018_week_pages.sql cut notes into pages per week instead. That is undone:
-- its table and the two columns it gave materials go. What they held (pages
-- of a note per week, set by hand or worked out) means nothing once notes are
-- whole again, so it is dropped, not kept. transcripts.place_wait stays.
DROP TABLE IF EXISTS week_pages;
ALTER TABLE materials DROP COLUMN split_weeks;
ALTER TABLE materials DROP COLUMN week_hints;

-- The week of the class a transcript is of, shown beside what the professor
-- said on each page of a note ("3주차"); 0 when not known yet.
ALTER TABLE transcripts ADD COLUMN week INTEGER NOT NULL DEFAULT 0 CHECK (week BETWEEN 0 AND 30);
