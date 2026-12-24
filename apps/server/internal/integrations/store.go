package integrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	maxIntegrations = 20
	maxName         = 60
	// maxDeclares is how many times an hour a program may change what it asks for.
	maxDeclares     = 10
	changeRequested = "change_requested"
	changeWithdrawn = "change_withdrawn"
)

// Code says whether the caller verified a fresh authenticator code for this very request.
type Code bool

const (
	NoCode   Code = false
	WithCode Code = true
)

// ErrNeedsCode is the last refusal there is: a request that gets it would succeed with a code.
var ErrNeedsCode = errors.New("integrations: enter a code from your authenticator app to allow this")

// ErrDeclares keeps a program from filling the log and the owner's screen with requests.
var ErrDeclares = errors.New("integrations: too many changes to the manifest, try again later")

// Store keeps the integrations. Every change is logged in the same transaction.
type Store struct {
	db  *sql.DB
	now func() time.Time

	// onStop is told of an integration that was paused or deleted, or 0 for all; the outbox sets it.
	onStop func(integrationID int64)
	// onNarrow is told that an integration may now do less; the outbox sets it.
	onNarrow func()
	// onAccountStop tells the store of the accounts that a bot account stopped, as it says of its own; the outbox
	// sets it.
	onAccountStop func()
	// holding lists the messages a worker is sending and those the outbox has a job for; the outbox sets it.
	holding func() (running, live []int64)

	mu      sync.Mutex
	strikes map[int64][]time.Time // recent calls to what was not granted
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now, strikes: map[int64][]time.Time{}}
}

func (s *Store) stopped(integrationID int64) {
	if s.onStop != nil {
		s.onStop(integrationID)
	}
}

func (s *Store) accountStopped() {
	if s.onAccountStop != nil {
		s.onAccountStop()
	}
}

func (s *Store) narrowed() {
	if s.onNarrow != nil {
		s.onNarrow()
	}
}

// unsend drops the messages that wait to go out, so that resuming does not send them, and what waits for the
// owner. where names no column but integration_id.
func unsend(ctx context.Context, tx *sql.Tx, at time.Time, where string, args ...any) error {
	if err := void(ctx, tx, at, "paused", where, args...); err != nil {
		return err
	}
	query := `UPDATE integration_messages SET state = 'failed', reason = ?, updated_at = ? WHERE state = 'queued' AND (` + where + `)` //nolint:gosec // where is always a constant of this package
	_, err := tx.ExecContext(ctx, query, append([]any{refusals["paused"], at.Unix()}, args...)...)
	return err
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Integration{}, err
	}
	defer tx.Rollback()
	i, err := insert(ctx, tx, s.now(), name, m)
	if err != nil {
		return Integration{}, err
	}
	if err := tx.Commit(); err != nil {
		return Integration{}, err
	}
	return i, nil
}

// insert adds an integration on the caller's transaction, with its log entry.
func insert(ctx context.Context, tx *sql.Tx, at time.Time, name string, m Manifest) (Integration, error) {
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
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM integrations`).Scan(&count); err != nil {
		return Integration{}, err
	}
	if count >= maxIntegrations {
		return Integration{}, ErrTooMany
	}
	i, err := scan(tx.QueryRowContext(ctx, `INSERT INTO integrations (name, manifest, created_at, updated_at) VALUES (?, ?, ?, ?) RETURNING `+columns,
		name, manifest, at.Unix(), at.Unix()))
	if err != nil {
		return Integration{}, err
	}
	if _, err := record(ctx, tx, at, Entry{IntegrationID: &i.ID, IntegrationName: name, Action: "created", Result: resultOK}); err != nil {
		return Integration{}, err
	}
	return i, nil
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
	if err := apply(ctx, tx, at, i, e); err != nil {
		return err
	}
	return tx.Commit()
}

// apply logs an edit of one integration and runs what is left of it.
func apply(ctx context.Context, tx *sql.Tx, at time.Time, i Integration, e edit) error {
	// Logged first: after a delete there is no row left for the entry to point at.
	if _, err := record(ctx, tx, at, Entry{IntegrationID: &i.ID, IntegrationName: i.Name, SourceID: e.sourceID, Action: e.action, Result: resultOK, Reason: e.reason}); err != nil {
		return err
	}
	if e.query == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, e.query, e.args...)
	return err
}

// pausing is the plan that stops one integration, with all that waits of it.
func pausing(ctx context.Context, reason string) func(*sql.Tx, Integration, time.Time) (edit, error) {
	return func(tx *sql.Tx, i Integration, at time.Time) (edit, error) {
		// The first reason is why it stopped.
		if i.Paused {
			return edit{}, nil
		}
		if err := drop(ctx, tx, `integration_id = ?`, i.ID); err != nil {
			return edit{}, err
		}
		if err := unsend(ctx, tx, at, `integration_id = ?`, i.ID); err != nil {
			return edit{}, err
		}
		return edit{action: "paused", reason: reason,
			query: `UPDATE integrations SET paused = 1, pause_reason = ?, updated_at = ? WHERE id = ?`,
			args:  []any{reason, at.Unix(), i.ID}}, nil
	}
}

func (s *Store) Pause(ctx context.Context, id int64, reason string) error {
	err := s.change(ctx, id, pausing(ctx, reason))
	if err == nil {
		s.stopped(id)
	}
	return err
}

func (s *Store) Resume(ctx context.Context, id int64) error {
	err := s.change(ctx, id, func(tx *sql.Tx, _ Integration, at time.Time) (edit, error) {
		// The breaker starts counting again.
		if _, err := tx.ExecContext(ctx, `DELETE FROM integration_streaks WHERE integration_id = ?`, id); err != nil {
			return edit{}, err
		}
		return edit{action: "resumed",
			query: `UPDATE integrations SET paused = 0, pause_reason = '', failures = 0, rejections = 0, updated_at = ? WHERE id = ?`,
			args:  []any{at.Unix(), id}}, nil
	})
	if err == nil {
		s.mu.Lock()
		delete(s.strikes, id)
		s.mu.Unlock()
	}
	return err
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
		if err := drop(ctx, tx, `TRUE`); err != nil {
			return err
		}
		if err := unsend(ctx, tx, s.now(), `TRUE`); err != nil {
			return err
		}
	}
	if _, err := record(ctx, tx, s.now(), Entry{Action: action, Result: resultOK}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if on {
		s.stopped(0)
	}
	return nil
}

func (s *Store) AllPaused(ctx context.Context) (bool, error) {
	var on bool
	err := s.db.QueryRowContext(ctx, `SELECT paused FROM integration_settings WHERE id = 1`).Scan(&on)
	return on, err
}

func (s *Store) SetLimits(ctx context.Context, id int64, l Limits, code Code) error {
	if !l.valid() {
		return ErrLimits
	}
	return s.change(ctx, id, func(_ *sql.Tx, i Integration, at time.Time) (edit, error) {
		if code == NoCode && l.raises(i.Limits) {
			return edit{}, ErrNeedsCode
		}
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
		// Only what is written counts, so declaring the same thing again is never refused.
		write := func(action string, pending any) (edit, error) {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM integration_log
				WHERE at > ? AND integration_id = ? AND action IN (?, ?)`,
				at.Add(-time.Hour).Unix(), id, changeRequested, changeWithdrawn).Scan(&n); err != nil {
				return edit{}, err
			}
			if n >= maxDeclares {
				return edit{}, ErrDeclares
			}
			return edit{action: action, query: `UPDATE integrations SET pending_manifest = ?, updated_at = ? WHERE id = ?`,
				args: []any{pending, at.Unix(), id}}, nil
		}
		if m.Same(i.Manifest) || (rejected != nil && m.Same(*rejected)) {
			if i.Pending == nil {
				return edit{}, nil
			}
			return write(changeWithdrawn, nil)
		}
		// Programs declare on every start, so repeating a request is not news.
		if i.Pending != nil && m.Same(*i.Pending) {
			return edit{}, nil
		}
		return write(changeRequested, manifest)
	})
}

