-- Lecture notes written by sections of pages (README "강의 노트와 원문 전환",
-- 정리 노트 B안): an overview first, then for each section of consecutive
-- pages cue questions with explanations in Korean, what the professor said,
-- common mistakes and questions with folded answers, and a page to review
-- before the exam last.
--
-- format says how a version of a lecture note is written, so that a version
-- is read, resumed and retried the way it was started: 1 page by page as the
-- handout says it (every version made before this), 2 by sections. Versions
-- made before stay format 1.
--
-- outline is what the first run of a format 2 version planned from the whole
-- handout (JSON: its sections and its last block), kept so that a job that
-- resumes the version goes on with the same plan. '' until then, and always
-- for format 1.
--
-- Undone by store/rollback/028_note_sections.sql.
ALTER TABLE lecture_notes ADD COLUMN format INTEGER NOT NULL DEFAULT 1;
ALTER TABLE lecture_notes ADD COLUMN outline TEXT NOT NULL DEFAULT '';
