-- A conversation the owner settled leaves the main list until they write in it again, and seen_message_id is the last
-- agent answer the owner opened, so a newer one shows as unread. Answers already given count as seen.
ALTER TABLE conversations ADD COLUMN settled_at INTEGER;
ALTER TABLE conversations ADD COLUMN seen_message_id INTEGER NOT NULL DEFAULT 0;

UPDATE conversations SET seen_message_id = COALESCE(
    (SELECT MAX(id) FROM chat_messages WHERE conversation_id = conversations.id AND role = 'agent'), 0);
