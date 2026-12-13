-- Expected questions ("예상 문제", item 116): a set a model writes for the
-- coming exam from the course's past exams and its materials in the exam's
-- scope (study/pastexam_predict.go). It is a past exam of origin
-- 'generated' (027_past_exams.sql), solved and marked like any other.
--
-- plan is what the student asked of a generated set, as JSON: its scope (the
-- weeks and the materials), how many questions of each kind and how hard;
-- '' for a set that was uploaded or pasted.
--
-- What a written question stands on: refs, the pages of the course's
-- materials it is based on (a JSON list as chat_messages.refs), and similar,
-- the past exam questions it is most like, as they were called when it was
-- written (a JSON list of {exam_id, question_id, label, number}). Both stay
-- '[]' for a question read out of an exam.
ALTER TABLE past_exams ADD COLUMN plan TEXT NOT NULL DEFAULT '';
ALTER TABLE past_questions ADD COLUMN refs TEXT NOT NULL DEFAULT '[]';
ALTER TABLE past_questions ADD COLUMN similar TEXT NOT NULL DEFAULT '[]';
