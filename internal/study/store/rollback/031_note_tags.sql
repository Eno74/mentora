-- Undoes migrations/031_note_tags.sql. Not applied by the server: run it by
-- hand on a stopped server's database, after a backup, when going back to a
-- build before it (docs/features.md "강의 노트와 원문 전환"):
--
--   sqlite3 data/study.db < internal/study/store/rollback/031_note_tags.sql
--
-- A build before it runs with this column in place too; this only removes it.
-- The versions written as a story and page explanations (format 3) stay, with
-- their blocks: a build before it shows every block unfolded, the story's page
-- chips ([p.N–M]) still open their pages, and it resumes an unfinished one
-- page by page as format 1. Starting a build with 031 again applies it again,
-- and the blocks of those versions then have no tag (nothing folded).
BEGIN;
ALTER TABLE lecture_note_blocks DROP COLUMN tag;
DELETE FROM schema_migrations WHERE name = '031_note_tags.sql';
COMMIT;
