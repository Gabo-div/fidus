package integrations

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"time"
)

// The circuit breaker pauses an integration that behaves like a broken one. Only the owner resumes it.
const (
	maxStreak    = 20
	maxFailures  = 10
	maxStrikes   = 20
	strikeWindow = 10 * time.Minute

	pausedStreak   = "It sent 20 messages to one chat with nobody writing there"
	pausedFailures = "10 sends in a row failed"
	pausedStrikes  = "It kept asking for what it was not granted"
)

// strike counts a call to what was not granted. It is kept in memory: the log holds one a minute at most.
func (s *Store) strike(ctx context.Context, integrationID int64) error {
	at := s.now()
	s.mu.Lock()
	recent := slices.DeleteFunc(s.strikes[integrationID], func(then time.Time) bool { return at.Sub(then) >= strikeWindow })
	recent = append(recent, at)
	s.strikes[integrationID] = recent
	s.mu.Unlock()
	if len(recent) < maxStrikes {
		return nil
	}
	return s.Pause(ctx, integrationID, pausedStrikes)
}

// strike counts a refusal of what was not granted; other refusals are not a sign of a broken program.
func (g *Gate) strike(ctx context.Context, integrationID int64, refused Reason) {
	if refused != "capability" && refused != "chat_not_granted" {
		return
	}
	// The call is refused either way.
	if err := g.store.strike(context.WithoutCancel(ctx), integrationID); err != nil {
		slog.Warn("integrations: pause", "integration", integrationID, "err", err)
	}
}

// answered ends the streaks of a chat where a person wrote.
func (s *Store) answered(ctx context.Context, sourceID int64, chatRef string) error {
	// Looked up first: most messages are in chats nothing was sent to, and must not cost a write.
	var running bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM integration_streaks WHERE source_id = ? AND chat_ref = ?)`,
		sourceID, chatRef).Scan(&running); err != nil || !running {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM integration_streaks WHERE source_id = ? AND chat_ref = ?`, sourceID, chatRef)
	return err
}

// delivered counts a message that went out, or may have. Only a known success ends a run of failures.
func (s *Store) delivered(ctx context.Context, integrationID, sourceID int64, chatRef string, known bool) error {
	if known {
		if _, err := s.db.ExecContext(ctx, `UPDATE integrations SET failures = 0 WHERE id = ?`, integrationID); err != nil {
			return err
		}
	}
	var streak int
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO integration_streaks (integration_id, source_id, chat_ref, sends)
		SELECT id, ?, ?, 1 FROM integrations WHERE id = ?
		ON CONFLICT (integration_id, source_id, chat_ref) DO UPDATE SET sends = sends + 1
		RETURNING sends`, sourceID, chatRef, integrationID).Scan(&streak)
	// The integration or the source went while the message was on its way.
	if errors.Is(err, sql.ErrNoRows) || (err == nil && streak < maxStreak) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.Pause(ctx, integrationID, pausedStreak)
}

// undelivered counts a send the platform did not take.
func (s *Store) undelivered(ctx context.Context, integrationID int64) error {
	var failures int
	err := s.db.QueryRowContext(ctx, `UPDATE integrations SET failures = failures + 1 WHERE id = ? RETURNING failures`,
		integrationID).Scan(&failures)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && failures < maxFailures) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.Pause(ctx, integrationID, pausedFailures)
}
