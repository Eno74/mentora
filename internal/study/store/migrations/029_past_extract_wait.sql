-- The wait line of the reading of past exams (item 116, "기출 여러 개 한
-- 번에 올리기"): a set whose questions the student asked to be read waits
-- here until its turn, and the server starts the reading of a few at a time
-- with the student's key (study/pastexam_wait.go), whether or not the page is
-- still open.
--
-- wait_at is when the student asked (Unix milliseconds; 0: not waiting) and
-- wait_provider the provider whose key reads it. Starting the reading clears
-- both.
ALTER TABLE past_exams ADD COLUMN wait_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE past_exams ADD COLUMN wait_provider TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS past_exams_waiting ON past_exams (user_id, wait_at, id) WHERE wait_at != 0;
