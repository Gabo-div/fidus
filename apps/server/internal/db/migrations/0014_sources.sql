-- A stable id for the connected account (Telegram's user id), so a changed username is still the same account.
ALTER TABLE sources ADD COLUMN account_id TEXT NOT NULL DEFAULT '';
ALTER TABLE sources ADD COLUMN previous_account_id TEXT NOT NULL DEFAULT '';
