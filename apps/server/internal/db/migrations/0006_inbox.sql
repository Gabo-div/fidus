CREATE TABLE inbox (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id INTEGER NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    payload TEXT NOT NULL,
    received_at INTEGER NOT NULL
) STRICT;

CREATE INDEX inbox_source ON inbox (source_id, id);
