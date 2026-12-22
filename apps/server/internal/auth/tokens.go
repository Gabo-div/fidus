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

// MaxWriteChats caps how many chats a single write-enabled token may message.
const MaxWriteChats = 50

const maxTokenName = 60

var (
	ErrNoToken              = errors.New("auth: no such token")
	ErrTokenName            = errors.New("auth: a token name has 1 to 60 characters")
	ErrTooManyTokens        = errors.New("auth: too many tokens")
	ErrNoAgent              = errors.New("auth: no such agent")
	ErrWriteNotEnabled      = errors.New("auth: write chats require enabling WhatsApp or Telegram send")
	ErrWriteChatsRequired   = errors.New("auth: each enabled write platform requires at least one allowlisted chat")
	ErrTooManyWriteChats    = errors.New("auth: too many allowlisted write chats")
	ErrInvalidWriteChat     = errors.New("auth: invalid write chat target")
	ErrWriteChatOutsideLane = errors.New("auth: write chat source is outside this token's lane")
)

// WriteChat is one stored allowlisted destination for a write-enabled token. Its ID is the opaque target_id
// exposed to MCP clients so raw phone numbers and chat IDs never leave Fidus.
type WriteChat struct {
	ID       int64
	SourceID int64
	ChatRef  string
}

// WriteChatInput names a stored chat on a source to include on a new token's write allowlist.
type WriteChatInput struct {
	SourceID int64
	ChatRef  string
}

// TokenOptions configures scope and explicit opt-in send permissions when creating a token.
type TokenOptions struct {
	ProviderID        *int64
	AllowWhatsAppSend bool
	AllowTelegramSend bool
	WriteChats        []WriteChatInput
}

// Token is one outside agent's access. ProviderID nil means it sees everything; otherwise it sees that agent's lane.
type Token struct {
	ID                int64
	Name              string
	ProviderID        *int64
	AllowWhatsAppSend bool
	AllowTelegramSend bool
	WriteChats        []WriteChat
	CreatedAt         time.Time
	LastUsedAt        *time.Time
}

// CanSend reports whether this token was explicitly granted send access on at least one platform.
func (t Token) CanSend() bool {
	return t.AllowWhatsAppSend || t.AllowTelegramSend
}

// Tokens stores the MCP tokens the owner creates. Only the SHA-256 of a secret is kept, as for sessions.
type Tokens struct {
	db  *sql.DB
	now func() time.Time
}

func NewTokens(db *sql.DB, now func() time.Time) *Tokens {
	return &Tokens{db: db, now: now}
}

// Create returns a read-only token and its secret. The secret is never readable again.
func (t *Tokens) Create(ctx context.Context, name string, providerID *int64) (Token, string, error) {
	return t.CreateWithOptions(ctx, name, TokenOptions{ProviderID: providerID})
}

