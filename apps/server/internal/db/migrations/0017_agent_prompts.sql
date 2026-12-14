-- Each agent can carry its own instructions and replace the default system prompt and context template.
ALTER TABLE ai_providers ADD COLUMN instructions TEXT NOT NULL DEFAULT '';
ALTER TABLE ai_providers ADD COLUMN system_prompt TEXT NOT NULL DEFAULT '';
ALTER TABLE ai_providers ADD COLUMN context_template TEXT NOT NULL DEFAULT '';
