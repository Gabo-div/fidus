package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// TokenPrefix starts every MCP secret, so a leaked one is easy to recognize.
const TokenPrefix = "fidus_mcp_" //nolint:gosec // a prefix every secret starts with, not a secret

// MaxTokens is how many outside agents can hold a token at once.
const MaxTokens = 20

const maxTokenName = 60

var (
	ErrNoToken       = errors.New("auth: no such token")
	ErrTokenName     = errors.New("auth: a token name has 1 to 60 characters")
	ErrTooManyTokens = errors.New("auth: too many tokens")
	ErrNoAgent       = errors.New("auth: no such agent")
)

// Token is one outside agent's access. ProviderID nil means it sees everything; otherwise it sees that agent's lane.
type Token struct {
	ID         int64
	Name       string
	ProviderID *int64
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// Tokens stores the MCP tokens the owner creates. Only the SHA-256 of a secret is kept, as for sessions.
type Tokens struct {
	db  *sql.DB
	now func() time.Time
}

func NewTokens(db *sql.DB, now func() time.Time) *Tokens {
	return &Tokens{db: db, now: now}
}

// Create returns the new token and its secret. The secret is never readable again.
func (t *Tokens) Create(ctx context.Context, name string, providerID *int64) (Token, string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxTokenName {
		return Token{}, "", ErrTokenName
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Token{}, "", err
	}
	secret := TokenPrefix + base64.RawURLEncoding.EncodeToString(raw)

	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return Token{}, "", err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM mcp_tokens`).Scan(&count); err != nil {
		return Token{}, "", err
	}
	if count >= MaxTokens {
		return Token{}, "", ErrTooManyTokens
	}
	if providerID != nil {
		var found int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM ai_providers WHERE id = ?`, *providerID).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return Token{}, "", ErrNoAgent
		}
		if err != nil {
			return Token{}, "", err
		}
	}
	now := t.now().UTC().Truncate(time.Second)
	res, err := tx.ExecContext(ctx, `INSERT INTO mcp_tokens (name, token_hash, provider_id, created_at) VALUES (?, ?, ?, ?)`,
		name, hashToken(secret), providerID, now.Unix())
	if err != nil {
		return Token{}, "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Token{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return Token{}, "", err
	}
	return Token{ID: id, Name: name, ProviderID: providerID, CreatedAt: now}, secret, nil
}

// List returns every token, newest first.
func (t *Tokens) List(ctx context.Context) ([]Token, error) {
	rows, err := t.db.QueryContext(ctx, `
		SELECT id, name, provider_id, created_at, last_used_at FROM mcp_tokens ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		tok, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

// Revoke deletes a token; the next request with its secret fails.
func (t *Tokens) Revoke(ctx context.Context, id int64) error {
	res, err := t.db.ExecContext(ctx, `DELETE FROM mcp_tokens WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoToken
	}
	return nil
}

// Verify returns the token a secret belongs to, and notes that it was used, at most once a minute.
func (t *Tokens) Verify(ctx context.Context, secret string) (Token, error) {
	if !strings.HasPrefix(secret, TokenPrefix) {
		return Token{}, ErrNoToken
	}
	key := hashToken(secret)
	tok, err := scanToken(t.db.QueryRowContext(ctx, `
		SELECT id, name, provider_id, created_at, last_used_at FROM mcp_tokens WHERE token_hash = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, ErrNoToken
	}
	if err != nil {
		return Token{}, err
	}
	now := t.now().UTC().Truncate(time.Second)
	res, err := t.db.ExecContext(ctx, `
		UPDATE mcp_tokens SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at <= ?)`,
		now.Unix(), tok.ID, now.Add(-time.Minute).Unix())
	if err != nil {
		return Token{}, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		tok.LastUsedAt = &now
	}
	return tok, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanToken(row scanner) (Token, error) {
	var tok Token
	var provider, used sql.NullInt64
	var created int64
	if err := row.Scan(&tok.ID, &tok.Name, &provider, &created, &used); err != nil {
		return Token{}, err
	}
	tok.CreatedAt = time.Unix(created, 0).UTC()
	if provider.Valid {
		tok.ProviderID = &provider.Int64
	}
	if used.Valid {
		at := time.Unix(used.Int64, 0).UTC()
		tok.LastUsedAt = &at
	}
	return tok, nil
}
