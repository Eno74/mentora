-- Undoes migrations/030_past_figures.sql. Not applied by the server: run it
-- by hand on a stopped server's database, after a backup, when going back to
-- a build before it:
--
--   sqlite3 data/study.db < internal/study/store/rollback/030_past_figures.sql
--
-- The figures of questions go: their bodies keep the marks ⟦그림 1⟧, which
-- the build before shows as text. A question waiting to be read again alone
-- waits to have its whole set read. Starting a build with 030 again applies
-- it again, without figures.
BEGIN;
ALTER TABLE past_questions DROP COLUMN figures;
ALTER TABLE past_exams DROP COLUMN wait_question;
DELETE FROM schema_migrations WHERE name = '030_past_figures.sql';
COMMIT;
