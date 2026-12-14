package memory

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
)

var (
	ErrNotFound = errors.New("memory: not found")
	ErrBadMerge = errors.New("memory: a merge replaces two or more confirmed facts and waits for the owner")
)

type New struct {
	Text     string
	Area     string
	Status   Status
	Source   string
	SourceID *int64
	AgentID  *int64
	Replaces []int64
}

type Patch struct {
	Text *string
	Area *string
}

type Filter struct {
	Status Status
	Area   string
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now}
}

const columns = `id, text, area, status, source, source_id, agent_id, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Fact, error) {
	var f Fact
	var created, updated int64
	var source, agent sql.NullInt64
	err := row.Scan(&f.ID, &f.Text, &f.Area, &f.Status, &f.Source, &source, &agent, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Fact{}, ErrNotFound
	}
	if err != nil {
		return Fact{}, err
	}
	if source.Valid {
		f.SourceID = &source.Int64
	}
	if agent.Valid {
		f.AgentID = &agent.Int64
	}
	f.CreatedAt = time.Unix(created, 0).UTC()
	f.UpdatedAt = time.Unix(updated, 0).UTC()
	return f, nil
}

func (s *Store) Get(ctx context.Context, id int64) (Fact, error) {
	f, err := scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM memory_facts WHERE id = ?`, id))
	if err != nil {
		return Fact{}, err
	}
	list := []Fact{f}
	if err := s.withReplaces(ctx, list); err != nil {
		return Fact{}, err
	}
	return list[0], nil
}

func (s *Store) withReplaces(ctx context.Context, facts []Fact) error {
	rows, err := s.db.QueryContext(ctx, `SELECT fact_id, replaces_id FROM fact_replaces ORDER BY replaces_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	byFact := map[int64][]int64{}
	for rows.Next() {
		var fact, replaced int64
		if err := rows.Scan(&fact, &replaced); err != nil {
			return err
		}
		byFact[fact] = append(byFact[fact], replaced)
	}
	for i := range facts {
		facts[i].Replaces = byFact[facts[i].ID]
		if facts[i].Replaces == nil {
			facts[i].Replaces = []int64{}
		}
	}
	return rows.Err()
}

func (s *Store) List(ctx context.Context, f Filter) ([]Fact, error) {
	var where []string
	var args []any
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	if f.Area != "" {
		where = append(where, "area = ?")
		args = append(args, f.Area)
	}
	q := `SELECT ` + columns + ` FROM memory_facts`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Fact{}
	for rows.Next() {
		f, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, s.withReplaces(ctx, out)
}

// Create stores a fact as proposed unless the caller says otherwise; only the
// owner may create confirmed facts.
func (s *Store) Create(ctx context.Context, n New) (Fact, error) {
	if n.Status == "" {
		n.Status = StatusProposed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Fact{}, err
	}
	defer tx.Rollback()
	if len(n.Replaces) > 0 {
		if err := mergeable(ctx, tx, n); err != nil {
			return Fact{}, err
		}
	}
	now := s.now()
	var id int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO memory_facts (text, area, status, source, source_id, agent_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id`, n.Text, n.Area, n.Status, n.Source, n.SourceID, n.AgentID, now.Unix(), now.Unix()).Scan(&id); err != nil {
		return Fact{}, err
	}
	for _, r := range n.Replaces {
		if _, err := tx.ExecContext(ctx, `INSERT INTO fact_replaces (fact_id, replaces_id) VALUES (?, ?)`, id, r); err != nil {
			return Fact{}, err
		}
	}
	if n.Status == StatusProposed {
		if err := activity.Record(ctx, tx, now, activity.Entry{Kind: activity.KindFactProposed, Subject: n.Text, FactID: &id, SourceID: n.SourceID}); err != nil {
			return Fact{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Fact{}, err
	}
	return s.Get(ctx, id)
}

func mergeable(ctx context.Context, tx *sql.Tx, n New) error {
	seen := map[int64]bool{}
	for _, r := range n.Replaces {
		seen[r] = true
	}
	if n.Status != StatusProposed || len(seen) < 2 || len(seen) != len(n.Replaces) {
		return ErrBadMerge
	}
	for r := range seen {
		var status Status
		if err := tx.QueryRowContext(ctx, `SELECT status FROM memory_facts WHERE id = ?`, r).Scan(&status); err != nil || status != StatusConfirmed {
			return ErrBadMerge
		}
	}
	return nil
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (Fact, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return Fact{}, err
	}
	if p.Text != nil {
		current.Text = *p.Text
	}
	if p.Area != nil {
		current.Area = *p.Area
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE memory_facts SET text = ?, area = ?, updated_at = ? WHERE id = ?`,
		current.Text, current.Area, s.now().Unix(), id); err != nil {
		return Fact{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) Confirm(ctx context.Context, id int64) (Fact, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Fact{}, err
	}
	defer tx.Rollback()
	f, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM memory_facts WHERE id = ?`, id))
	if err != nil {
		return Fact{}, err
	}
	if f.Status == StatusConfirmed {
		return f, nil
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `UPDATE memory_facts SET status = ?, updated_at = ? WHERE id = ?`, StatusConfirmed, now.Unix(), id); err != nil {
		return Fact{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM memory_facts WHERE id IN (SELECT replaces_id FROM fact_replaces WHERE fact_id = ?)`, id); err != nil {
		return Fact{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fact_replaces WHERE fact_id = ?`, id); err != nil {
		return Fact{}, err
	}
	if err := activity.Record(ctx, tx, now, activity.Entry{Kind: activity.KindFactConfirmed, Subject: f.Text, FactID: &id, SourceID: f.SourceID}); err != nil {
		return Fact{}, err
	}
	if err := tx.Commit(); err != nil {
		return Fact{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM memory_facts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
