package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
)

const (
	SessionIdle       = 7 * 24 * time.Hour
	SessionMax        = 30 * 24 * time.Hour
	MinPasswordLength = 12
	totpPeriod        = 30
	totpContext       = "owner:totp"
)

var (
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	ErrNoSession          = errors.New("auth: no session")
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
}

func NewService(db *sql.DB, box *secretbox.Box, now func() time.Time) *Service {
	return &Service{db: db, box: box, now: now}
}

// SetOwner creates the owner account or replaces it, which also ends every session.
func (s *Service) SetOwner(ctx context.Context, username, password string) (Enrollment, error) {
	if username == "" {
		return Enrollment{}, errors.New("auth: username is required")
	}
	if len([]rune(password)) < MinPasswordLength {
		return Enrollment{}, fmt.Errorf("auth: password must have at least %d characters", MinPasswordLength)
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Enrollment{}, err
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Assistant", AccountName: username, Period: totpPeriod})
	if err != nil {
		return Enrollment{}, err
	}
	sealed, err := s.box.Seal([]byte(key.Secret()), totpContext)
	if err != nil {
		return Enrollment{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Enrollment{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO owner (id, username, password_hash, totp_secret, last_totp_step) VALUES (1, ?, ?, ?, 0)
		ON CONFLICT (id) DO UPDATE SET username = excluded.username, password_hash = excluded.password_hash,
			totp_secret = excluded.totp_secret, last_totp_step = 0`, username, hash, sealed); err != nil {
		return Enrollment{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return Enrollment{}, err
	}
	if err := tx.Commit(); err != nil {
		return Enrollment{}, err
	}
	return Enrollment{Secret: key.Secret(), URL: key.URL()}, nil
}

func (s *Service) Login(ctx context.Context, username, password, code string) (string, error) {
	var storedUser, hash string
	var sealed []byte
	var lastStep int64
	err := s.db.QueryRowContext(ctx, `SELECT username, password_hash, totp_secret, last_totp_step FROM owner WHERE id = 1`).
		Scan(&storedUser, &hash, &sealed, &lastStep)
	if errors.Is(err, sql.ErrNoRows) {
		VerifyPassword(password, s.dummy())
		return "", ErrInvalidCredentials
	}
	if err != nil {
		return "", err
	}

	passwordOK, err := VerifyPassword(password, hash)
	if err != nil {
		return "", err
	}
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(storedUser)) == 1
	if !passwordOK || !userOK {
		return "", ErrInvalidCredentials
	}

	secret, err := s.box.Open(sealed, totpContext)
	if err != nil {
		return "", err
	}
	step, ok := matchStep(string(secret), code, s.now())
	if !ok || step <= lastStep {
		return "", ErrInvalidCredentials
	}
	res, err := s.db.ExecContext(ctx, `UPDATE owner SET last_totp_step = ? WHERE id = 1 AND last_totp_step < ?`, step, step)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", ErrInvalidCredentials
	}
	return s.createSession(ctx)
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

func (s *Service) createSession(ctx context.Context) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now().Unix()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, created_at, last_seen_at) VALUES (?, ?, ?)`,
		hashToken(token), now, now); err != nil {
		return "", err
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
	if now.Sub(time.Unix(created, 0)) > SessionMax || now.Sub(time.Unix(lastSeen, 0)) > SessionIdle {
		s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, key)
		return Session{}, ErrNoSession
	}
	if now.Sub(time.Unix(lastSeen, 0)) > time.Minute {
		if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?`, now.Unix(), key); err != nil {
			return Session{}, err
		}
	}
	return Session{Username: username}, nil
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
