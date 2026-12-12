-- Work a model could not do in one answer even when cut down to one page or
-- one paragraph (its answer was cut at the output limit, or did not come in
-- time). The rest of the job goes on; this is what is left to try again.

-- A block of a lecture note whose page could not be written. It holds the
-- page's place (page_from = page_to) with no markdown until a job writes the
-- page again.
ALTER TABLE lecture_note_blocks ADD COLUMN failed INTEGER NOT NULL DEFAULT 0;

-- A pending paragraph of a transcript a model could not place. A job that
-- takes over the rest of the work leaves it; one the student starts tries it
-- again.
ALTER TABLE transcript_paragraphs ADD COLUMN failed INTEGER NOT NULL DEFAULT 0;
