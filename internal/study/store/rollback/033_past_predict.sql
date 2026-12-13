-- Undoes migrations/033_past_predict.sql. Not applied by the server: run it
-- by hand on a stopped server's database, after a backup, when going back to
-- a build before it:
--
--   sqlite3 data/study.db < internal/study/store/rollback/033_past_predict.sql
--
-- What a generated set was asked for, and what its questions stand on (the
-- pages and the past questions), go. The generated sets themselves stay, with
-- their questions, answers and the record of answering them: the build before
-- shows them as sets without sources. A set still waiting to be written stays
-- in the line and the build before reads it as an exam with nothing in it
-- ("no_text"); delete it there or write it again after going forward. Starting
-- a build with 033 again applies it again.
BEGIN;
ALTER TABLE past_questions DROP COLUMN similar;
ALTER TABLE past_questions DROP COLUMN refs;
ALTER TABLE past_exams DROP COLUMN plan;
DELETE FROM schema_migrations WHERE name = '033_past_predict.sql';
COMMIT;
