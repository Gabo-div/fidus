CREATE TABLE ai_providers (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('openai', 'claude_code')),
    base_url TEXT NOT NULL,
    model TEXT NOT NULL,
    api_key BLOB,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE sources (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('gmail', 'telegram', 'whatsapp')),
    enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    provider_id INTEGER REFERENCES ai_providers (id) ON DELETE RESTRICT,
    area TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    CHECK (enabled = 0 OR provider_id IS NOT NULL)
) STRICT;

CREATE INDEX sources_provider ON sources (provider_id);
