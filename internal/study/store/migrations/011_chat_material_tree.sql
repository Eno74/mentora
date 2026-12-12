-- One session tree per lecture material (item: 세션 트리를 강의자료마다).
--
-- The sessions of a material were shown page by page, one tree for each page
-- a conversation was started on. Now every session of a material is in one
-- tree, whatever page it was started on, and chat_sessions.page is the page a
-- session was started on, shown on its node. The rows stay as they are: a
-- branch was always started on the page of the session it goes on from, so
-- parent_id never crosses a material, and the sessions of every page of a
-- material are already one tree with a root for each conversation started
-- on its own. Only the list changes: by material, the one talked in last
-- first, which is the session that opens when the material is opened again.
DROP INDEX IF EXISTS chat_sessions_by_page;
CREATE INDEX IF NOT EXISTS chat_sessions_by_material ON chat_sessions (user_id, material_id, updated_at);
