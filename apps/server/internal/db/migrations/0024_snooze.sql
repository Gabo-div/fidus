-- The owner can hide a task until a date; it comes back on its own once the date passes.
ALTER TABLE tasks ADD COLUMN snoozed_until INTEGER;
