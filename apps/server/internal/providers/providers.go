package providers

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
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
	Areas   []string

	Instructions    string
	SystemPrompt    string
	ContextTemplate string
}

type Patch struct {
	Name        *string
	BaseURL     *string
	Model       *string
	APIKey      *string
	ClearAPIKey bool
	Areas       *[]string

	Instructions    *string
	SystemPrompt    *string
	ContextTemplate *string
}

type Store struct {
	db  *sql.DB
	box *secretbox.Box
	now func() time.Time
}

func NewStore(db *sql.DB, box *secretbox.Box, now func() time.Time) *Store {
	return &Store{db: db, box: box, now: now}
}

const columns = `id, name, kind, base_url, model, api_key IS NOT NULL, instructions, system_prompt, context_template, last_error, last_error_status, last_error_at, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scan(row scanner, extra ...any) (Provider, error) {
	var p Provider
	var created, updated int64
	var failedAt sql.NullInt64
	err := row.Scan(append([]any{&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.Model, &p.HasAPIKey, &p.Instructions, &p.SystemPrompt, &p.ContextTemplate,
		&p.LastError, &p.LastErrorStatus, &failedAt, &created, &updated}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, ErrNotFound
	}
	if err != nil {
		return Provider{}, err
	}
	p.CreatedAt = time.Unix(created, 0).UTC()
	p.UpdatedAt = time.Unix(updated, 0).UTC()
	if failedAt.Valid {
		at := time.Unix(failedAt.Int64, 0).UTC()
		p.LastErrorAt = &at
	}
	return p, nil
}

func keyContext(id int64) string { return "ai_provider:" + strconv.FormatInt(id, 10) + ":api_key" }

func (s *Store) seal(id int64, key string) ([]byte, error) {
	if key == "" {
		return nil, nil
	}
	return s.box.Seal([]byte(key), keyContext(id))
}

// NormalizeAreas trims, drops empty and repeated (ignoring case) areas, and sorts them.
func NormalizeAreas(areas []string) []string {
	out := []string{}
	for _, a := range areas {
		a = strings.TrimSpace(a)
		if a != "" && !slices.ContainsFunc(out, func(b string) bool { return strings.EqualFold(a, b) }) {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func setAreas(ctx context.Context, db execer, id int64, areas []string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM agent_areas WHERE provider_id = ?`, id); err != nil {
		return err
	}
	for _, a := range NormalizeAreas(areas) {
		if _, err := db.ExecContext(ctx, `INSERT INTO agent_areas (provider_id, area) VALUES (?, ?)`, id, a); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) withAreas(ctx context.Context, list []Provider) error {
	query, args := `SELECT provider_id, area FROM agent_areas`, []any{}
	if len(list) == 1 {
		query, args = query+` WHERE provider_id = ?`, []any{list[0].ID}
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := map[int64][]string{}
	for rows.Next() {
		var id int64
		var area string
		if err := rows.Scan(&id, &area); err != nil {
			return err
		}
		byID[id] = append(byID[id], area)
	}
	for i := range list {
		list[i].Areas = NormalizeAreas(byID[list[i].ID])
	}
	return rows.Err()
}

func (s *Store) Get(ctx context.Context, id int64) (Provider, error) {
	p, err := scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM ai_providers WHERE id = ?`, id))
	if err != nil {
		return Provider{}, err
	}
	list := []Provider{p}
	if err := s.withAreas(ctx, list); err != nil {
		return Provider{}, err
	}
	return list[0], nil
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.withAreas(ctx, out)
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
		INSERT INTO ai_providers (name, kind, base_url, model, instructions, system_prompt, context_template, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id`, n.Name, n.Kind, n.BaseURL, n.Model, n.Instructions, n.SystemPrompt, n.ContextTemplate, now, now).Scan(&id); err != nil {
		return Provider{}, err
	}
	sealed, err := s.seal(id, n.APIKey)
	if err != nil {
		return Provider{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ai_providers SET api_key = ? WHERE id = ?`, sealed, id); err != nil {
		return Provider{}, err
	}
	if err := setAreas(ctx, tx, id, n.Areas); err != nil {
		return Provider{}, err
	}
	if err := tx.Commit(); err != nil {
		return Provider{}, err
	}
	return s.Get(ctx, id)
}

func sameAddress(a, b string) bool {
	normalize := func(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }
	return strings.EqualFold(normalize(a), normalize(b))
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (Provider, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return Provider{}, err
	}
	if p.Name != nil {
		current.Name = *p.Name
	}
	movedAway := false
	if p.BaseURL != nil {
		movedAway = !sameAddress(current.BaseURL, *p.BaseURL)
		current.BaseURL = *p.BaseURL
	}
	if p.Model != nil {
		current.Model = *p.Model
	}
	for _, f := range []struct{ to, from *string }{{&current.Instructions, p.Instructions}, {&current.SystemPrompt, p.SystemPrompt}, {&current.ContextTemplate, p.ContextTemplate}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	q := `UPDATE ai_providers SET name = ?, base_url = ?, model = ?, instructions = ?, system_prompt = ?, context_template = ?, updated_at = ?`
	args := []any{current.Name, current.BaseURL, current.Model, current.Instructions, current.SystemPrompt, current.ContextTemplate, s.now().Unix()}
	switch {
	case p.ClearAPIKey:
		q += `, api_key = NULL`
	case p.APIKey == nil && movedAway:
		// The saved key was given for the old address; sending it to the new one would leak it.
		q += `, api_key = NULL`
	case p.APIKey != nil:
		sealed, err := s.seal(id, *p.APIKey)
		if err != nil {
			return Provider{}, err
		}
		q += `, api_key = ?`
		args = append(args, sealed)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Provider{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, q+` WHERE id = ?`, append(args, id)...); err != nil {
		return Provider{}, err
	}
	if p.Areas != nil {
		if err := setAreas(ctx, tx, id, *p.Areas); err != nil {
			return Provider{}, err
		}
	}
	if err := tx.Commit(); err != nil {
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

// WithKey returns the provider and its decrypted key from the same row, so a concurrent update never pairs the
// key with an address it was not given for.
func (s *Store) WithKey(ctx context.Context, id int64) (Provider, string, error) {
	var sealed []byte
	p, err := scan(s.db.QueryRowContext(ctx, `SELECT `+columns+`, api_key FROM ai_providers WHERE id = ?`, id), &sealed)
	if err != nil {
		return Provider{}, "", err
	}
	list := []Provider{p}
	if err := s.withAreas(ctx, list); err != nil {
		return Provider{}, "", err
	}
	if sealed == nil {
		return list[0], "", nil
	}
	key, err := s.box.Open(sealed, keyContext(id))
	if err != nil {
		return Provider{}, "", err
	}
	return list[0], string(key), nil
}

// Failed keeps why the agent's last call failed; status is the HTTP status, or 0 when it answered something unusable.
func (s *Store) Failed(ctx context.Context, id int64, status int, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ai_providers SET last_error = ?, last_error_status = ?, last_error_at = ? WHERE id = ?`,
		reason, status, s.now().Unix(), id)
	return err
}

// Answered clears the last failure once the agent answers.
func (s *Store) Answered(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ai_providers SET last_error = '', last_error_status = 0, last_error_at = NULL WHERE id = ? AND last_error_at IS NOT NULL`, id)
	return err
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	var used bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sources WHERE provider_id = ?)`, id).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrInUse
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The items of its deleted sources must not reach an agent that later gets the same id.
	for _, q := range []string{`UPDATE tasks SET agent_id = 0 WHERE agent_id = ?`, `UPDATE memory_facts SET agent_id = 0 WHERE agent_id = ?`} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM ai_providers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}
