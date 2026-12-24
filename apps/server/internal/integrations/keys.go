package integrations

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// KeyPrefix starts every integration key, so a leaked one is easy to recognize.
const KeyPrefix = "fidus_int_"

// maxKeepOld is how long a program may take to pick up its new key.
const maxKeepOld = 24 * time.Hour

// live is true of a key that still works; its argument is the current second.
const live = `(expires_at IS NULL OR expires_at > ?)`

var (
	ErrNoKey   = errors.New("integrations: no such key")
	ErrKeepOld = errors.New("integrations: the old key can be kept for up to 24 hours")
)

// Key is what is known about one of an integration's keys. The secret is not.
type Key struct {
	ID            int64
	IntegrationID int64
	CreatedAt     time.Time
	ExpiresAt     *time.Time
	LastUsedAt    *time.Time
}

// IssueKey returns a new key and its secret, never readable again. The key in use until now keeps working for
// keepOld, and any before it ends now.
func (s *Store) IssueKey(ctx context.Context, id int64, keepOld time.Duration, code Code) (Key, string, error) {
	if keepOld < 0 || keepOld > maxKeepOld {
		return Key{}, "", ErrKeepOld
	}
	secret, err := newSecret()
	if err != nil {
		return Key{}, "", err
	}
	var k Key
	err = s.change(ctx, id, func(tx *sql.Tx, _ Integration, at time.Time) (e edit, err error) {
		if code == NoCode {
			return edit{}, ErrNeedsCode
		}
		// Ending the old key at once revokes it, and what was asked with it.
		if keepOld == 0 {
			if err := void(ctx, tx, at, "capability", `integration_id = ?`, id); err != nil {
				return edit{}, err
			}
		}
		k, e, err = addKey(ctx, tx, at, id, secret, keepOld)
		return e, err
	})
	if err != nil {
		return Key{}, "", err
	}
	if keepOld == 0 {
		s.narrowed()
	}
	return k, secret, nil
}

func newSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return KeyPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// addKey puts the secret's key in on the caller's transaction and retires the older ones. The edit it returns
// still has to be applied.
func addKey(ctx context.Context, tx *sql.Tx, at time.Time, id int64, secret string, keepOld time.Duration) (Key, edit, error) {
	k := Key{IntegrationID: id, CreatedAt: time.Unix(at.Unix(), 0).UTC()}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM integration_keys
		WHERE integration_id = ?1 AND id < (SELECT MAX(id) FROM integration_keys WHERE integration_id = ?1)`, id); err != nil {
		return Key{}, edit{}, err
	}
	// MIN, so that rotating never gives a key longer than it already had.
	until := at.Add(keepOld).Unix()
	if _, err := tx.ExecContext(ctx, `UPDATE integration_keys SET expires_at = MIN(COALESCE(expires_at, ?1), ?1) WHERE integration_id = ?2`,
		until, id); err != nil {
		return Key{}, edit{}, err
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO integration_keys (integration_id, key_hash, created_at) VALUES (?, ?, ?) RETURNING id`,
		id, hashKey(secret), at.Unix()).Scan(&k.ID); err != nil {
		return Key{}, edit{}, err
	}
	// The key is already in; what is left only clears out the ones that have just died.
	return k, edit{action: "key_issued",
		query: `DELETE FROM integration_keys WHERE integration_id = ? AND expires_at <= ?`,
		args:  []any{id, at.Unix()}}, nil
}

// Keys lists the keys that still work, newest first.
func (s *Store) Keys(ctx context.Context, id int64) ([]Key, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, integration_id, created_at, expires_at, last_used_at FROM integration_keys
		WHERE integration_id = ? AND `+live+` ORDER BY id DESC`, id, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Key{}
	for rows.Next() {
		var k Key
		var created int64
		var expires, used sql.NullInt64
		if err := rows.Scan(&k.ID, &k.IntegrationID, &created, &expires, &used); err != nil {
			return nil, err
		}
		k.CreatedAt = time.Unix(created, 0).UTC()
		k.ExpiresAt, k.LastUsedAt = moment(expires), moment(used)
		out = append(out, k)
	}
	return out, rows.Err()
}

// RevokeKeys ends every key of one integration at once.
func (s *Store) RevokeKeys(ctx context.Context, id int64) error {
	err := s.change(ctx, id, func(tx *sql.Tx, _ Integration, at time.Time) (edit, error) {
		if err := void(ctx, tx, at, "capability", `integration_id = ?`, id); err != nil {
			return edit{}, err
		}
		return edit{action: "keys_revoked", query: `DELETE FROM integration_keys WHERE integration_id = ?`, args: []any{id}}, nil
	})
	if err == nil {
		s.narrowed()
	}
	return err
}

// VerifyKey returns the integration a secret belongs to, paused or not, and notes that the key was used, at most
// once a minute.
func (s *Store) VerifyKey(ctx context.Context, secret string) (Integration, error) {
	if !strings.HasPrefix(secret, KeyPrefix) {
		return Integration{}, ErrNoKey
	}
	hash, now := hashKey(secret), s.now().Unix()
	i, err := scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM integrations WHERE id = (
		SELECT integration_id FROM integration_keys WHERE key_hash = ? AND `+live+`)`, hash, now))
	if errors.Is(err, ErrNotFound) {
		return Integration{}, ErrNoKey
	}
	if err != nil {
		return Integration{}, err
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE integration_keys SET last_used_at = ? WHERE key_hash = ? AND (last_used_at IS NULL OR last_used_at <= ?)`,
		now, hash, now-int64(time.Minute/time.Second)); err != nil {
		return Integration{}, err
	}
	return i, nil
}

func hashKey(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func moment(column sql.NullInt64) *time.Time {
	if !column.Valid {
		return nil
	}
	at := time.Unix(column.Int64, 0).UTC()
	return &at
}
