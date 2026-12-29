-- Undoes migrations/028_note_sections.sql. Not applied by the server: run it
-- by hand on a stopped server's database, after a backup, when going back to
-- a build before it (docs/features.md "강의 노트와 원문 전환"):
--
--   sqlite3 data/study.db < internal/study/store/rollback/028_note_sections.sql
--
-- A build before it runs with these columns in place too; this only removes
-- them. The versions written by sections stay, with their blocks: a build
-- before it shows them as plain Markdown, the page chips ([p.N]) and the
-- folded answers (‖…‖) as the characters they are, and resumes an
-- unfinished one page by page. Starting a build with 027 again applies it
-- again, and those versions then read as format 1.
BEGIN;
ALTER TABLE lecture_notes DROP COLUMN format;
ALTER TABLE lecture_notes DROP COLUMN outline;
DELETE FROM schema_migrations WHERE name = '028_note_sections.sql';
COMMIT;
