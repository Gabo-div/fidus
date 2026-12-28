package sources

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strconv"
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

// ForgetAccount takes from a source, on the caller's transaction, what belonged to the account that was on it:
// its chats and the owner's choices about them, its place in the reading, and what integrations were granted,
// had waiting and sent there. An empty block list would read every chat, so it then reads none until the owner
// picks them again. Whoever calls it tells OnStop once it is stored.
func ForgetAccount(ctx context.Context, tx *sql.Tx, at time.Time, id int64, reason string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM source_chats WHERE source_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sources SET filter_mode = ? WHERE id = ? AND filter_mode = ?`, FilterAllow, id, FilterBlock); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sources SET cursor = '' WHERE id = ?`, id); err != nil {
		return err
	}
	if err := logGrantsRemoved(ctx, tx, at, id, reason); err != nil {
		return err
	}
	if err := dropRemoved(ctx, tx, at, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM integration_grants WHERE source_id = ?`, id); err != nil {
		return err
	}
	// What integrations sent from the old account is not theirs to edit on this one, where an id may be
	// another message.
	if _, err := tx.ExecContext(ctx, `DELETE FROM integration_messages WHERE source_id = ?`, id); err != nil {
		return err
	}
	// The ids programs know this source and its chats by would say that the two accounts are one.
	_, err := tx.ExecContext(ctx, `DELETE FROM integration_refs WHERE source_id = ?`, id)
	return err
}

// ForgetBotOwner takes from the bot accounts matched by which, a condition on integration_bots, who their owner
// is, the grant on that private chat and what the owner had asked for that still waits. integrations calls it when
// someone else presses Start, and auth when Fidus gets another owner.
//
//nolint:gosec // which is always a constant of the callers
func ForgetBotOwner(ctx context.Context, tx *sql.Tx, at time.Time, which string, args ...any) error {
	rows, err := tx.QueryContext(ctx, `SELECT source_id, owner_id FROM integration_bots WHERE `+which, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	owners := map[int64]int64{}
	for rows.Next() {
		var source, owner int64
		if err := rows.Scan(&source, &owner); err != nil {
			return err
		}
		owners[source] = owner
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for source, owner := range owners {
		if owner != 0 {
			if err := forgetChat(ctx, tx, at, source, "user:"+strconv.FormatInt(owner, 10)); err != nil {
				return err
			}
		}
		if err := ClearBotOwner(ctx, tx, source); err != nil {
			return err
		}
	}
	return nil
}

// ClearBotOwner leaves the bot on this account with no owner and no code to press Start with.
func ClearBotOwner(ctx context.Context, tx *sql.Tx, source int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE integration_bots SET owner_id = 0, owner_name = '', start_hash = NULL,
		start_expires = NULL WHERE source_id = ?`, source)
	return err
}

// forgetChat takes a bot's former owner, known by ref, out of its grants: their private chat and their place
// among the chosen people. It also drops the events they sent that wait.
func forgetChat(ctx context.Context, tx *sql.Tx, at time.Time, source int64, ref string) error {
	// A grant that loses a chat or a person is narrowed, or gone: what waits for the owner ends as when the owner
	// does that.
	if err := DropAsked(ctx, tx, at, notAllowed, `integration_id IN (SELECT g.integration_id FROM integration_grants g
			WHERE g.source_id = ? AND (EXISTS (SELECT 1 FROM integration_grant_chats c WHERE c.grant_id = g.id AND c.chat_ref = ?)
				OR EXISTS (SELECT 1 FROM integration_grant_people p WHERE p.grant_id = g.id AND p.sender_ref = ?)))
		AND (kind = 'confirmation' OR message_row IN (SELECT id FROM integration_messages WHERE source_id = ?))`,
		source, ref, ref, source); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM integration_grant_people
		WHERE sender_ref = ? AND grant_id IN (SELECT id FROM integration_grants WHERE source_id = ?)`, ref, source); err != nil {
		return err
	}
	// With nobody left to choose, the commands are the owner's alone.
	if _, err := tx.ExecContext(ctx, `UPDATE integration_grants SET commands_from = 'owner'
		WHERE source_id = ? AND commands_from = 'people' AND id NOT IN (SELECT grant_id FROM integration_grant_people)`, source); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM integration_grant_chats
		WHERE chat_ref = ? AND grant_id IN (SELECT id FROM integration_grants WHERE source_id = ?)`, ref, source); err != nil {
		return err
	}
	// A grant covers at least one chat.
	const empty = `source_id = ? AND NOT all_chats AND id NOT IN (SELECT grant_id FROM integration_grant_chats)`
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO integration_log (at, integration_id, integration_name, source_id, action, result, reason)
		SELECT ?, i.id, i.name, g.source_id, 'grant_removed', 'ok', 'the owner of the bot changed'
		FROM integration_grants g JOIN integrations i ON i.id = g.integration_id
		WHERE g.id IN (SELECT id FROM integration_grants WHERE `+empty+`)`, at.Unix(), source); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM integration_grants WHERE `+empty, source); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE integration_events SET state = 'dropped', payload = NULL
		WHERE source_id = ? AND by_owner AND state IN ('queued', 'handed')`, source)
	return err
}

// logGrantsRemoved notes what each integration is about to lose with the source, on the caller's transaction.
func logGrantsRemoved(ctx context.Context, tx *sql.Tx, at time.Time, id int64, reason string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO integration_log (at, integration_id, integration_name, source_id, action, result, reason)
		SELECT ?, i.id, i.name, g.source_id, 'grant_removed', 'ok', ?
		FROM integration_grants g JOIN integrations i ON i.id = g.integration_id WHERE g.source_id = ?`,
		at.Unix(), reason, id)
	return err
}

// notAllowed is how what waits ends when the grant behind it goes.
var notAllowed = Dropped{State: "expired", Told: "this is no longer allowed", Result: "expired", Why: "capability"}

// dropRemoved ends what waits on the grants that are about to go with the source or its account: the messages
// held for it, and the confirmations of its integrations, which name no account.
func dropRemoved(ctx context.Context, tx *sql.Tx, at time.Time, id int64) error {
	return DropAsked(ctx, tx, at, notAllowed,
		`(kind = 'confirmation' AND integration_id IN (SELECT integration_id FROM integration_grants WHERE source_id = ?))
			OR message_row IN (SELECT id FROM integration_messages WHERE source_id = ?)`, id, id)
}

// OnStop has told called once a source is turned off, disconnected, moved to another account or deleted through
// this store, after the change is stored, and when Stopped is called. forget ends that, and ends nothing else that was asked for.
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

// Stopped tells whoever asked with OnStop that an account stopped. It is for a change made outside this store, such
// as removing an integration's bot, once it is stored.
func (s *Store) Stopped() {
	s.mu.Lock()
	watchers := slices.Collect(maps.Keys(s.watchers))
	s.mu.Unlock()
	// Outside the lock: one that is told may use the store.
	for _, told := range watchers {
		(*told)()
	}
}
