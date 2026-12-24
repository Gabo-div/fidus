package integrations

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

const (
	logRetention = 90 * 24 * time.Hour
	maxLogPage   = 200
)

const (
	resultOK      = "ok"
	resultRefused = "refused"
	resultFailed  = "failed"
	// resultReserved is a send that has taken its place in the limits and not finished yet.
	resultReserved = "reserved"
	// The owner's part in a held send or a confirmation. A held send's own entry ends as rejected or expired.
	resultAsked    = "asked"
	resultApproved = "approved"
	resultRejected = "rejected"
	resultExpired  = "expired"
)

var (
	ErrResult      = errors.New("integrations: a send finishes as ok, failed, unknown, rejected or expired")
	ErrNotReserved = errors.New("integrations: no send is waiting for a result")
)

// record runs on the caller's transaction so the entry commits or rolls back with what it describes.
// Writing is also what prunes the log. It returns the id of the entry.
func record(ctx context.Context, tx *sql.Tx, at time.Time, e Entry) (int64, error) {
	// Times are kept in whole seconds. A send takes the next one, so that no window over sends ends early.
	stored := at
	if e.Result == resultReserved {
		stored = at.Add(time.Second - time.Nanosecond)
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO integration_log (at, integration_id, integration_name, source_id, chat_ref, chat_name, action, result, reason)
		VALUES (?1, ?2, ?3, ?4, ?5, COALESCE((SELECT name FROM source_chats WHERE source_id = ?4 AND ref = ?5), ?6), ?7, ?8, ?9)
		RETURNING id`,
		stored.Unix(), e.IntegrationID, e.IntegrationName, e.SourceID, e.ChatRef, e.ChatName, e.Action, e.Result, e.Reason).Scan(&id); err != nil {
		return 0, err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM integration_log WHERE at < ?`, at.Add(-logRetention).Unix())
	return id, err
}

// Finish says how a reserved call ended. Whatever it says, the call still counts against the limits.
func (s *Store) Finish(ctx context.Context, entryID int64, result string) error {
	if !slices.Contains([]string{resultOK, "failed", "unknown", resultRejected, resultExpired}, result) {
		return ErrResult
	}
	done, err := s.db.ExecContext(ctx, `UPDATE integration_log SET result = ? WHERE id = ? AND result = ?`,
		result, entryID, resultReserved)
	if err != nil {
		return err
	}
	n, err := done.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotReserved
	}
	return nil
}

// unreserve takes back the reservation of a send that was never taken, as if it had not been asked for.
func (s *Store) unreserve(ctx context.Context, entryID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM integration_log WHERE id = ? AND result = ?`, entryID, resultReserved)
	return err
}

// withdraw turns a reservation into a refusal, for a send that was allowed only to wait for the owner and
// cannot: it takes no room in the limits, and its chat stays new. Like any refusal it is logged once a minute.
func (s *Store) withdraw(ctx context.Context, entryID int64, reason Reason) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := s.now()
	if _, err := tx.ExecContext(ctx, `UPDATE integration_log SET at = ?, result = ?, reason = ? WHERE id = ? AND result = ?`,
		at.Unix(), resultRefused, reason, entryID, resultReserved); err != nil {
		return err
	}
	// The same test of "logged already" as recordRefused.
	if _, err := tx.ExecContext(ctx, `DELETE FROM integration_log WHERE id = ?1 AND result = ?2 AND EXISTS (
		SELECT 1 FROM integration_log o WHERE o.id <> ?1 AND o.source_id IS integration_log.source_id
			AND o.action = integration_log.action AND o.at > ?3 AND o.integration_id = integration_log.integration_id
			AND o.chat_ref = integration_log.chat_ref AND o.result = ?2 AND o.reason = integration_log.reason)`,
		entryID, resultRefused, at.Add(-time.Minute).Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// Log lists the newest entries, of one integration or of all when integrationID is nil.
func (s *Store) Log(ctx context.Context, integrationID *int64, limit int) ([]Entry, error) {
	if limit <= 0 || limit > maxLogPage {
		limit = maxLogPage
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, at, integration_id, integration_name, source_id, chat_ref, chat_name, action, result, reason
		FROM integration_log WHERE ?1 IS NULL OR integration_id = ?1 ORDER BY at DESC, id DESC LIMIT ?2`,
		integrationID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var at int64
		if err := rows.Scan(&e.ID, &at, &e.IntegrationID, &e.IntegrationName, &e.SourceID,
			&e.ChatRef, &e.ChatName, &e.Action, &e.Result, &e.Reason); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}
