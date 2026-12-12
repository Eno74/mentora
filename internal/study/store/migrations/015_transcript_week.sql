-- A class transcript goes with the lecture PDFs of its week, found on its own
-- (item: 수업 녹취를 주차·강의자료에 알아서 연결).
--
-- materials_by says who chose the PDFs a transcript covers: 'user' when the
-- student picked them by hand (the automatic sorting then leaves them alone),
-- '' when the guess of its week chose them. Every transcript so far had its
-- PDFs picked by hand. modified is the file's time on the student's computer,
-- 'YYYY-MM-DDTHH:MM', which tells the day of the class when its name does not.
ALTER TABLE transcripts ADD COLUMN materials_by TEXT NOT NULL DEFAULT 'user' CHECK (materials_by IN ('', 'user'));
ALTER TABLE transcripts ADD COLUMN modified TEXT NOT NULL DEFAULT '';

-- A waiting transcript may go with several PDFs: the student's choice is a
-- JSON list of material IDs, in the order the class went through them.
ALTER TABLE inbox_items ADD COLUMN set_material_ids TEXT;
UPDATE inbox_items SET set_material_ids = json_array(set_material_id) WHERE set_material_id IS NOT NULL;
ALTER TABLE inbox_items DROP COLUMN set_material_id;
