-- Opt-in per-token send permissions for WhatsApp and Telegram, scoped to an immutable chat allowlist chosen at creation.
ALTER TABLE mcp_tokens ADD COLUMN allow_whatsapp_send INTEGER NOT NULL DEFAULT 0 CHECK (allow_whatsapp_send IN (0, 1));
ALTER TABLE mcp_tokens ADD COLUMN allow_telegram_send INTEGER NOT NULL DEFAULT 0 CHECK (allow_telegram_send IN (0, 1));

CREATE TABLE mcp_token_write_chats (
    id INTEGER PRIMARY KEY,
    token_id INTEGER NOT NULL REFERENCES mcp_tokens (id) ON DELETE CASCADE,
    source_id INTEGER NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    chat_ref TEXT NOT NULL,
    UNIQUE (token_id, source_id, chat_ref)
) STRICT;
CREATE INDEX mcp_token_write_chats_token ON mcp_token_write_chats (token_id);

CREATE TABLE activity_new (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('task_proposed', 'task_created', 'task_accepted', 'task_auto_accepted', 'task_discarded', 'task_moved', 'task_updated', 'fact_proposed', 'fact_confirmed', 'mcp_message_sent')),
    subject TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT '',
    task_id INTEGER REFERENCES tasks (id) ON DELETE SET NULL,
    fact_id INTEGER REFERENCES memory_facts (id) ON DELETE SET NULL,
    source_id INTEGER REFERENCES sources (id) ON DELETE SET NULL
) STRICT;
INSERT INTO activity_new SELECT id, at, kind, subject, detail, task_id, fact_id, source_id FROM activity;
DROP TABLE activity;
ALTER TABLE activity_new RENAME TO activity;
CREATE INDEX activity_at ON activity (at);
CREATE INDEX activity_task ON activity (task_id);
