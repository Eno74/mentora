-- The course number (학수번호, with its section) and the professor of a
-- course, from an Everytime timetable or typed in the course editor. A
-- timetable imported again recognizes its courses by the course number.
ALTER TABLE course_info ADD COLUMN code TEXT NOT NULL DEFAULT '';
ALTER TABLE course_info ADD COLUMN professor TEXT NOT NULL DEFAULT '';
