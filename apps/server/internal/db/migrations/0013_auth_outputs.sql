-- Replacing the owner bumps the generation, so a sign-in checked against the old owner cannot open a session.
ALTER TABLE owner ADD COLUMN generation INTEGER NOT NULL DEFAULT 0;

-- Start codes are now stored sealed; a pending output gets a new one the next time its link is shown.
UPDATE outputs SET link_code = '';
