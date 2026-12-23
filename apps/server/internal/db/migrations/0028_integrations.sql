-- Outside programs that may use the owner's sources. Each one reaches only what its grants say.
CREATE TABLE integrations (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    manifest TEXT NOT NULL,
    -- What the program asked for since; it changes nothing until the owner approves it.
    pending_manifest TEXT,
    rejected_manifest TEXT,
    paused INTEGER NOT NULL DEFAULT 0 CHECK (paused IN (0, 1)),
    pause_reason TEXT NOT NULL DEFAULT '',
    per_minute INTEGER NOT NULL DEFAULT 20 CHECK (per_minute BETWEEN 1 AND 60),
    per_day INTEGER NOT NULL DEFAULT 500 CHECK (per_day BETWEEN 1 AND 5000),
    per_chat_minute INTEGER NOT NULL DEFAULT 10 CHECK (per_chat_minute BETWEEN 1 AND 30),
    new_chats_per_hour INTEGER NOT NULL DEFAULT 5 CHECK (new_chats_per_hour BETWEEN 0 AND 20),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE integration_keys (
    id INTEGER PRIMARY KEY,
    integration_id INTEGER NOT NULL REFERENCES integrations (id) ON DELETE CASCADE,
    key_hash BLOB NOT NULL UNIQUE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER,
    last_used_at INTEGER
) STRICT;

CREATE TABLE integration_grants (
    id INTEGER PRIMARY KEY,
    integration_id INTEGER NOT NULL REFERENCES integrations (id) ON DELETE CASCADE,
    source_id INTEGER NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    all_chats INTEGER NOT NULL DEFAULT 0 CHECK (all_chats IN (0, 1)),
    capabilities TEXT NOT NULL,
    commands_from TEXT NOT NULL DEFAULT 'owner' CHECK (commands_from IN ('owner', 'people', 'anyone')),
    ask_first INTEGER NOT NULL DEFAULT 1 CHECK (ask_first IN (0, 1)),
    UNIQUE (integration_id, source_id)
) STRICT;
CREATE INDEX integration_grants_source ON integration_grants (source_id);

CREATE TABLE integration_grant_chats (
    grant_id INTEGER NOT NULL REFERENCES integration_grants (id) ON DELETE CASCADE,
    chat_ref TEXT NOT NULL,
    PRIMARY KEY (grant_id, chat_ref)
) STRICT;

CREATE TABLE integration_grant_people (
    grant_id INTEGER NOT NULL REFERENCES integration_grants (id) ON DELETE CASCADE,
    sender_ref TEXT NOT NULL,
    PRIMARY KEY (grant_id, sender_ref)
) STRICT;

-- Outlives the integration and the source, so the name is kept too. Never holds message text.
CREATE TABLE integration_log (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    integration_id INTEGER REFERENCES integrations (id) ON DELETE SET NULL,
    integration_name TEXT NOT NULL,
    source_id INTEGER REFERENCES sources (id) ON DELETE SET NULL,
    chat_ref TEXT NOT NULL DEFAULT '',
    chat_name TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    result TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX integration_log_at ON integration_log (at);
CREATE INDEX integration_log_sends ON integration_log (source_id, action, at);
-- Send limits are counted from this one. Refused calls never count and can pile up, so they stay out.
CREATE INDEX integration_log_counted ON integration_log (action, at) WHERE result <> 'refused';

CREATE TABLE integration_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    paused INTEGER NOT NULL DEFAULT 0 CHECK (paused IN (0, 1))
) STRICT;
INSERT INTO integration_settings (id) VALUES (1);
