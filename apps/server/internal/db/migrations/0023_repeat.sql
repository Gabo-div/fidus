-- A task may repeat. repeat_anchor is the date the repeat counts from, so a monthly task on the 31st comes back on the
-- 31st after a shorter month.
ALTER TABLE tasks ADD COLUMN repeat_every TEXT CHECK (repeat_every IN ('daily', 'weekly', 'monthly', 'yearly'));
ALTER TABLE tasks ADD COLUMN repeat_anchor INTEGER;
