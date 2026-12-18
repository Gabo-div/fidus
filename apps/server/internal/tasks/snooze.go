package tasks

import (
	"context"
	"errors"
	"time"
)

var (
	ErrCannotSnooze = errors.New("tasks: only proposals and open tasks can be snoozed")
	ErrSnoozeInPast = errors.New("tasks: snooze must end in the future")
)

// Snooze hides a proposal or an open task until the given time; nil wakes it now. Moving the task, accepting it, or an
// agent reading that it is done also wakes it.
func (s *Store) Snooze(ctx context.Context, id int64, until *time.Time) (Task, error) {
	t, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if t.Status == StatusDone || t.Status == StatusLikelyDone {
		return Task{}, ErrCannotSnooze
	}
	now := s.now()
	if until != nil && !until.After(now) {
		return Task{}, ErrSnoozeInPast
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE tasks SET snoozed_until = ?, updated_at = ? WHERE id = ?`, dueValue(until), now.Unix(), id); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}
