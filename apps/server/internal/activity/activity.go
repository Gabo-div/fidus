package activity

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Record runs on the caller's transaction so the entry commits or rolls back with the change it describes.
func Record(ctx context.Context, ex Execer, at time.Time, e Entry) error {
	_, err := ex.ExecContext(ctx, `
		INSERT INTO activity (at, kind, subject, detail, task_id, fact_id, source_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		at.Unix(), e.Kind, e.Subject, e.Detail, e.TaskID, e.FactID, e.SourceID)
	return err
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now}
}

// Record writes one standalone audit entry stamped with the store's clock.
func (s *Store) Record(ctx context.Context, e Entry) error {
	return Record(ctx, s.db, s.now().UTC(), e)
}

func nullable(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

func (s *Store) List(ctx context.Context, limit int) ([]Entry, error) {
	return s.query(ctx, `
		SELECT id, at, kind, subject, detail, task_id, fact_id, source_id FROM activity ORDER BY at DESC, id DESC LIMIT ?`, limit)
}

// ForTask lists one kind of entry about a task, newest first.
func (s *Store) ForTask(ctx context.Context, taskID int64, kind Kind) ([]Entry, error) {
	return s.query(ctx, `
		SELECT id, at, kind, subject, detail, task_id, fact_id, source_id FROM activity
		WHERE task_id = ? AND kind = ? ORDER BY at DESC, id DESC LIMIT 100`, taskID, kind)
}

// OfTask lists every entry about a task, newest first.
func (s *Store) OfTask(ctx context.Context, taskID int64) ([]Entry, error) {
	return s.query(ctx, `
		SELECT id, at, kind, subject, detail, task_id, fact_id, source_id FROM activity
		WHERE task_id = ? ORDER BY at DESC, id DESC LIMIT 100`, taskID)
}

func (s *Store) query(ctx context.Context, q string, args ...any) ([]Entry, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var at int64
		var task, fact, src sql.NullInt64
		if err := rows.Scan(&e.ID, &at, &e.Kind, &e.Subject, &e.Detail, &task, &fact, &src); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		e.TaskID, e.FactID, e.SourceID = nullable(task), nullable(fact), nullable(src)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Proposals counts what the sources proposed over the last days, bucketed by the owner's calendar day.
func (s *Store) Proposals(ctx context.Context, days int, loc *time.Location) (Proposals, error) {
	today := s.now().In(loc)
	first := time.Date(today.Year(), today.Month(), today.Day()-(days-1), 0, 0, 0, 0, loc)
	out := Proposals{Days: make([]Day, days), Sources: []SourceCount{}}
	index := map[string]int{}
	for i := range out.Days {
		d := first.AddDate(0, 0, i).Format(time.DateOnly)
		out.Days[i] = Day{Date: d}
		index[d] = i
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT at, kind, source_id FROM activity
		WHERE kind IN ('task_proposed', 'fact_proposed') AND at >= ?`, first.Unix())
	if err != nil {
		return Proposals{}, err
	}
	defer rows.Close()
	bySource := map[int64]*SourceCount{}
	for rows.Next() {
		var at int64
		var kind Kind
		var src sql.NullInt64
		if err := rows.Scan(&at, &kind, &src); err != nil {
			return Proposals{}, err
		}
		if i, ok := index[time.Unix(at, 0).In(loc).Format(time.DateOnly)]; ok {
			out.Days[i].Count++
		}
		if !src.Valid {
			continue
		}
		c := bySource[src.Int64]
		if c == nil {
			c = &SourceCount{SourceID: src.Int64}
			bySource[src.Int64] = c
		}
		if kind == KindTaskProposed {
			c.Tasks++
		} else {
			c.Facts++
		}
	}
	if err := rows.Err(); err != nil {
		return Proposals{}, err
	}
	for _, c := range bySource {
		out.Sources = append(out.Sources, *c)
	}
	sort.Slice(out.Sources, func(i, j int) bool {
		a, b := out.Sources[i], out.Sources[j]
		if a.Tasks+a.Facts != b.Tasks+b.Facts {
			return a.Tasks+a.Facts > b.Tasks+b.Facts
		}
		return a.SourceID < b.SourceID
	})
	return out, nil
}
