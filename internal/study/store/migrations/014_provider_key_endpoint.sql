-- LLM API settings: a key of the OpenAI-compatible provider keeps the address
-- the user gave, and every key keeps what is known of whether it works.
--
-- base_url: '' for every provider but the OpenAI-compatible one ('custom').
-- checked_at: when the provider last answered the key (its model list), in
-- Unix milliseconds; 0 when it never was (keys saved before this).
-- problem: why the provider last refused the key ('auth', 'billing',
-- 'permission', 'model_not_found'), '' when it did not.
ALTER TABLE provider_keys ADD COLUMN base_url TEXT NOT NULL DEFAULT '';
ALTER TABLE provider_keys ADD COLUMN checked_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE provider_keys ADD COLUMN problem TEXT NOT NULL DEFAULT '';
