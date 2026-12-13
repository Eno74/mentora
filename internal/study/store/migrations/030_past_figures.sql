-- Figures of past exam questions and reading one question again (item 116,
-- "기출 문제 속 그림 잘라 붙이기").
--
-- figures is where on the pages of its source each figure a question shows
-- by itself is (a JSON list like regions); its body names them ⟦그림 1⟧,
-- ⟦그림 2⟧, ... in that order. The page cuts each out of the original, which
-- stays as it was uploaded.
--
-- wait_question is the question of a set waiting in the line whose lines
-- alone are to be read again (0: the whole set).
ALTER TABLE past_questions ADD COLUMN figures TEXT NOT NULL DEFAULT '[]';
ALTER TABLE past_exams ADD COLUMN wait_question INTEGER NOT NULL DEFAULT 0;
