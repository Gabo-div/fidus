-- The account a source had before it was disconnected, so linking a different one can drop the old account's chats.
ALTER TABLE sources ADD COLUMN previous_account TEXT NOT NULL DEFAULT '';
