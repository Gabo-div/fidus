// Package inbox holds messages that live connections receive until the syncer hands them to ingest.
// Rows stay until a later poll sees the cursor past them, so a failed ingest or a restart loses nothing.
package inbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
)

// A poll hands out at most Limit messages and stops once they add up to MaxBytes, since each can carry media.
const (
	Limit    = 500
	MaxBytes = 64 << 20
)

type Store struct {
	db       *sql.DB
	now      func() time.Time
	maxBytes int
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now, maxBytes: MaxBytes}
}

func (s *Store) Add(ctx context.Context, sourceID int64, m ingest.Message) error {
	added, err := s.insert(ctx, sourceID, m, false)
	if err == nil && !added {
		err = sources.ErrNotFound
	}
	return err
}

// AddIfEnabled buffers a message only while its source is on; the check and the insert are one statement,
// so a message never lands after disabling cleared the buffer.
func (s *Store) AddIfEnabled(ctx context.Context, sourceID int64, m ingest.Message) (bool, error) {
	return s.insert(ctx, sourceID, m, true)
}

// insert buffers a message of a source. A bot account is not one: what it receives never reaches an agent.
func (s *Store) insert(ctx context.Context, sourceID int64, m ingest.Message, onlyOn bool) (bool, error) {
	payload, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO inbox (source_id, payload, received_at)
		SELECT id, ?, ? FROM sources WHERE id = ? AND kind <> ? AND (enabled = 1 OR NOT ?)`,
		string(payload), s.now().Unix(), sourceID, sources.KindTelegramBot, onlyOn)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) Clear(ctx context.Context, sourceID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM inbox WHERE source_id = ?`, sourceID)
	return err
}

// Poll implements syncer.Poller; the cursor is the id of the last row handed out.
func (s *Store) Poll(ctx context.Context, src sources.Source, _ []byte, cursor string) (syncer.Batch, error) {
	after, _ := strconv.ParseInt(cursor, 10, 64)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM inbox WHERE source_id = ? AND id <= ?`, src.ID, after); err != nil {
		return syncer.Batch{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, payload FROM inbox WHERE source_id = ? AND id > ? ORDER BY id LIMIT ?`,
		src.ID, after, Limit)
	if err != nil {
		return syncer.Batch{}, err
	}
	defer rows.Close()
	batch := syncer.Batch{Cursor: cursor, Buffered: true}
	size := 0
	for rows.Next() {
		var id int64
		var payload string
		if err := rows.Scan(&id, &payload); err != nil {
			return syncer.Batch{}, err
		}
		if size += len(payload); size > s.maxBytes && len(batch.Messages) > 0 {
			break
		}
		var m ingest.Message
		if err := json.Unmarshal([]byte(payload), &m); err != nil {
			return syncer.Batch{}, err
		}
		batch.Messages = append(batch.Messages, m)
		batch.Cursor = strconv.FormatInt(id, 10)
	}
	return batch, rows.Err()
}
