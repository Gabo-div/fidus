package tasks

import (
	"context"
	"errors"
)

const MinAutoAccept = 50

var ErrBadThreshold = errors.New("tasks: the threshold must be between 50 and 100")

// AutoAccept is the confidence at or above which an agent's task skips review; nil keeps every task for review.
func (s *Store) AutoAccept(ctx context.Context) (*int, error) {
	var at *int
	err := s.db.QueryRowContext(ctx, `SELECT auto_accept FROM review_settings WHERE id = 1`).Scan(&at)
	return at, err
}

func (s *Store) SetAutoAccept(ctx context.Context, at *int) error {
	if at != nil && (*at < MinAutoAccept || *at > 100) {
		return ErrBadThreshold
	}
	_, err := s.db.ExecContext(ctx, `UPDATE review_settings SET auto_accept = ? WHERE id = 1`, at)
	return err
}