// CreateWithOptions creates a token with optional explicitly enabled WhatsApp/Telegram write access and an
// immutable per-token chat allowlist.
func (t *Tokens) CreateWithOptions(ctx context.Context, name string, opts TokenOptions) (Token, string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxTokenName {
		return Token{}, "", ErrTokenName
	}
	if !opts.AllowWhatsAppSend && !opts.AllowTelegramSend && len(opts.WriteChats) > 0 {
		return Token{}, "", ErrWriteNotEnabled
	}
	cleaned, err := dedupeWriteChats(opts.WriteChats)
	if err != nil {
		return Token{}, "", err
	}
	if len(cleaned) > MaxWriteChats {
		return Token{}, "", ErrTooManyWriteChats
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
	if opts.ProviderID != nil {
		var found int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM ai_providers WHERE id = ?`, *opts.ProviderID).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return Token{}, "", ErrNoAgent
		}
		if err != nil {
			return Token{}, "", err
		}
	}
	if err := validateWriteChats(ctx, tx, opts, cleaned); err != nil {
		return Token{}, "", err
	}
	now := t.now().UTC().Truncate(time.Second)
	res, err := tx.ExecContext(ctx, `
		INSERT INTO mcp_tokens (name, token_hash, provider_id, allow_whatsapp_send, allow_telegram_send, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		name, hashToken(secret), opts.ProviderID, boolInt(opts.AllowWhatsAppSend), boolInt(opts.AllowTelegramSend), now.Unix())
	if err != nil {
		return Token{}, "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Token{}, "", err
	}
	writeChats := []WriteChat{}
	for _, c := range cleaned {
		r, err := tx.ExecContext(ctx, `
			INSERT INTO mcp_token_write_chats (token_id, source_id, chat_ref) VALUES (?, ?, ?)`,
			id, c.SourceID, c.ChatRef)
		if err != nil {
			return Token{}, "", err
		}
		cid, err := r.LastInsertId()
		if err != nil {
			return Token{}, "", err
		}
		writeChats = append(writeChats, WriteChat{ID: cid, SourceID: c.SourceID, ChatRef: c.ChatRef})
	}
	if err := tx.Commit(); err != nil {
		return Token{}, "", err
	}
	return Token{
		ID: id, Name: name, ProviderID: opts.ProviderID,
		AllowWhatsAppSend: opts.AllowWhatsAppSend, AllowTelegramSend: opts.AllowTelegramSend,
		WriteChats: writeChats, CreatedAt: now,
	}, secret, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func dedupeWriteChats(in []WriteChatInput) ([]WriteChatInput, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := make(map[WriteChatInput]bool, len(in))
	out := make([]WriteChatInput, 0, len(in))
	for _, c := range in {
		ref := strings.TrimSpace(c.ChatRef)
		if c.SourceID <= 0 || ref == "" {
			return nil, ErrInvalidWriteChat
		}
		item := WriteChatInput{SourceID: c.SourceID, ChatRef: ref}
		if seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out, nil
}

func validateWriteChats(ctx context.Context, tx *sql.Tx, opts TokenOptions, chats []WriteChatInput) error {
	var waCount, tgCount int
	for _, c := range chats {
		var kind string
		var srcProvider sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT kind, provider_id FROM sources WHERE id = ?`, c.SourceID).Scan(&kind, &srcProvider)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidWriteChat
		}
		if err != nil {
			return err
		}
		switch kind {
		case "whatsapp":
			if !opts.AllowWhatsAppSend {
				return ErrInvalidWriteChat
			}
			if strings.HasSuffix(c.ChatRef, "@newsletter") || strings.HasSuffix(c.ChatRef, "@broadcast") {
				return ErrInvalidWriteChat
			}
			waCount++
		case "telegram":
			if !opts.AllowTelegramSend {
				return ErrInvalidWriteChat
			}
			tgCount++
		default:
			return ErrInvalidWriteChat
		}
		if opts.ProviderID != nil && (!srcProvider.Valid || srcProvider.Int64 != *opts.ProviderID) {
			return ErrWriteChatOutsideLane
		}
		var chatKind string
		err = tx.QueryRowContext(ctx, `SELECT kind FROM source_chats WHERE source_id = ? AND ref = ?`, c.SourceID, c.ChatRef).Scan(&chatKind)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidWriteChat
		}
		if err != nil {
			return err
		}
		if kind == "whatsapp" && chatKind == "channel" {
			return ErrInvalidWriteChat
		}
	}
	if opts.AllowWhatsAppSend && waCount == 0 {
		return ErrWriteChatsRequired
	}
	if opts.AllowTelegramSend && tgCount == 0 {
		return ErrWriteChatsRequired
	}
	return nil
}

// List returns every token, newest first.
func (t *Tokens) List(ctx context.Context) ([]Token, error) {
	rows, err := t.db.QueryContext(ctx, `
		SELECT id, name, provider_id, allow_whatsapp_send, allow_telegram_send, created_at, last_used_at
		FROM mcp_tokens ORDER BY created_at DESC, id DESC`)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byToken, err := t.loadAllWriteChats(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if chats := byToken[out[i].ID]; chats != nil {
			out[i].WriteChats = chats
		}
	}
	return out, nil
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
		SELECT id, name, provider_id, allow_whatsapp_send, allow_telegram_send, created_at, last_used_at
		FROM mcp_tokens WHERE token_hash = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, ErrNoToken
	}
	if err != nil {
		return Token{}, err
	}
	chats, err := t.loadWriteChats(ctx, tok.ID)
	if err != nil {
		return Token{}, err
	}
	tok.WriteChats = chats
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

func (t *Tokens) loadWriteChats(ctx context.Context, tokenID int64) ([]WriteChat, error) {
	rows, err := t.db.QueryContext(ctx, `
		SELECT id, source_id, chat_ref FROM mcp_token_write_chats WHERE token_id = ? ORDER BY id ASC`, tokenID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WriteChat{}
	for rows.Next() {
		var c WriteChat
		if err := rows.Scan(&c.ID, &c.SourceID, &c.ChatRef); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (t *Tokens) loadAllWriteChats(ctx context.Context) (map[int64][]WriteChat, error) {
	rows, err := t.db.QueryContext(ctx, `
		SELECT token_id, id, source_id, chat_ref FROM mcp_token_write_chats ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]WriteChat{}
	for rows.Next() {
		var tokenID int64
		var c WriteChat
		if err := rows.Scan(&tokenID, &c.ID, &c.SourceID, &c.ChatRef); err != nil {
			return nil, err
		}
		out[tokenID] = append(out[tokenID], c)
	}
	return out, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanToken(row scanner) (Token, error) {
	var tok Token
	var provider, used sql.NullInt64
	var waSend, tgSend int
	var created int64
	if err := row.Scan(&tok.ID, &tok.Name, &provider, &waSend, &tgSend, &created, &used); err != nil {
		return Token{}, err
	}
	tok.AllowWhatsAppSend = waSend == 1
	tok.AllowTelegramSend = tgSend == 1
	tok.WriteChats = []WriteChat{}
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
