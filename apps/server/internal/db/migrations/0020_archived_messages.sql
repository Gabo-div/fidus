-- Messages a source read are kept, sealed, for archive_days so its agent can search them in a chat; 0 keeps none.
ALTER TABLE sources ADD COLUMN archive_days INTEGER NOT NULL DEFAULT 30 CHECK (archive_days BETWEEN 0 AND 365);

CREATE TABLE archived_messages (
    id INTEGER PRIMARY KEY,
    source_id INTEGER NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    external_id TEXT NOT NULL,
    sent_at INTEGER NOT NULL,
    sealed BLOB NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (source_id, external_id)
) STRICT;
CREATE INDEX archived_messages_source_sent ON archived_messages (source_id, sent_at);
