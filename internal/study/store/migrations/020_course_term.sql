-- The semester of a course, by which the course list is grouped.
--
-- term_year is the academic year (the winter session of 2025 runs into
-- 2026), 0 with term_season '' for none. term_by says what set it, weakest
-- first: 'syllabus' (the dates of its week table or exams), 'lms' (the
-- school's LMS), 'everytime' (a timetable imported), 'user' (the student;
-- nothing automatic changes it). '' is nothing yet: the list then shows the
-- semester the course was made in, which is not stored.
ALTER TABLE courses ADD COLUMN term_year INTEGER NOT NULL DEFAULT 0;
ALTER TABLE courses ADD COLUMN term_season TEXT NOT NULL DEFAULT '' CHECK (term_season IN ('', '1', 'summer', '2', 'winter'));
ALTER TABLE courses ADD COLUMN term_by TEXT NOT NULL DEFAULT '' CHECK (term_by IN ('', 'syllabus', 'lms', 'everytime', 'user'));

-- A course an e-Class (ILOS) course fills: its key is "A", the year and the
-- semester (1 first, 2 summer, 3 second, 4 winter), as A2026310000011001.
UPDATE courses SET
    term_year = CAST(substr(l.lms_id, 2, 4) AS INTEGER),
    term_season = CASE substr(l.lms_id, 6, 1) WHEN '1' THEN '1' WHEN '2' THEN 'summer' WHEN '3' THEN '2' ELSE 'winter' END,
    term_by = 'lms'
FROM lms_courses l
WHERE l.user_id = courses.user_id AND l.course_id = courses.id
    AND l.lms_id GLOB 'A20[0-9][0-9][1-4][0-9][0-9][0-9][0-9]*';

-- Else the semester the middle day of its weeks falls in, else that of its
-- exams and assignments: March to June the first, July and August the
-- summer, September to December the second, January and February the winter
-- of the year before (as semester.OfDates).
UPDATE courses SET
    term_year = CASE WHEN f.m <= 2 THEN f.y - 1 ELSE f.y END,
    term_season = CASE WHEN f.m BETWEEN 3 AND 6 THEN '1' WHEN f.m IN (7, 8) THEN 'summer' WHEN f.m >= 9 THEN '2' ELSE 'winter' END,
    term_by = 'syllabus'
FROM (
    SELECT user_id, course_id, CAST(strftime('%Y', mid) AS INTEGER) AS y, CAST(strftime('%m', mid) AS INTEGER) AS m
    FROM (SELECT user_id, course_id, date(AVG(julianday(date))) AS mid FROM course_weeks WHERE date != '' GROUP BY user_id, course_id)
) f
WHERE f.user_id = courses.user_id AND f.course_id = courses.id AND f.y IS NOT NULL AND courses.term_by = '';

UPDATE courses SET
    term_year = CASE WHEN f.m <= 2 THEN f.y - 1 ELSE f.y END,
    term_season = CASE WHEN f.m BETWEEN 3 AND 6 THEN '1' WHEN f.m IN (7, 8) THEN 'summer' WHEN f.m >= 9 THEN '2' ELSE 'winter' END,
    term_by = 'syllabus'
FROM (
    SELECT user_id, course_id, CAST(strftime('%Y', mid) AS INTEGER) AS y, CAST(strftime('%m', mid) AS INTEGER) AS m
    FROM (SELECT user_id, course_id, date(AVG(julianday(date))) AS mid FROM course_events WHERE date != '' GROUP BY user_id, course_id)
) f
WHERE f.user_id = courses.user_id AND f.course_id = courses.id AND f.y IS NOT NULL AND courses.term_by = '';
