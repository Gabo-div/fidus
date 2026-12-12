// Package modes keeps the owner's switchable situations. Their text is written by the owner, so agents trust it.
package modes

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrNotFound  = errors.New("modes: not found")
	ErrNameTaken = errors.New("modes: name already used")
	ErrInvalid   = errors.New("modes: name and instructions are required")
)

const (
	MaxName         = 60
	MaxInstructions = 2000
)

type New struct {
	Name         string
	Instructions string
	ProviderID   *int64
}

type Patch struct {
	Name          *string
	Instructions  *string
	ProviderID    *int64
	ClearProvider bool
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now}
}

const columns = `id, name, instructions, active, provider_id, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Mode, error) {
	var m Mode
	var provider sql.NullInt64
	var created, updated int64
	err := row.Scan(&m.ID, &m.Name, &m.Instructions, &m.Active, &provider, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Mode{}, ErrNotFound
	}
	if err != nil {
		return Mode{}, err
	}
	if provider.Valid {
		m.ProviderID = &provider.Int64
	}
	m.CreatedAt = time.Unix(created, 0).UTC()
	m.UpdatedAt = time.Unix(updated, 0).UTC()
	return m, nil
}

func valid(name, instructions string) bool {
	return name != "" && instructions != "" && utf8.RuneCountInString(name) <= MaxName && utf8.RuneCountInString(instructions) <= MaxInstructions
}

func taken(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrNameTaken
	}
	return err
}

func (s *Store) Get(ctx context.Context, id int64) (Mode, error) {
	return scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM modes WHERE id = ?`, id))
}

func (s *Store) List(ctx context.Context) ([]Mode, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM modes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mode{}
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) Create(ctx context.Context, n New) (Mode, error) {
	n.Name, n.Instructions = strings.TrimSpace(n.Name), strings.TrimSpace(n.Instructions)
	if !valid(n.Name, n.Instructions) {
		return Mode{}, ErrInvalid
	}
	now := s.now().Unix()
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO modes (name, instructions, provider_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?) RETURNING id`,
		n.Name, n.Instructions, n.ProviderID, now, now).Scan(&id)
	if err != nil {
		return Mode{}, taken(err)
	}
	return s.Get(ctx, id)
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (Mode, error) {
	m, err := s.Get(ctx, id)
	if err != nil {
		return Mode{}, err
	}
	if p.Name != nil {
		m.Name = strings.TrimSpace(*p.Name)
	}
	if p.Instructions != nil {
		m.Instructions = strings.TrimSpace(*p.Instructions)
	}
	if p.ProviderID != nil {
		m.ProviderID = p.ProviderID
	}
	if p.ClearProvider {
		m.ProviderID = nil
	}
	if !valid(m.Name, m.Instructions) {
		return Mode{}, ErrInvalid
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE modes SET name = ?, instructions = ?, provider_id = ?, updated_at = ? WHERE id = ?`,
		m.Name, m.Instructions, m.ProviderID, s.now().Unix(), id); err != nil {
		return Mode{}, taken(err)
	}
	return s.Get(ctx, id)
}

func (s *Store) SetActive(ctx context.Context, id int64, active bool) (Mode, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE modes SET active = ?, updated_at = ? WHERE id = ?`, active, s.now().Unix(), id)
	if err != nil {
		return Mode{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Mode{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM modes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Active returns "name: instructions" for each active mode meant for this agent or for all of them.
func (s *Store) Active(ctx context.Context, providerID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT name, instructions FROM modes WHERE active = 1 AND (provider_id IS NULL OR provider_id = ?) ORDER BY name`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name, text string
		if err := rows.Scan(&name, &text); err != nil {
			return nil, err
		}
		out = append(out, name+": "+text)
	}
	return out, rows.Err()
}
