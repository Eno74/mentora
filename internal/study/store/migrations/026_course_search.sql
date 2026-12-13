-- The AI chat looks in the course's other materials too ("과목 전체 참고",
-- item 114 후속): it searches the question in the texts of the course and
-- gives the model a few pages that match, besides the material on screen.
--
-- search_pages are what a search can find: the extracted text of a material
-- page by page (a text file, which has no pages, in pieces of page 0), the
-- blocks of its lecture note (the version the lecture screen opens) at their
-- first page, and what the class transcripts say on each of its pages.
-- search_index is their FTS5 index. The server writes each page's tokens into
-- it (internal/study/search: Hangul in pairs of characters, other words
-- whole), not the text, and the index keeps no copy of them (contentless).
-- A deleted page leaves the index by the trigger below, also when its
-- material is deleted.
--
-- Everything here is made from other tables and can be dropped and made again
-- (store/rollback/026_course_search.sql).
CREATE TABLE IF NOT EXISTS search_pages (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL,
    material_id INTEGER NOT NULL,
    source      TEXT NOT NULL CHECK (source IN ('material', 'note', 'transcript')),
    page        INTEGER NOT NULL CHECK (page >= 0), -- 0: a piece of a text file
    text        TEXT NOT NULL,
    FOREIGN KEY (user_id, material_id) REFERENCES materials (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS search_pages_by_material ON search_pages (user_id, material_id);

CREATE VIRTUAL TABLE IF NOT EXISTS search_index USING fts5 (
    user_id UNINDEXED, terms,
    content = '', contentless_delete = 1, tokenize = 'porter unicode61 remove_diacritics 2'
);

CREATE TRIGGER IF NOT EXISTS search_pages_unindex AFTER DELETE ON search_pages BEGIN
    DELETE FROM search_index WHERE rowid = old.id;
END;

-- Materials whose search pages are out of date. Triggers mark a material
-- whose text, lecture note or transcripts change, whatever code changes them;
-- the server indexes a marked material again before it searches its course,
-- and in the background (study.RunSearchIndex). No foreign key: a mark may
-- outlive its material for a moment, and the indexer drops it.
CREATE TABLE IF NOT EXISTS search_stale (
    user_id     INTEGER NOT NULL,
    material_id INTEGER NOT NULL,
    PRIMARY KEY (user_id, material_id)
) WITHOUT ROWID;

CREATE TRIGGER IF NOT EXISTS search_stale_material_new AFTER INSERT ON materials BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id) VALUES (new.user_id, new.id);
END;
CREATE TRIGGER IF NOT EXISTS search_stale_material_text AFTER UPDATE OF text ON materials BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id) VALUES (new.user_id, new.id);
END;

CREATE TRIGGER IF NOT EXISTS search_stale_note_new AFTER INSERT ON lecture_notes BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id) VALUES (new.user_id, new.material_id);
END;
CREATE TRIGGER IF NOT EXISTS search_stale_note_finished AFTER UPDATE OF finished_at ON lecture_notes BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id) VALUES (new.user_id, new.material_id);
END;
CREATE TRIGGER IF NOT EXISTS search_stale_note_gone AFTER DELETE ON lecture_notes BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id) VALUES (old.user_id, old.material_id);
END;
CREATE TRIGGER IF NOT EXISTS search_stale_block_new AFTER INSERT ON lecture_note_blocks BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id)
    SELECT user_id, material_id FROM lecture_notes WHERE user_id = new.user_id AND id = new.note_id;
END;
CREATE TRIGGER IF NOT EXISTS search_stale_block_changed AFTER UPDATE ON lecture_note_blocks BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id)
    SELECT user_id, material_id FROM lecture_notes WHERE user_id = new.user_id AND id = new.note_id;
END;
CREATE TRIGGER IF NOT EXISTS search_stale_block_gone AFTER DELETE ON lecture_note_blocks BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id)
    SELECT user_id, material_id FROM lecture_notes WHERE user_id = old.user_id AND id = old.note_id;
END;

CREATE TRIGGER IF NOT EXISTS search_stale_transcript_new AFTER INSERT ON transcript_materials BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id) VALUES (new.user_id, new.material_id);
END;
CREATE TRIGGER IF NOT EXISTS search_stale_transcript_changed AFTER UPDATE ON transcript_materials BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id) VALUES (old.user_id, old.material_id), (new.user_id, new.material_id);
END;
CREATE TRIGGER IF NOT EXISTS search_stale_transcript_gone AFTER DELETE ON transcript_materials BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id) VALUES (old.user_id, old.material_id);
END;
CREATE TRIGGER IF NOT EXISTS search_stale_paragraph_new AFTER INSERT ON transcript_paragraphs BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id)
    SELECT user_id, material_id FROM transcript_materials WHERE user_id = new.user_id AND transcript_id = new.transcript_id;
END;
CREATE TRIGGER IF NOT EXISTS search_stale_paragraph_changed AFTER UPDATE OF text, page ON transcript_paragraphs BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id)
    SELECT user_id, material_id FROM transcript_materials WHERE user_id = new.user_id AND transcript_id = new.transcript_id;
END;
CREATE TRIGGER IF NOT EXISTS search_stale_paragraph_gone AFTER DELETE ON transcript_paragraphs BEGIN
    INSERT OR IGNORE INTO search_stale (user_id, material_id)
    SELECT user_id, material_id FROM transcript_materials WHERE user_id = old.user_id AND transcript_id = old.transcript_id;
END;

-- Every material there is: the server indexes them after it starts.
INSERT OR IGNORE INTO search_stale (user_id, material_id) SELECT user_id, id FROM materials;

-- An answer keeps the excerpts of the course's other materials it was given
-- and those it cites, as JSON lists of {material_id, name, page, source}.
ALTER TABLE chat_messages ADD COLUMN refs TEXT NOT NULL DEFAULT '[]';
ALTER TABLE chat_messages ADD COLUMN ref_cites TEXT NOT NULL DEFAULT '[]';
