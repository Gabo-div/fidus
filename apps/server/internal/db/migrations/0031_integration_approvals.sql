-- What waits for the owner's click: a message a program may not send unasked, or something it wants to do elsewhere.
CREATE TABLE integration_approvals (
    -- Never reused: a click on one request must never reach another.
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    integration_id INTEGER NOT NULL REFERENCES integrations (id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('send', 'confirmation')),
    -- The held message; NULL for a confirmation.
    message_row INTEGER REFERENCES integration_messages (id) ON DELETE CASCADE,
    -- The sealed description of a confirmation, gone ten minutes after it is decided; NULL for a send.
    content BLOB,
    state TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'approved', 'rejected', 'expired', 'used')),
    asked_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    decided_at INTEGER
) STRICT;
CREATE INDEX integration_approvals_waiting ON integration_approvals (integration_id) WHERE state = 'waiting';
CREATE INDEX integration_approvals_message ON integration_approvals (message_row) WHERE message_row IS NOT NULL;

-- Requests the owner refused in a row.
ALTER TABLE integrations ADD COLUMN rejections INTEGER NOT NULL DEFAULT 0;

-- Set on a message the owner approved: requests go after a day, and its words must stay the approved ones.
ALTER TABLE integration_messages ADD COLUMN approved INTEGER NOT NULL DEFAULT 0 CHECK (approved IN (0, 1));
-- When its sending began, NULL until it does: nothing sent before that can be it.
ALTER TABLE integration_messages ADD COLUMN began_at INTEGER;
