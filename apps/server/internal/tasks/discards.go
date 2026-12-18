package tasks

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	// MaxDiscards is how many discards each agent keeps; older ones are let go.
	MaxDiscards = 50
	// ExplainWindow is how long after discarding the owner can still say why.
	ExplainWindow = 10 * time.Minute
	MaxNoteLen    = 300
)

var ErrBadReason = errors.New("tasks: unknown discard reason")

// remember keeps a discarded proposal for the agent whose lane it was in; one no agent proposed teaches nothing.
func remember(ctx context.Context, tx *sql.Tx, t Task, now time.Time) error {
	var agent sql.NullInt64
	switch {
	case t.SourceID != nil:
		if err := tx.QueryRowContext(ctx, `SELECT provider_id FROM sources WHERE id = ?`, *t.SourceID).Scan(&agent); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	case t.AgentID != nil:
		agent = sql.NullInt64{Int64: *t.AgentID, Valid: true}
	}
	if !agent.Valid {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO discards (provider_id, task_id, title, created_at) VALUES (?, ?, ?, ?)`,
		agent.Int64, t.ID, t.Title, now.Unix()); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM discards WHERE provider_id = ? AND id NOT IN (
		SELECT id FROM discards WHERE provider_id = ? ORDER BY created_at DESC, id DESC LIMIT ?)`, agent.Int64, agent.Int64, MaxDiscards)
	return err
}

func validReason(r Reason) bool {
	switch r {
	case ReasonNone, ReasonNotMine, ReasonNoise, ReasonDone, ReasonDuplicate:
		return true
	}
	return false
}

// Explain records why the owner discarded a task, only shortly after discarding it, since task ids can be reused.
func (s *Store) Explain(ctx context.Context, taskID int64, r Reason, note string) error {
	if !validReason(r) {
		return ErrBadReason
	}
	note = strings.TrimSpace(note)
	if r := []rune(note); len(r) > MaxNoteLen {
		note = string(r[:MaxNoteLen])
	}
	res, err := s.db.ExecContext(ctx, `UPDATE discards SET reason = ?, note = ? WHERE id = (
		SELECT id FROM discards WHERE task_id = ? AND created_at >= ? ORDER BY created_at DESC, id DESC LIMIT 1)`,
		r, note, taskID, s.now().Add(-ExplainWindow).Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Discards are an agent's newest discards first.
func (s *Store) Discards(ctx context.Context, agentID int64, limit int) ([]Discarded, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, provider_id, title, reason, note, created_at FROM discards
		WHERE provider_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, agentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Discarded{}
	for rows.Next() {
		var d Discarded
		var at int64
		if err := rows.Scan(&d.ID, &d.AgentID, &d.Title, &d.Reason, &d.Note, &at); err != nil {
			return nil, err
		}
		d.CreatedAt = time.Unix(at, 0).UTC()
		out = append(out, d)
	}
	return out, rows.Err()
}

// Forget lets an agent stop learning from one discard.
func (s *Store) Forget(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM discards WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
