-- The agent of the source that made a task or fact, kept when that source is deleted, so the item stays in that
-- agent's lane instead of passing for hand-made. 0 means that agent was deleted too, and no agent sees the item.
ALTER TABLE tasks ADD COLUMN agent_id INTEGER;
ALTER TABLE memory_facts ADD COLUMN agent_id INTEGER;
