-- Course importance (item: 과목 목표 → 중요도 1~5).
--
-- A course's goal ('a_plus', 'pass' or '' for none) becomes its importance,
-- 1 to 5, by which the planner shares out the student's time: A+ is 5, no
-- goal is 3 (the default), pass is 1.
ALTER TABLE course_info ADD COLUMN importance INTEGER NOT NULL DEFAULT 3 CHECK (importance BETWEEN 1 AND 5);

UPDATE course_info SET importance = CASE goal WHEN 'a_plus' THEN 5 WHEN 'pass' THEN 1 ELSE 3 END;

ALTER TABLE course_info DROP COLUMN goal;
