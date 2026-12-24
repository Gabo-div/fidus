package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

const (
	SessionIdle       = 7 * 24 * time.Hour
	SessionMax        = 30 * 24 * time.Hour
	MinPasswordLength = 12
	totpPeriod        = 30
	totpContext       = "owner:totp"

	// Each argon2id check takes 64 MiB, so only a few run at once.
	maxPasswordChecks = 2
	passwordCheckWait = 2 * time.Second
)

var (
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	ErrNoSession          = errors.New("auth: no session")
	ErrThrottled          = errors.New("auth: too many attempts")
	ErrWrongCode          = errors.New("auth: the code is wrong or was already used; wait for the next one")
)

type Enrollment struct {
	Secret string
	URL    string
}

type Session struct {
	Username string
}

type Service struct {
	db  *sql.DB
	box *secretbox.Box
	now func() time.Time

	dummyOnce sync.Once
	dummyHash string

	slots      chan struct{}
	verifyWait time.Duration
}

func NewService(db *sql.DB, box *secretbox.Box, now func() time.Time) *Service {
	return &Service{db: db, box: box, now: now, slots: make(chan struct{}, maxPasswordChecks), verifyWait: passwordCheckWait}
}

// PasswordRules is shown before the owner types a password.
var PasswordRules = fmt.Sprintf("At least %d characters. A few unrelated words are easy to remember and hard to guess.", MinPasswordLength)

var ErrWeakPassword = fmt.Errorf("auth: password must have at least %d characters", MinPasswordLength)

func CheckUsername(username string) error {
	if strings.TrimSpace(username) == "" {
		return errors.New("auth: username is required")
	}
	return nil
}

func CheckPassword(password string) error {
	if len([]rune(password)) < MinPasswordLength {
		return ErrWeakPassword
	}
	return nil
}

// NewEnrollment creates the authenticator secret for an owner, to be checked with a code before SaveOwner stores it.
func NewEnrollment(username string) (Enrollment, error) {
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Fidus", AccountName: username, Period: totpPeriod})
	if err != nil {
		return Enrollment{}, err
	}
	return Enrollment{Secret: key.Secret(), URL: key.URL()}, nil
}

// Valid reports whether code is what the authenticator app shows around now.
func (e Enrollment) Valid(code string, now time.Time) bool {
	_, ok := matchStep(e.Secret, strings.TrimSpace(code), now)
	return ok
}

// Owner reports the owner's username, if an account exists.
func (s *Service) Owner(ctx context.Context) (string, bool, error) {
	var username string
	err := s.db.QueryRowContext(ctx, `SELECT username FROM owner WHERE id = 1`).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return username, true, nil
}

// SetOwner creates the owner account or replaces it, which also ends every session.
func (s *Service) SetOwner(ctx context.Context, username, password string) (Enrollment, error) {
	if err := CheckUsername(username); err != nil {
		return Enrollment{}, err
	}
	e, err := NewEnrollment(username)
	if err != nil {
		return Enrollment{}, err
	}
	return e, s.SaveOwner(ctx, username, password, e)
}

// SaveOwner stores the owner with an enrollment the owner already confirmed, ends every session, deletes every
// MCP token and integration key and forgets who owns each integration's bot.
func (s *Service) SaveOwner(ctx context.Context, username, password string, e Enrollment) error {
	if err := CheckUsername(username); err != nil {
		return err
	}
	if err := CheckPassword(password); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	sealed, err := s.box.Seal([]byte(e.Secret), totpContext)
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO owner (id, username, password_hash, totp_secret, last_totp_step) VALUES (1, ?, ?, ?, 0)
		ON CONFLICT (id) DO UPDATE SET username = excluded.username, password_hash = excluded.password_hash,
			totp_secret = excluded.totp_secret, last_totp_step = 0, generation = owner.generation + 1`, username, hash, sealed); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return err
	}
	// Outside agents and programs were let in by the old owner.
	if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_tokens`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM integration_keys`); err != nil {
		return err
	}
	// Nor may whoever was the owner of a bot's chat run anything from it.
	if err := sources.ForgetBotOwner(ctx, tx, s.now(), `TRUE`); err != nil {
		return err
	}
	// A chat linked under the old owner must not keep receiving summaries or pressing buttons: each output waits
	// for Start with a new code.
	ids, err := outputIDs(ctx, tx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		code, err := outputs.SealStartCode(s.box, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE outputs SET enabled = 0, status = 'pending', link_code = ?, updated_at = ? WHERE id = ?`,
			code, s.now().Unix(), id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func outputIDs(ctx context.Context, tx *sql.Tx) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM outputs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) Login(ctx context.Context, username, password, code string) (string, error) {
	generation, err := s.check(ctx, username, password, code)
	if err != nil {
		return "", err
	}
	return s.createSession(ctx, generation)
}

