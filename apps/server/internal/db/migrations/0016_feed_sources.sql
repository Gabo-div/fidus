-- A source can read any address the owner points it at: an API that answers JSON, or an RSS or Atom feed.
CREATE TABLE sources_new (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('gmail', 'telegram', 'whatsapp', 'github', 'jira', 'bitbucket', 'slack', 'discord', 'feed')),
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
    CHECK (enabled = 0 OR provider_id IS NOT NULL)
) STRICT;
INSERT INTO sources_new (id, name, kind, enabled, provider_id, created_at, updated_at, filter_mode, status, last_read_at,
    account, credentials, cursor, last_error, sync_minutes, instructions, previous_account, account_id, previous_account_id)
    SELECT id, name, kind, enabled, provider_id, created_at, updated_at, filter_mode, status, last_read_at,
    account, credentials, cursor, last_error, sync_minutes, instructions, previous_account, account_id, previous_account_id
    FROM sources;
DROP TABLE sources;
ALTER TABLE sources_new RENAME TO sources;
CREATE INDEX sources_provider ON sources (provider_id);
