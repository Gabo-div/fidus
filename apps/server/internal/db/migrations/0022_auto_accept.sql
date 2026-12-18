-- An agent rates how sure it is of each task. When the owner sets a threshold, tasks at or above it skip review and
-- start in To do, marked as auto-accepted until the owner moves or edits them.
CREATE TABLE review_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    auto_accept INTEGER CHECK (auto_accept IS NULL OR auto_accept BETWEEN 50 AND 100)
) STRICT;
INSERT INTO review_settings (id) VALUES (1);

ALTER TABLE tasks ADD COLUMN confidence INTEGER CHECK (confidence IS NULL OR confidence BETWEEN 0 AND 100);
ALTER TABLE tasks ADD COLUMN auto_accepted INTEGER NOT NULL DEFAULT 0 CHECK (auto_accepted IN (0, 1));

CREATE TABLE activity_new (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('task_proposed', 'task_created', 'task_accepted', 'task_auto_accepted', 'task_discarded', 'task_moved', 'task_updated', 'fact_proposed', 'fact_confirmed')),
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