// check verifies the credentials and spends the code. It returns the owner generation they were checked against.
func (s *Service) check(ctx context.Context, username, password, code string) (int64, error) {
	var storedUser, hash string
	var sealed []byte
	var lastStep, generation int64
	err := s.db.QueryRowContext(ctx, `SELECT username, password_hash, totp_secret, last_totp_step, generation FROM owner WHERE id = 1`).
		Scan(&storedUser, &hash, &sealed, &lastStep, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := s.verify(ctx, password, s.dummy()); errors.Is(err, ErrThrottled) {
			return 0, err
		}
		return 0, ErrInvalidCredentials
	}
	if err != nil {
		return 0, err
	}

	passwordOK, err := s.verify(ctx, password, hash)
	if err != nil {
		return 0, err
	}
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(storedUser)) == 1
	if !passwordOK || !userOK {
		return 0, ErrInvalidCredentials
	}

	err = s.spend(ctx, sealed, lastStep, generation, code)
	if errors.Is(err, ErrWrongCode) {
		return 0, ErrInvalidCredentials
	}
	if err != nil {
		return 0, err
	}
	return generation, nil
}

// Confirm spends a fresh authenticator code of the owner, for a change that a session alone may not make.
func (s *Service) Confirm(ctx context.Context, code string) error {
	var sealed []byte
	var lastStep, generation int64
	err := s.db.QueryRowContext(ctx, `SELECT totp_secret, last_totp_step, generation FROM owner WHERE id = 1`).
		Scan(&sealed, &lastStep, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrWrongCode
	}
	if err != nil {
		return err
	}
	return s.spend(ctx, sealed, lastStep, generation, code)
}

// spend uses up a code, so that it works once. The update matches the generation the secret was read with, so that
// a replaced owner's code fails.
func (s *Service) spend(ctx context.Context, sealed []byte, lastStep, generation int64, code string) error {
	secret, err := s.box.Open(sealed, totpContext)
	if err != nil {
		return err
	}
	step, ok := matchStep(string(secret), code, s.now())
	if !ok || step <= lastStep {
		return ErrWrongCode
	}
	res, err := s.db.ExecContext(ctx, `UPDATE owner SET last_totp_step = ? WHERE id = 1 AND last_totp_step < ? AND generation = ?`,
		step, step, generation)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrWrongCode
	}
	return nil
}

func (s *Service) verify(ctx context.Context, password, hash string) (bool, error) {
	timer := time.NewTimer(s.verifyWait)
	defer timer.Stop()
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return false, ErrThrottled
	case <-timer.C:
		return false, ErrThrottled
	}
	defer func() { <-s.slots }()
	return VerifyPassword(password, hash)
}

func matchStep(secret, code string, now time.Time) (int64, bool) {
	if len(code) != 6 {
		return 0, false
	}
	current := now.Unix() / totpPeriod
	for _, step := range []int64{current, current - 1, current + 1} {
		want, err := totp.GenerateCodeCustom(secret, time.Unix(step*totpPeriod, 0), totp.ValidateOpts{
			Period: totpPeriod, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
		})
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// createSession opens a session only while the owner is still the one the credentials were checked against.
func (s *Service) createSession(ctx context.Context, generation int64) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (token_hash, created_at, last_seen_at) SELECT ?, ?, ? FROM owner WHERE id = 1 AND generation = ?`,
		hashToken(token), now, now, generation)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", ErrInvalidCredentials
	}
	return token, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (Session, error) {
	if token == "" {
		return Session{}, ErrNoSession
	}
	key := hashToken(token)
	var created, lastSeen int64
	var username string
	err := s.db.QueryRowContext(ctx, `
		SELECT s.created_at, s.last_seen_at, o.username FROM sessions s JOIN owner o ON o.id = 1
		WHERE s.token_hash = ?`, key).Scan(&created, &lastSeen, &username)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, err
	}

	now := s.now()
	if expired(now, created, lastSeen) {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, key); err != nil {
			slog.Warn("auth: drop expired session", "err", err)
		}
		return Session{}, ErrNoSession
	}
	if now.Sub(time.Unix(lastSeen, 0)) > time.Minute {
		if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?`, now.Unix(), key); err != nil {
			return Session{}, err
		}
	}
	return Session{Username: username}, nil
}

// SessionKey names a session without revealing its token, so other parts can bind state to it.
func SessionKey(token string) string {
	return hex.EncodeToString(hashToken(token))
}

// Active reports whether the session named by key is still signed in.
func (s *Service) Active(ctx context.Context, key string) bool {
	raw, err := hex.DecodeString(key)
	if err != nil || len(raw) != sha256.Size {
		return false
	}
	var created, lastSeen int64
	if err := s.db.QueryRowContext(ctx, `SELECT created_at, last_seen_at FROM sessions WHERE token_hash = ?`, raw).
		Scan(&created, &lastSeen); err != nil {
		return false
	}
	return !expired(s.now(), created, lastSeen)
}

func expired(now time.Time, created, lastSeen int64) bool {
	return now.Sub(time.Unix(created, 0)) > SessionMax || now.Sub(time.Unix(lastSeen, 0)) > SessionIdle
}

func (s *Service) Logout(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

func (s *Service) dummy() string {
	s.dummyOnce.Do(func() { s.dummyHash, _ = HashPassword("timing equalizer") })
	return s.dummyHash
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
