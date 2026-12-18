-- The last call an agent failed, kept until it answers again, so Health can tell the agent from its sources.
ALTER TABLE ai_providers ADD COLUMN last_error TEXT NOT NULL DEFAULT '';
ALTER TABLE ai_providers ADD COLUMN last_error_status INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ai_providers ADD COLUMN last_error_at INTEGER;
