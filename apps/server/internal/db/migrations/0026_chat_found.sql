-- The kept messages each read in a chat found, so a reply can show the ones it cites as cards. Only the reference is
-- kept: the message stays sealed in the archive and its card goes when the archive lets it go.
CREATE TABLE chat_found (
    message_id INTEGER NOT NULL REFERENCES chat_messages (id) ON DELETE CASCADE,
    archive_id INTEGER NOT NULL REFERENCES archived_messages (id) ON DELETE CASCADE,
    PRIMARY KEY (message_id, archive_id)
) STRICT;
