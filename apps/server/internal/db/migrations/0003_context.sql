ALTER TABLE tasks ADD COLUMN source_id INTEGER REFERENCES sources (id) ON DELETE SET NULL;
ALTER TABLE memory_facts ADD COLUMN source_id INTEGER REFERENCES sources (id) ON DELETE SET NULL;

ALTER TABLE sources ADD COLUMN filter_mode TEXT NOT NULL DEFAULT 'all' CHECK (filter_mode IN ('all', 'allow', 'block'));
ALTER TABLE sources ADD COLUMN status TEXT NOT NULL DEFAULT 'disconnected' CHECK (status IN ('disconnected', 'connected', 'error'));
ALTER TABLE sources ADD COLUMN last_read_at INTEGER;

CREATE TABLE source_chats (
    source_id INTEGER NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    ref TEXT NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('person', 'group')),
    selected INTEGER NOT NULL DEFAULT 0 CHECK (selected IN (0, 1)),
    last_message_at INTEGER,
    PRIMARY KEY (source_id, ref)
) STRICT;

CREATE TABLE task_context (
    id INTEGER PRIMARY KEY,
    task_id INTEGER NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    source_id INTEGER REFERENCES sources (id) ON DELETE SET NULL,
    kind TEXT NOT NULL CHECK (kind IN ('email', 'message')),
    author TEXT NOT NULL DEFAULT '',
    subject TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL,
    link TEXT NOT NULL DEFAULT '',
    sent_at INTEGER NOT NULL
) STRICT;

CREATE TABLE activity (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('task_proposed', 'task_created', 'task_accepted', 'task_discarded', 'task_moved', 'fact_proposed', 'fact_confirmed')),
    subject TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT '',
    task_id INTEGER REFERENCES tasks (id) ON DELETE SET NULL,
    fact_id INTEGER REFERENCES memory_facts (id) ON DELETE SET NULL,
    source_id INTEGER REFERENCES sources (id) ON DELETE SET NULL
) STRICT;

CREATE INDEX tasks_source ON tasks (source_id);
CREATE INDEX memory_facts_source ON memory_facts (source_id);
CREATE INDEX task_context_task ON task_context (task_id);
CREATE INDEX activity_at ON activity (at);
