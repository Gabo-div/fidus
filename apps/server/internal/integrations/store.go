package integrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxIntegrations = 20
	maxName         = 60
)

// Store keeps the integrations. Every change is logged in the same transaction.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now}
}

const columns = `id, name, manifest, pending_manifest, paused, pause_reason,
	per_minute, per_day, per_chat_minute, new_chats_per_hour, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Integration, error) {
	var i Integration
	var manifest string
	var pending sql.NullString
	var created, updated int64
	err := row.Scan(&i.ID, &i.Name, &manifest, &pending, &i.Paused, &i.PauseReason,
		&i.Limits.PerMinute, &i.Limits.PerDay, &i.Limits.PerChatMinute, &i.Limits.NewChatsPerHour, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Integration{}, ErrNotFound
	}
	if err != nil {
		return Integration{}, err
	}
	if err := json.Unmarshal([]byte(manifest), &i.Manifest); err != nil {
		return Integration{}, err
	}
	if i.Pending, err = decode(pending); err != nil {
		return Integration{}, err
	}
	i.CreatedAt = time.Unix(created, 0).UTC()
	i.UpdatedAt = time.Unix(updated, 0).UTC()
	return i, nil
}

func decode(column sql.NullString) (*Manifest, error) {
	if !column.Valid {
		return nil, nil
	}
	var m Manifest
	if err := json.Unmarshal([]byte(column.String), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// encode returns a string because a STRICT TEXT column refuses bytes.
func encode(m Manifest) (string, error) {
	b, err := json.Marshal(m)
	return string(b), err
}

func (s *Store) Get(ctx context.Context, id int64) (Integration, error) {
	return scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM integrations WHERE id = ?`, id))
}

