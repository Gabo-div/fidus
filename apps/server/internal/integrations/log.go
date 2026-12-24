package integrations

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	logRetention = 90 * 24 * time.Hour
	maxLogPage   = 200
)

const (
	resultOK      = "ok"
	resultRefused = "refused"
	// resultReserved is a send that has taken its place in the limits and not finished yet.
	resultReserved = "reserved"
)

var (
	ErrResult      = errors.New("integrations: a send finishes as ok, failed or unknown")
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

// Finish says how a reserved send ended. Whatever it says, the send still counts against the limits.
func (s *Store) Finish(ctx context.Context, entryID int64, result string) error {
	if result != resultOK && result != "failed" && result != "unknown" {
		return ErrResult
	}
	done, err := s.db.ExecContext(ctx, `UPDATE integration_log SET result = ? WHERE id = ? AND action = ? AND result = ?`,
		result, entryID, OpSend, resultReserved)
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
