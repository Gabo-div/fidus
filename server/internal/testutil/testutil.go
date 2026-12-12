package testutil

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/db"
)

func DB(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

type Clock struct{ T time.Time }

func NewClock() *Clock { return &Clock{T: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)} }

func (c *Clock) Now() time.Time { return c.T }

func (c *Clock) Advance(d time.Duration) { c.T = c.T.Add(d) }
