-- likely_done: an agent thinks the task was finished; only the owner moves it to done or back to previous_status.
CREATE TABLE tasks_new (
    id INTEGER PRIMARY KEY,
    title TEXT NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('review', 'todo', 'doing', 'waiting', 'likely_done', 'done')),
    previous_status TEXT CHECK (previous_status IN ('todo', 'doing', 'waiting')),
    area TEXT NOT NULL DEFAULT '',
    priority TEXT NOT NULL DEFAULT '' CHECK (priority IN ('', 'low', 'medium', 'high')),
    due_at INTEGER,
    position REAL NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    source_id INTEGER REFERENCES sources (id) ON DELETE SET NULL
) STRICT;
INSERT INTO tasks_new (id, title, notes, status, area, priority, due_at, position, created_at, updated_at, source_id)
    SELECT id, title, notes, status, area, priority, due_at, position, created_at, updated_at, source_id FROM tasks;
DROP TABLE tasks;
ALTER TABLE tasks_new RENAME TO tasks;
CREATE INDEX tasks_column ON tasks (status, position);
CREATE INDEX tasks_source ON tasks (source_id);

CREATE TABLE activity_new (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('task_proposed', 'task_created', 'task_accepted', 'task_discarded', 'task_moved', 'task_updated', 'fact_proposed', 'fact_confirmed')),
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

CREATE TABLE source_chats_new (
    source_id INTEGER NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    ref TEXT NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('person', 'group', 'channel')),
    selected INTEGER NOT NULL DEFAULT 0 CHECK (selected IN (0, 1)),
    last_message_at INTEGER,
    PRIMARY KEY (source_id, ref)
) STRICT;
INSERT INTO source_chats_new SELECT source_id, ref, name, kind, selected, last_message_at FROM source_chats;
DROP TABLE source_chats;
ALTER TABLE source_chats_new RENAME TO source_chats;

-- A proposed fact that merges others; confirming it deletes the facts it replaces.
CREATE TABLE fact_replaces (
    fact_id INTEGER NOT NULL REFERENCES memory_facts (id) ON DELETE CASCADE,
    replaces_id INTEGER NOT NULL REFERENCES memory_facts (id) ON DELETE CASCADE,
    PRIMARY KEY (fact_id, replaces_id)
) STRICT;

CREATE TABLE compactions (
    provider_id INTEGER PRIMARY KEY REFERENCES ai_providers (id) ON DELETE CASCADE,
    ran_at INTEGER NOT NULL
) STRICT;

-- Situations the owner switches on and off (a support rotation, a trip, exams); active ones are told to the agents.
CREATE TABLE modes (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL COLLATE NOCASE UNIQUE,
    instructions TEXT NOT NULL,
    active INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0, 1)),
    provider_id INTEGER REFERENCES ai_providers (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;
