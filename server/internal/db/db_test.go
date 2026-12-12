package db

import (
	"path/filepath"
	"testing"
)

func TestOpenMigratesAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := first.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version == 0 {
		t.Fatal("no migration ran")
	}
	first.Close()

	second, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer second.Close()
	var again int
	second.QueryRow(`PRAGMA user_version`).Scan(&again)
	if again != version {
		t.Fatalf("version changed from %d to %d", version, again)
	}
}

func TestForeignKeysAreEnforced(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var on int
	conn.QueryRow(`PRAGMA foreign_keys`).Scan(&on)
	if on != 1 {
		t.Fatal("foreign keys are off")
	}
}
