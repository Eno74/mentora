-- Undoes migrations/026_course_search.sql. Not applied by the server: run it
-- by hand on a stopped server's database, after a backup, when going back to
-- a build before it (docs/features.md "AI 대화와 세션 트리", 과목 전체 참고):
--
--   sqlite3 data/study.db < internal/study/store/rollback/026_course_search.sql
--
-- A build before it runs with these tables and columns in place too; this
-- only removes them. Nothing is lost that cannot be made again: the search
-- pages are made from the materials, and an answer's refs only name the
-- excerpts it was given. Starting a build with 026 again applies it again
-- and indexes every material.
BEGIN;
DROP TRIGGER IF EXISTS search_stale_material_new;
DROP TRIGGER IF EXISTS search_stale_material_text;
DROP TRIGGER IF EXISTS search_stale_note_new;
DROP TRIGGER IF EXISTS search_stale_note_finished;
DROP TRIGGER IF EXISTS search_stale_note_gone;
DROP TRIGGER IF EXISTS search_stale_block_new;
DROP TRIGGER IF EXISTS search_stale_block_changed;
DROP TRIGGER IF EXISTS search_stale_block_gone;
DROP TRIGGER IF EXISTS search_stale_transcript_new;
DROP TRIGGER IF EXISTS search_stale_transcript_changed;
DROP TRIGGER IF EXISTS search_stale_transcript_gone;
DROP TRIGGER IF EXISTS search_stale_paragraph_new;
DROP TRIGGER IF EXISTS search_stale_paragraph_changed;
DROP TRIGGER IF EXISTS search_stale_paragraph_gone;
DROP TRIGGER IF EXISTS search_pages_unindex;
DROP TABLE IF EXISTS search_stale;
DROP TABLE IF EXISTS search_index;
DROP TABLE IF EXISTS search_pages;
ALTER TABLE chat_messages DROP COLUMN refs;
ALTER TABLE chat_messages DROP COLUMN ref_cites;
DELETE FROM schema_migrations WHERE name = '026_course_search.sql';
COMMIT;
