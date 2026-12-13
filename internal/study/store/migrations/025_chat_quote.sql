-- A question can quote the conversation: text the student selected in an
-- earlier answer or question of the session (source 'chat', page 0).

-- SQLite cannot change a CHECK: chat_attachments is made again with 'chat'
-- allowed. No table refers to it.
CREATE TABLE chat_attachments_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    message_id INTEGER NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('text', 'image')),
    source     TEXT NOT NULL CHECK (source IN ('pdf', 'note', 'transcript', 'chat')),
    page       INTEGER NOT NULL DEFAULT 0,
    text       TEXT NOT NULL DEFAULT '',
    media_type TEXT NOT NULL DEFAULT '',
    data       BLOB,
    size       INTEGER NOT NULL DEFAULT 0, -- bytes of data
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, message_id) REFERENCES chat_messages (user_id, id) ON DELETE CASCADE
);
INSERT INTO chat_attachments_new SELECT id, user_id, message_id, kind, source, page, text, media_type, data, size FROM chat_attachments;
DROP TABLE chat_attachments;
ALTER TABLE chat_attachments_new RENAME TO chat_attachments;
CREATE INDEX IF NOT EXISTS chat_attachments_by_message ON chat_attachments (user_id, message_id);
