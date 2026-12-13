-- Undoes migrations/029_past_extract_wait.sql. Not applied by the server: run
-- it by hand on a stopped server's database, after a backup, when going back
-- to a build before it:
--
--   sqlite3 data/study.db < internal/study/store/rollback/029_past_extract_wait.sql
--
-- Only the wait line goes: past exams still waiting for their questions to be
-- read stay as they are, not read, and the student starts their reading again
-- in the build before it. Nothing else is lost. Starting a build with 029
-- again applies it again, with nothing waiting.
BEGIN;
DROP INDEX IF EXISTS past_exams_waiting;
ALTER TABLE past_exams DROP COLUMN wait_provider;
ALTER TABLE past_exams DROP COLUMN wait_at;
DELETE FROM schema_migrations WHERE name = '029_past_extract_wait.sql';
COMMIT;