// List returns every integration, by name.
func (s *Store) List(ctx context.Context) ([]Integration, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM integrations ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Integration{}
	for rows.Next() {
		i, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) Create(ctx context.Context, name string, m Manifest) (Integration, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxName || misleading(name) {
		return Integration{}, ErrName
	}
	if err := m.Validate(); err != nil {
		return Integration{}, err
	}
	manifest, err := encode(m)
	if err != nil {
		return Integration{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Integration{}, err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM integrations`).Scan(&count); err != nil {
		return Integration{}, err
	}
	if count >= maxIntegrations {
		return Integration{}, ErrTooMany
	}
	at := s.now()
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO integrations (name, manifest, created_at, updated_at) VALUES (?, ?, ?, ?) RETURNING id`,
		name, manifest, at.Unix(), at.Unix()).Scan(&id); err != nil {
		return Integration{}, err
	}
	if _, err := record(ctx, tx, at, Entry{IntegrationID: &id, IntegrationName: name, Action: "created", Result: resultOK}); err != nil {
		return Integration{}, err
	}
	if err := tx.Commit(); err != nil {
		return Integration{}, err
	}
	return s.Get(ctx, id)
}

// edit is one change to an integration; with no action there is nothing to do, and with no query
// the plan has written it already.
type edit struct {
	action, reason string
	sourceID       *int64
	query          string
	args           []any
}

// change applies what plan decides about one integration, with its log entry, in one transaction.
func (s *Store) change(ctx context.Context, id int64, plan func(*sql.Tx, Integration, time.Time) (edit, error)) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	i, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM integrations WHERE id = ?`, id))
	if err != nil {
		return err
	}
	at := s.now()
	e, err := plan(tx, i, at)
	if err != nil || e.action == "" {
		return err
	}
	// Logged first: after a delete there is no row left for the entry to point at.
	if _, err := record(ctx, tx, at, Entry{IntegrationID: &i.ID, IntegrationName: i.Name, SourceID: e.sourceID, Action: e.action, Result: resultOK, Reason: e.reason}); err != nil {
		return err
	}
	if e.query != "" {
		if _, err := tx.ExecContext(ctx, e.query, e.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Pause(ctx context.Context, id int64, reason string) error {
	return s.change(ctx, id, func(_ *sql.Tx, _ Integration, at time.Time) (edit, error) {
		return edit{action: "paused", reason: reason,
			query: `UPDATE integrations SET paused = 1, pause_reason = ?, updated_at = ? WHERE id = ?`,
			args:  []any{reason, at.Unix(), id}}, nil
	})
}

func (s *Store) Resume(ctx context.Context, id int64) error {
	return s.change(ctx, id, func(_ *sql.Tx, _ Integration, at time.Time) (edit, error) {
		return edit{action: "resumed",
			query: `UPDATE integrations SET paused = 0, pause_reason = '', updated_at = ? WHERE id = ?`,
			args:  []any{at.Unix(), id}}, nil
	})
}

// PauseAll switches the stop for every integration, leaving each one's own pause as it was.
func (s *Store) PauseAll(ctx context.Context, on bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE integration_settings SET paused = ? WHERE id = 1`, on); err != nil {
		return err
	}
	action := "all_resumed"
	if on {
		action = "all_paused"
	}
	if _, err := record(ctx, tx, s.now(), Entry{Action: action, Result: resultOK}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AllPaused(ctx context.Context) (bool, error) {
	var on bool
	err := s.db.QueryRowContext(ctx, `SELECT paused FROM integration_settings WHERE id = 1`).Scan(&on)
	return on, err
}

func (s *Store) SetLimits(ctx context.Context, id int64, l Limits) error {
	if !l.valid() {
		return ErrLimits
	}
	return s.change(ctx, id, func(_ *sql.Tx, _ Integration, at time.Time) (edit, error) {
		return edit{action: "limits_changed",
			query: `UPDATE integrations SET per_minute = ?, per_day = ?, per_chat_minute = ?, new_chats_per_hour = ?, updated_at = ? WHERE id = ?`,
			args:  []any{l.PerMinute, l.PerDay, l.PerChatMinute, l.NewChatsPerHour, at.Unix(), id}}, nil
	})
}

// Declare notes what the program asks for now. A difference only waits for the owner; asking again for
// what is approved, or for what was rejected, drops whatever was waiting.
func (s *Store) Declare(ctx context.Context, id int64, m Manifest) error {
	if err := m.Validate(); err != nil {
		return err
	}
	manifest, err := encode(m)
	if err != nil {
		return err
	}
	return s.change(ctx, id, func(tx *sql.Tx, i Integration, at time.Time) (edit, error) {
		var column sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT rejected_manifest FROM integrations WHERE id = ?`, id).Scan(&column); err != nil {
			return edit{}, err
		}
		rejected, err := decode(column)
		if err != nil {
			return edit{}, err
		}
		const set = `UPDATE integrations SET pending_manifest = ?, updated_at = ? WHERE id = ?`
		if m.same(i.Manifest) || (rejected != nil && m.same(*rejected)) {
			if i.Pending == nil {
				return edit{}, nil
			}
			return edit{action: "change_withdrawn", query: set, args: []any{nil, at.Unix(), id}}, nil
		}
		// Programs declare on every start, so repeating a request is not news.
		if i.Pending != nil && m.same(*i.Pending) {
			return edit{}, nil
		}
		return edit{action: "change_requested", query: set, args: []any{manifest, at.Unix(), id}}, nil
	})
}

func (s *Store) ApprovePending(ctx context.Context, id int64, seen Manifest) error {
	return s.decide(ctx, id, seen, "change_approved",
		`UPDATE integrations SET manifest = pending_manifest, pending_manifest = NULL, rejected_manifest = NULL, updated_at = ? WHERE id = ?`,
		// New commands may land in chats where another integration already answers them.
		func(tx *sql.Tx, m Manifest) error { return clash(ctx, tx, id, m) })
}

func (s *Store) RejectPending(ctx context.Context, id int64, seen Manifest) error {
	return s.decide(ctx, id, seen, "change_rejected",
		`UPDATE integrations SET rejected_manifest = pending_manifest, pending_manifest = NULL, updated_at = ? WHERE id = ?`,
		func(*sql.Tx, Manifest) error { return nil })
}

// decide applies the owner's answer only to the request they read: the program can replace it at any time.
func (s *Store) decide(ctx context.Context, id int64, seen Manifest, action, query string, allowed func(*sql.Tx, Manifest) error) error {
	return s.change(ctx, id, func(tx *sql.Tx, i Integration, at time.Time) (edit, error) {
		if i.Pending == nil {
			return edit{}, ErrNoPending
		}
		if !seen.same(*i.Pending) {
			return edit{}, ErrChanged
		}
		if err := allowed(tx, *i.Pending); err != nil {
			return edit{}, err
		}
		return edit{action: action, query: query, args: []any{at.Unix(), id}}, nil
	})
}

// Delete removes an integration with its keys and grants. Its log stays.
func (s *Store) Delete(ctx context.Context, id int64) error {
	return s.change(ctx, id, func(*sql.Tx, Integration, time.Time) (edit, error) {
		return edit{action: "deleted", query: `DELETE FROM integrations WHERE id = ?`, args: []any{id}}, nil
	})
}
