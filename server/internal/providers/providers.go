package providers

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
)

var (
	ErrNotFound = errors.New("providers: not found")
	ErrInUse    = errors.New("providers: used by a source")
)

type New struct {
	Name    string
	Kind    Kind
	BaseURL string
	Model   string
	APIKey  string
}

type Patch struct {
	Name        *string
	BaseURL     *string
	Model       *string
	APIKey      *string
	ClearAPIKey bool
}

type Store struct {
	db  *sql.DB
	box *secretbox.Box
	now func() time.Time
}

func NewStore(db *sql.DB, box *secretbox.Box, now func() time.Time) *Store {
	return &Store{db: db, box: box, now: now}
}

const columns = `id, name, kind, base_url, model, api_key IS NOT NULL, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Provider, error) {
	var p Provider
	var created, updated int64
	err := row.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.Model, &p.HasAPIKey, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, ErrNotFound
	}
	if err != nil {
		return Provider{}, err
	}
	p.CreatedAt = time.Unix(created, 0).UTC()
	p.UpdatedAt = time.Unix(updated, 0).UTC()
	return p, nil
}

func keyContext(id int64) string { return "ai_provider:" + strconv.FormatInt(id, 10) + ":api_key" }

func (s *Store) seal(id int64, key string) ([]byte, error) {
	if key == "" {
		return nil, nil
	}
	return s.box.Seal([]byte(key), keyContext(id))
}

func (s *Store) Get(ctx context.Context, id int64) (Provider, error) {
	return scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM ai_providers WHERE id = ?`, id))
}

func (s *Store) List(ctx context.Context) ([]Provider, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM ai_providers ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Provider{}
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) Create(ctx context.Context, n New) (Provider, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Provider{}, err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	var id int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO ai_providers (name, kind, base_url, model, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		RETURNING id`, n.Name, n.Kind, n.BaseURL, n.Model, now, now).Scan(&id); err != nil {
		return Provider{}, err
	}
	sealed, err := s.seal(id, n.APIKey)
	if err != nil {
		return Provider{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ai_providers SET api_key = ? WHERE id = ?`, sealed, id); err != nil {
		return Provider{}, err
	}
	if err := tx.Commit(); err != nil {
		return Provider{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (Provider, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return Provider{}, err
	}
	if p.Name != nil {
		current.Name = *p.Name
	}
	if p.BaseURL != nil {
		current.BaseURL = *p.BaseURL
	}
	if p.Model != nil {
		current.Model = *p.Model
	}
	q := `UPDATE ai_providers SET name = ?, base_url = ?, model = ?, updated_at = ?`
	args := []any{current.Name, current.BaseURL, current.Model, s.now().Unix()}
	switch {
	case p.ClearAPIKey:
		q += `, api_key = NULL`
	case p.APIKey != nil:
		sealed, err := s.seal(id, *p.APIKey)
		if err != nil {
			return Provider{}, err
		}
		q += `, api_key = ?`
		args = append(args, sealed)
	}
	if _, err := s.db.ExecContext(ctx, q+` WHERE id = ?`, append(args, id)...); err != nil {
		return Provider{}, err
	}
	return s.Get(ctx, id)
}

// APIKey returns the decrypted key, or "" when the provider has none.
func (s *Store) APIKey(ctx context.Context, id int64) (string, error) {
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT api_key FROM ai_providers WHERE id = ?`, id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil || sealed == nil {
		return "", err
	}
	key, err := s.box.Open(sealed, keyContext(id))
	return string(key), err
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	var used bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sources WHERE provider_id = ?)`, id).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrInUse
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM ai_providers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
