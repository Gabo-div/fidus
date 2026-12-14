package outputs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrNotFound  = errors.New("outputs: not found")
	ErrNotLinked = errors.New("outputs: press Start in the bot chat before turning the output on")
	// ErrBotInUse keeps one output per bot: outputs on the same bot would read each other's messages.
	ErrBotInUse = errors.New("outputs: this bot already has an output")
)

type Patch struct {
	Name    *string
	Enabled *bool
	Times   []string
	Days    []int
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now}
}

const columns = `id, name, kind, enabled, times, days, status, account, last_sent_at, last_error, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Output, error) {
	var o Output
	var times, days string
	var sent sql.NullInt64
	var created, updated int64
	err := row.Scan(&o.ID, &o.Name, &o.Kind, &o.Enabled, &times, &days, &o.Status, &o.Account, &sent, &o.LastError, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Output{}, ErrNotFound
	}
	if err != nil {
		return Output{}, err
	}
	if err := json.Unmarshal([]byte(times), &o.Times); err != nil {
		return Output{}, err
	}
	if err := json.Unmarshal([]byte(days), &o.Days); err != nil {
		return Output{}, err
	}
	if sent.Valid {
		t := time.Unix(sent.Int64, 0).UTC()
		o.LastSentAt = &t
	}
	o.CreatedAt = time.Unix(created, 0).UTC()
	o.UpdatedAt = time.Unix(updated, 0).UTC()
	return o, nil
}

func (s *Store) Get(ctx context.Context, id int64) (Output, error) {
	return scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM outputs WHERE id = ?`, id))
}

func (s *Store) List(ctx context.Context) ([]Output, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM outputs ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Output{}
	for rows.Next() {
		o, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) accountTaken(ctx context.Context, account string) (bool, error) {
	var taken bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM outputs WHERE account = ?)`, account).Scan(&taken)
	return taken, err
}

func (s *Store) create(ctx context.Context, name string, times []string, days []int, account string) (int64, error) {
	t, _ := json.Marshal(times)
	d, _ := json.Marshal(days)
	now := s.now().Unix()
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO outputs (name, kind, times, days, account, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		RETURNING id`, name, KindTelegram, string(t), string(d), account, now, now).Scan(&id)
	return id, err
}

// setStartCode stores a code sealed by SealStartCode.
func (s *Store) setStartCode(ctx context.Context, id int64, sealed string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE outputs SET link_code = ? WHERE id = ?`, sealed, id)
	return err
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (Output, error) {
	o, err := s.Get(ctx, id)
	if err != nil {
		return Output{}, err
	}
	if p.Name != nil {
		o.Name = *p.Name
	}
	if p.Enabled != nil {
		o.Enabled = *p.Enabled
	}
	if p.Times != nil {
		o.Times = p.Times
	}
	if p.Days != nil {
		o.Days = p.Days
	}
	if err := validSchedule(o.Times, o.Days); err != nil {
		return Output{}, err
	}
	if o.Enabled && o.Status == StatusPending {
		return Output{}, ErrNotLinked
	}
	t, _ := json.Marshal(o.Times)
	d, _ := json.Marshal(o.Days)
	if _, err := s.db.ExecContext(ctx, `UPDATE outputs SET name = ?, enabled = ?, times = ?, days = ?, updated_at = ? WHERE id = ?`,
		o.Name, o.Enabled, string(t), string(d), s.now().Unix(), id); err != nil {
		return Output{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM outputs WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) credentials(ctx context.Context, id int64) ([]byte, error) {
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT credentials FROM outputs WHERE id = ?`, id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sealed, err
}

func (s *Store) setCredentials(ctx context.Context, id int64, sealed []byte) error {
	_, err := s.db.ExecContext(ctx, `UPDATE outputs SET credentials = ? WHERE id = ?`, sealed, id)
	return err
}

func (s *Store) pairing(ctx context.Context, id int64) (code string, offset int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT link_code, update_offset FROM outputs WHERE id = ?`, id).Scan(&code, &offset)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	return code, offset, err
}

func (s *Store) setOffset(ctx context.Context, id, offset int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE outputs SET update_offset = ? WHERE id = ?`, offset, id)
	return err
}

// link stores the chat and turns the output on; the start code is spent.
func (s *Store) link(ctx context.Context, id int64, sealed []byte) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE outputs SET credentials = ?, status = ?, enabled = 1, link_code = '', last_error = '', updated_at = ? WHERE id = ?`,
		sealed, StatusConnected, s.now().Unix(), id)
	return err
}

func (s *Store) sent(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE outputs SET last_sent_at = ?, status = ?, last_error = '' WHERE id = ?`,
		at.Unix(), StatusConnected, id)
	return err
}

func (s *Store) fail(ctx context.Context, id int64, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE outputs SET status = ?, last_error = ? WHERE id = ? AND status != ?`,
		StatusError, reason, id, StatusPending)
	return err
}
