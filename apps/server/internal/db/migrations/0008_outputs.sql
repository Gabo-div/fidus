CREATE TABLE outputs (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('telegram')),
    enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    times TEXT NOT NULL,
    days TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'connected', 'error')),
    account TEXT NOT NULL DEFAULT '',
    credentials BLOB,
    link_code TEXT NOT NULL DEFAULT '',
    update_offset INTEGER NOT NULL DEFAULT 0,
    last_sent_at INTEGER,
    last_error TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    CHECK (enabled = 0 OR status != 'pending')
) STRICT;

-- Notices already sent to the outputs (alerts, reminders), so each goes out once.
CREATE TABLE output_notices (
    kind TEXT NOT NULL,
    ref TEXT NOT NULL,
    at INTEGER NOT NULL,
    PRIMARY KEY (kind, ref)
) STRICT;

CREATE TABLE output_state (
    key TEXT PRIMARY KEY,
    value INTEGER NOT NULL
) STRICT;

-- Pages already brought in from Notion, so running the import again adds nothing twice.
CREATE TABLE import_keys (
    key TEXT PRIMARY KEY
) STRICT;
