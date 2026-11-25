-- study service data. Timestamps are Unix milliseconds.
--
-- Every user-owned table carries user_id. A child row names its parent by
-- (user_id, id), so the database itself refuses a material in another user's
-- course, whatever the code above it does.

CREATE TABLE IF NOT EXISTS users (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    -- Google account subject, or "dev:<email>" from the dev-build test login.
    google_sub TEXT NOT NULL UNIQUE,
    email      TEXT NOT NULL,
    created_at INTEGER NOT NULL
);

-- Server-side sessions. Only the SHA-256 of the cookie value is stored.
CREATE TABLE IF NOT EXISTS sessions (
    token_hash BLOB PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS courses (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, id)
);

CREATE TABLE IF NOT EXISTS materials (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    course_id  INTEGER NOT NULL,
    name       TEXT NOT NULL,     -- display name taken from the upload
    kind       TEXT NOT NULL CHECK (kind IN ('pdf', 'text')),
    file       TEXT NOT NULL UNIQUE, -- random name of the original under the data directory
    size       INTEGER NOT NULL,  -- bytes of the original
    pages      INTEGER NOT NULL,  -- 0 for a text file
    text_pages INTEGER NOT NULL,  -- pages that had text
    chars      INTEGER NOT NULL,  -- characters of text
    tokens     INTEGER NOT NULL,  -- estimated model input tokens of text
    text       TEXT NOT NULL,     -- extracted text, what a job reads
    created_at INTEGER NOT NULL,
    UNIQUE (user_id, id),
    FOREIGN KEY (user_id, course_id) REFERENCES courses (user_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS materials_by_course ON materials (user_id, course_id, id);

-- One LLM API key per user and provider, sealed with the master key.
CREATE TABLE IF NOT EXISTS provider_keys (
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider   TEXT NOT NULL,
    model      TEXT NOT NULL,
    sealed     BLOB NOT NULL,
    last4      TEXT NOT NULL,     -- the only part of the key ever shown again
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, provider)
);

-- Tokens for the read-only widget endpoint. Only the SHA-256 is stored.
CREATE TABLE IF NOT EXISTS api_tokens (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    token_hash   BLOB NOT NULL UNIQUE,
    last4        TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER
);
