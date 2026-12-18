-- What the owner discarded from each agent, with why when they said, so the agent stops proposing the same kind of
-- thing. task_id only links a reason given right after discarding; the task itself is gone.
CREATE TABLE discards (
    id INTEGER PRIMARY KEY,
    provider_id INTEGER NOT NULL REFERENCES ai_providers (id) ON DELETE CASCADE,
    task_id INTEGER NOT NULL,
    title TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '' CHECK (reason IN ('', 'not_mine', 'noise', 'done', 'duplicate')),
    note TEXT NOT NULL DEFAULT '' CHECK (length(note) <= 300),
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX discards_provider ON discards (provider_id, created_at DESC, id DESC);
