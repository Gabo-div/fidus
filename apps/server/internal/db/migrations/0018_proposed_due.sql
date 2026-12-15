-- An agent can propose a new date for a task; it waits here until the owner accepts or dismisses it.
ALTER TABLE tasks ADD COLUMN proposed_due_at INTEGER;