func (s *Store) ApprovePending(ctx context.Context, id int64, seen Manifest, code Code) error {
	err := s.decide(ctx, id, seen, "change_approved",
		`UPDATE integrations SET manifest = pending_manifest, pending_manifest = NULL, rejected_manifest = NULL, updated_at = ? WHERE id = ?`,
		func(tx *sql.Tx, i Integration) error {
			// New commands may land in chats where another integration already answers them.
			if err := clash(ctx, tx, id, *i.Pending); err != nil {
				return err
			}
			if code == NoCode && i.Pending.adds(i.Manifest) {
				return ErrNeedsCode
			}
			// What it no longer asks for, it no longer may.
			if i.Manifest.adds(*i.Pending) {
				return void(ctx, tx, s.now(), "capability", `integration_id = ?`, id)
			}
			return nil
		})
	if err == nil {
		s.narrowed()
	}
	return err
}

func (s *Store) RejectPending(ctx context.Context, id int64, seen Manifest) error {
	return s.decide(ctx, id, seen, "change_rejected",
		`UPDATE integrations SET rejected_manifest = pending_manifest, pending_manifest = NULL, updated_at = ? WHERE id = ?`,
		func(*sql.Tx, Integration) error { return nil })
}

// decide applies the owner's answer only to the request they read: the program can replace it at any time.
func (s *Store) decide(ctx context.Context, id int64, seen Manifest, action, query string, allowed func(*sql.Tx, Integration) error) error {
	return s.change(ctx, id, func(tx *sql.Tx, i Integration, at time.Time) (edit, error) {
		if i.Pending == nil {
			return edit{}, ErrNoPending
		}
		if !seen.Same(*i.Pending) {
			return edit{}, ErrChanged
		}
		if err := allowed(tx, i); err != nil {
			return edit{}, err
		}
		return edit{action: action, query: query, args: []any{at.Unix(), id}}, nil
	})
}

// Delete removes an integration with its keys, grants and bot. Its log stays. It returns the account that was its
// bot's, 0 without one, for whoever reads it to stop.
func (s *Store) Delete(ctx context.Context, id int64) (bot int64, err error) {
	err = s.change(ctx, id, func(tx *sql.Tx, _ Integration, at time.Time) (edit, error) {
		// Its messages stay, so what waits is ended before the requests go with it.
		if err := void(ctx, tx, at, "capability", `integration_id = ?`, id); err != nil {
			return edit{}, err
		}
		// The bot's account is its own, and the sealed token goes with it.
		err := tx.QueryRowContext(ctx, `DELETE FROM sources WHERE id IN
			(SELECT source_id FROM integration_bots WHERE integration_id = ?) RETURNING id`, id).Scan(&bot)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return edit{}, err
		}
		return edit{action: "deleted", query: `DELETE FROM integrations WHERE id = ?`, args: []any{id}}, nil
	})
	if err != nil {
		return 0, err
	}
	s.stopped(id)
	if bot != 0 {
		s.accountStopped()
	}
	// The next integration made may get this id, and starts with no strikes.
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.strikes, id)
	return bot, nil
}
