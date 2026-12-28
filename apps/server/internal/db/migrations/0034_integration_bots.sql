-- An integration may speak through a Telegram bot of its own. The bot is kept with the sources, for its chats,
-- credentials and grants, but it is not one: no agent reads it, so it may be on without one.
CREATE TABLE sources_new (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('gmail', 'telegram', 'whatsapp', 'github', 'jira', 'bitbucket', 'slack', 'discord', 'feed', 'telegram_bot')),
    enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    provider_id INTEGER REFERENCES ai_providers (id) ON DELETE RESTRICT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    filter_mode TEXT NOT NULL DEFAULT 'all' CHECK (filter_mode IN ('all', 'allow', 'block')),
    status TEXT NOT NULL DEFAULT 'disconnected' CHECK (status IN ('disconnected', 'connected', 'error')),
    last_read_at INTEGER,
    account TEXT NOT NULL DEFAULT '',
    credentials BLOB,
    cursor TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    sync_minutes INTEGER CHECK (sync_minutes BETWEEN 1 AND 1440),
    instructions TEXT NOT NULL DEFAULT '',
    previous_account TEXT NOT NULL DEFAULT '',
    account_id TEXT NOT NULL DEFAULT '',
    previous_account_id TEXT NOT NULL DEFAULT '',
    archive_days INTEGER NOT NULL DEFAULT 30 CHECK (archive_days BETWEEN 0 AND 365),
    CHECK (enabled = 0 OR provider_id IS NOT NULL OR kind = 'telegram_bot')
) STRICT;
INSERT INTO sources_new (id, name, kind, enabled, provider_id, created_at, updated_at, filter_mode, status, last_read_at,
    account, credentials, cursor, last_error, sync_minutes, instructions, previous_account, account_id, previous_account_id, archive_days)
    SELECT id, name, kind, enabled, provider_id, created_at, updated_at, filter_mode, status, last_read_at,
    account, credentials, cursor, last_error, sync_minutes, instructions, previous_account, account_id, previous_account_id, archive_days
    FROM sources;
DROP TABLE sources;
ALTER TABLE sources_new RENAME TO sources;
CREATE INDEX sources_provider ON sources (provider_id);
-- One bot has one reader. The messages it wrote are also known by this, wherever they are seen.
CREATE UNIQUE INDEX sources_bot ON sources (account_id) WHERE kind = 'telegram_bot';

-- Whose bot it is, and who its owner is on Telegram.
CREATE TABLE integration_bots (
    source_id INTEGER PRIMARY KEY REFERENCES sources (id) ON DELETE CASCADE,
    integration_id INTEGER NOT NULL UNIQUE REFERENCES integrations (id) ON DELETE CASCADE,
    -- The Telegram user id that pressed Start with the code; 0 until someone did.
    owner_id INTEGER NOT NULL DEFAULT 0,
    owner_name TEXT NOT NULL DEFAULT '',
    -- SHA-256 of the one-time code of Start.
    start_hash BLOB,
    start_expires INTEGER
) STRICT;
