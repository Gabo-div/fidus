package sources

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"time"
)

// What integrations have waiting for the owner goes with a source that stops. The tables and states are those of
// integrations, which cannot be imported from here, so the rule is written here and integrations calls it too.

const (
	// FirstSend marks, in the reason of a send's log entry, one that started a chat. Why it was dropped follows it.
	FirstSend = "first"
	// OffReason is what a program is told of a message held for an account that stopped.
	OffReason = "the account is off or not connected"
)

// Dropped is how requests to the owner end.
type Dropped struct {
	State  string // of the request
	Told   string // the reason a program is given for a held message
	Result string // of the held message's log entry
	Why    string // what ended them, for the log: a refusal, "restart" or "shutdown"; "" when time did
}

// DropAsked ends, on the caller's transaction, the open requests matched by which, a condition on
// integration_approvals. The messages of the held ones fail. A confirmation gets its end in the log, as a held
// message has in its own entry.
//
//nolint:gosec // which is always a constant of the callers
func DropAsked(ctx context.Context, tx *sql.Tx, at time.Time, d Dropped, which string, args ...any) error {
	const open = `(state = 'waiting' OR (state = 'approved' AND kind = 'confirmation'))`
	// The owner's own no is logged by whoever takes it.
	if d.State == "expired" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO integration_log (at, integration_id, integration_name, action, result, reason)
			SELECT ?, i.id, i.name, 'confirmation', 'expired', ? FROM integration_approvals a
			JOIN integrations i ON i.id = a.integration_id
			WHERE a.id IN (SELECT id FROM integration_approvals WHERE kind = 'confirmation' AND `+open+` AND (`+which+`))`,
			append([]any{at.Unix(), d.Why}, args...)...); err != nil {
			return err
		}
	}
	held := `state = 'waiting_approval' AND id IN (SELECT message_row FROM integration_approvals
		WHERE state = 'waiting' AND kind = 'send' AND (` + which + `))`
	if _, err := tx.ExecContext(ctx, `UPDATE integration_log SET result = ?,
			reason = CASE WHEN ? = '' THEN reason WHEN reason = '`+FirstSend+`' THEN reason || ' ' || ? ELSE ? END
		WHERE result = 'reserved' AND id IN (SELECT entry_id FROM integration_messages WHERE `+held+`)`,
		append([]any{d.Result, d.Why, d.Why, d.Why}, args...)...); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE integration_messages SET state = 'failed', reason = ?, updated_at = ? WHERE `+held,
		append([]any{d.Told, at.Unix()}, args...)...); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE integration_approvals SET state = ?, decided_at = ? WHERE `+open+` AND (`+which+`)`,
		append([]any{d.State, at.Unix()}, args...)...)
	return err
}

// dropStopped drops what integrations have in waiting on a source that is stopping: its events, and the messages
// held for the owner's click.
func (s *Store) dropStopped(ctx context.Context, tx *sql.Tx, id int64) error {
	if err := dropEvents(ctx, tx, id); err != nil {
		return err
	}
	return DropAsked(ctx, tx, s.now(), Dropped{State: "expired", Told: OffReason, Result: "expired", Why: "source_off"},
		`message_row IN (SELECT id FROM integration_messages WHERE source_id = ?)`, id)
}

// dropRemoved ends what waits on the grants that are about to go with the source or its account: the messages
// held for it, and the confirmations of its integrations, which name no account.
func (s *Store) dropRemoved(ctx context.Context, tx *sql.Tx, id int64) error {
	return DropAsked(ctx, tx, s.now(),
		Dropped{State: "expired", Told: "this is no longer allowed", Result: "expired", Why: "capability"},
		`(kind = 'confirmation' AND integration_id IN (SELECT integration_id FROM integration_grants WHERE source_id = ?))
			OR message_row IN (SELECT id FROM integration_messages WHERE source_id = ?)`, id, id)
}

// OnStop has told called once a source is turned off, disconnected, moved to another account or deleted through
// this store, after the change is stored. forget ends that, and ends nothing else that was asked for.
func (s *Store) OnStop(told func()) (forget func()) {
	key := &told
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.watchers == nil {
		s.watchers = map[*func()]struct{}{}
	}
	s.watchers[key] = struct{}{}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.watchers, key)
	}
}

func (s *Store) stopped() {
	s.mu.Lock()
	watchers := slices.Collect(maps.Keys(s.watchers))
	s.mu.Unlock()
	// Outside the lock: one that is told may use the store.
	for _, told := range watchers {
		(*told)()
	}
}
