-- The pictures the owner attaches to a chat message, so the agent sees them on later turns and the app shows them.
CREATE TABLE chat_images (
    id INTEGER PRIMARY KEY,
    message_id INTEGER NOT NULL REFERENCES chat_messages (id) ON DELETE CASCADE,
    mime TEXT NOT NULL,
    data BLOB NOT NULL
) STRICT;

CREATE INDEX chat_images_message ON chat_images (message_id, id);
