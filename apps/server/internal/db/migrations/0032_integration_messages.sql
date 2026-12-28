-- What integrations send. It is also how Fidus knows its own sends when the platform returns them.
CREATE TABLE integration_messages (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    -- Kept without its integration: a message must still be recognised after it is gone.
    integration_id INTEGER REFERENCES integrations (id) ON DELETE SET NULL,
    source_id INTEGER NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    chat_ref TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('waiting_approval', 'queued', 'sending', 'sent', 'failed', 'unknown')),
    reason TEXT NOT NULL DEFAULT '',
    -- The id it goes out with, and the one the message got; where the platform fixes it they are the same.
    send_id TEXT NOT NULL DEFAULT '',
    message_id TEXT,
    -- The id was told by the text of a returning message: enough to keep it out, not to edit or delete.
    guessed INTEGER NOT NULL DEFAULT 0 CHECK (guessed IN (0, 1)),
    -- A second id told by the text: the first may have been a message the owner typed.
    second_id TEXT,
    -- The kind its file comes back as; '' without one.
    file_kind TEXT NOT NULL DEFAULT '',
    entry_id INTEGER,
    -- Sealed; gone ten minutes after it is settled.
    content BLOB,
    -- Sealed digest of the request, to tell a key used again for something else.
    fingerprint BLOB,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (integration_id, idempotency_key)
) STRICT;
CREATE INDEX integration_messages_message ON integration_messages (source_id, message_id);
CREATE INDEX integration_messages_second ON integration_messages (source_id, second_id) WHERE second_id IS NOT NULL;
CREATE INDEX integration_messages_send ON integration_messages (source_id, send_id);
CREATE INDEX integration_messages_age ON integration_messages (created_at);
CREATE INDEX integration_messages_content ON integration_messages (updated_at) WHERE content IS NOT NULL;

-- Messages sent to a chat since a person last wrote there.
CREATE TABLE integration_streaks (
    integration_id INTEGER NOT NULL REFERENCES integrations (id) ON DELETE CASCADE,
    source_id INTEGER NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    chat_ref TEXT NOT NULL,
    sends INTEGER NOT NULL,
    PRIMARY KEY (integration_id, source_id, chat_ref)
) STRICT;
-- For the person writing, which clears the chat for every integration.
CREATE INDEX integration_streaks_chat ON integration_streaks (source_id, chat_ref);

-- Sends that failed in a row.
ALTER TABLE integrations ADD COLUMN failures INTEGER NOT NULL DEFAULT 0;
