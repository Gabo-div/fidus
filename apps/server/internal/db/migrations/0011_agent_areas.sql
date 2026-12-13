-- Areas belong to agents now: an agent picks one of its areas for each suggestion, and a hand-made task or fact
-- is shown only to the agents that own its area. A source's old area moves to the agent it was routed to.
CREATE TABLE agent_areas (
    provider_id INTEGER NOT NULL REFERENCES ai_providers (id) ON DELETE CASCADE,
    area TEXT NOT NULL CHECK (length(area) BETWEEN 1 AND 100),
    PRIMARY KEY (provider_id, area)
) STRICT;

INSERT OR IGNORE INTO agent_areas (provider_id, area)
SELECT DISTINCT provider_id, area FROM sources WHERE provider_id IS NOT NULL AND area != '';

ALTER TABLE sources DROP COLUMN area;
