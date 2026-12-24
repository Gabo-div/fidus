-- What waits for each integration to fetch it, and what it was told the owner's ids are.
CREATE TABLE integration_events (
    -- The order of the queue; never reused.
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    integration_id INTEGER NOT NULL REFERENCES integrations (id) ON DELETE CASCADE,
    grant_id INTEGER REFERENCES integration_grants (id) ON DELETE CASCADE,
    source_id INTEGER REFERENCES sources (id) ON DELETE CASCADE,
    type TEXT NOT NULL CHECK (type IN ('command', 'message', 'gap')),
    by_owner INTEGER NOT NULL DEFAULT 0 CHECK (by_owner IN (0, 1)),
    chat_ref TEXT NOT NULL DEFAULT '',
    message_id TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'handed', 'taken', 'dropped')),
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    -- The number it was handed out under; a cursor acknowledges up to that of the event it names.
    handout INTEGER,
    -- Sealed; gone once the event is dropped or expired.
    payload BLOB
) STRICT;
CREATE UNIQUE INDEX integration_events_message ON integration_events (integration_id, source_id, chat_ref, message_id)
    WHERE type <> 'gap';
CREATE INDEX integration_events_queue ON integration_events (integration_id, state, id);
-- For tidying, which runs at most polls and publishes.
CREATE INDEX integration_events_age ON integration_events (created_at);
CREATE INDEX integration_events_expiry ON integration_events (expires_at) WHERE state IN ('queued', 'handed');

-- The last hand-out number of this integration, kept here because the events that had one get deleted.
ALTER TABLE integrations ADD COLUMN last_handout INTEGER NOT NULL DEFAULT 0;

CREATE TABLE integration_refs (
    public_id TEXT NOT NULL PRIMARY KEY,
    integration_id INTEGER NOT NULL REFERENCES integrations (id) ON DELETE CASCADE,
    source_id INTEGER NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    ref TEXT NOT NULL,
    UNIQUE (integration_id, source_id, kind, ref)
) STRICT;
