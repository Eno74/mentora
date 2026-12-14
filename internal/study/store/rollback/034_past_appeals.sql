-- Undoes migrations/034_past_appeals.sql. Not applied by the server: run it
-- by hand on a stopped server's database, after a backup, when going back to
-- a build before it:
--
--   sqlite3 data/study.db < internal/study/store/rollback/034_past_appeals.sql
--
-- The record of appeals goes. What an accepted appeal changed stays: the
-- answer's result, score and feedback as re-marked (the build before shows
-- them as marked by a model), and a model answer it corrected. Starting a
-- build with 034 again applies it again, with no appeal recorded.
BEGIN;
DROP INDEX IF EXISTS past_appeals_by_attempt;
DROP TABLE IF EXISTS past_appeals;
ALTER TABLE memory_state DROP COLUMN appeal_seen;
DELETE FROM schema_migrations WHERE name = '034_past_appeals.sql';
COMMIT;
