-- Appeals of a marking ("이의 제기"): the student says a past exam answer was
-- marked wrong, and a model looks again at the question, the answer, the
-- answer to compare with, the marking and the pages of the course's materials
-- a search finds (study/pastexam_appeal.go). It either changes the marking
-- (outcome 'accepted': the answer's result, score and feedback, and the model
-- answer a model wrote when that was wrong) or keeps it and says why
-- ('upheld'). The answer itself (past_attempts) holds the marking as it is
-- now; each appeal keeps the marking before and after it, what the student
-- wrote (reason, may be empty) and what the model replied, with the pages it
-- cites (refs, a JSON list as chat_messages.refs). answer_before and
-- answer_after are the model answer it corrected, '' when it stood.
CREATE TABLE IF NOT EXISTS past_appeals (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL,
    attempt_id    INTEGER NOT NULL,
    reason        TEXT NOT NULL DEFAULT '',
    outcome       TEXT NOT NULL CHECK (outcome IN ('accepted', 'upheld')),
    before_result TEXT NOT NULL CHECK (before_result IN ('correct', 'partial', 'wrong')),
    before_score  INTEGER NOT NULL CHECK (before_score BETWEEN 0 AND 100),
    after_result  TEXT NOT NULL CHECK (after_result IN ('correct', 'partial', 'wrong')),
    after_score   INTEGER NOT NULL CHECK (after_score BETWEEN 0 AND 100),
    reply         TEXT NOT NULL DEFAULT '',
    answer_before TEXT NOT NULL DEFAULT '',
    answer_after  TEXT NOT NULL DEFAULT '',
    refs          TEXT NOT NULL DEFAULT '[]',
    provider      TEXT NOT NULL DEFAULT '',
    model         TEXT NOT NULL DEFAULT '',
    input_tokens  INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, attempt_id) REFERENCES past_attempts (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS past_appeals_by_attempt ON past_appeals (user_id, attempt_id, id);

-- The AI keeping the memory (032_memory_auto.sql) reads an answer once; an
-- accepted appeal changes an answer it may have read, so it reads those
-- appeals too, after the last one it reviewed. Appeals made before this
-- migration: there are none.
ALTER TABLE memory_state ADD COLUMN appeal_seen INTEGER NOT NULL DEFAULT 0;
