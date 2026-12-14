package db

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"sort"

	_ "modernc.org/sqlite"

	"github.com/Gabo-div/n8n-assistant/server/internal/private"
)

//go:embed migrations/*.sql
var migrations embed.FS

func Open(path string) (*sql.DB, error) {
	return openAt(path, -1)
}

// openAt migrates up to version limit; a negative limit applies every migration.
func openAt(path string, limit int) (*sql.DB, error) {
	if err := private.File(path); err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	conn, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	// One connection serializes writes, which avoids SQLITE_BUSY for a
	// single-user app; revisit if background jobs start holding long transactions.
	conn.SetMaxOpenConns(1)
	if err := migrate(conn, limit); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// migrate runs each migration in a transaction with foreign keys off, so a migration can rebuild a table
// (SQLite cannot change a CHECK constraint in place) without cascading deletes. Broken references abort it.
func migrate(conn *sql.DB, limit int) error {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)

	var current int
	if err := conn.QueryRow(`PRAGMA user_version`).Scan(&current); err != nil {
		return err
	}
	for i, name := range names {
		version := i + 1
		if version <= current {
			continue
		}
		if limit >= 0 && version > limit {
			break
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		if err := apply(conn, name, string(body), version); err != nil {
			return err
		}
	}
	return nil
}

func apply(conn *sql.DB, name, body string, version int) (err error) {
	if _, err := conn.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() {
		if _, on := conn.Exec(`PRAGMA foreign_keys = ON`); on != nil && err == nil {
			err = on
		}
	}()
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(body); err != nil {
		return fmt.Errorf("migration %s: %w", name, err)
	}
	broken, err := brokenReferences(tx)
	if err != nil {
		return err
	}
	if broken {
		return fmt.Errorf("migration %s: leaves broken references", name)
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		return err
	}
	return tx.Commit()
}

func brokenReferences(tx *sql.Tx) (bool, error) {
	rows, err := tx.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	broken := rows.Next()
	return broken, rows.Err()
}
