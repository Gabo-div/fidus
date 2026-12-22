-- Each row lets one outside agent read Fidus through MCP. Only the SHA-256 of the secret is kept.
CREATE TABLE mcp_tokens (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    token_hash BLOB NOT NULL UNIQUE,
    -- NULL means the token sees everything; otherwise it sees this agent's lane.
    provider_id INTEGER REFERENCES ai_providers (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    last_used_at INTEGER
) STRICT;
