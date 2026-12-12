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

func TestRebuildingTablesKeepsTheRowsThatReferenceThem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	conn, err := openAt(path, 8)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO tasks (id, title, status, position, created_at, updated_at) VALUES (1, 'Pay rent', 'todo', 1, 0, 0)`,
		`INSERT INTO task_context (task_id, kind, body, sent_at) VALUES (1, 'message', 'pay it', 0)`,
		`INSERT INTO activity (at, kind, subject, task_id) VALUES (0, 'task_created', 'Pay rent', 1)`,
	} {
		if _, err := conn.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	conn.Close()

	conn, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var contexts, linked int
	conn.QueryRow(`SELECT COUNT(*) FROM task_context WHERE task_id = 1`).Scan(&contexts)
	conn.QueryRow(`SELECT COUNT(*) FROM activity WHERE task_id = 1`).Scan(&linked)
	if contexts != 1 || linked != 1 {
		t.Fatalf("context %d, activity %d", contexts, linked)
	}
	for _, q := range []string{
		`UPDATE tasks SET status = 'likely_done', previous_status = 'todo' WHERE id = 1`,
		`INSERT INTO activity (at, kind, subject, task_id) VALUES (0, 'task_updated', 'Pay rent', 1)`,
	} {
		if _, err := conn.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var on int
	conn.QueryRow(`PRAGMA foreign_keys`).Scan(&on)
	if on != 1 {
		t.Fatal("foreign keys stayed off after migrating")
	}
	if _, err := conn.Exec(`DELETE FROM tasks WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	conn.QueryRow(`SELECT COUNT(*) FROM task_context`).Scan(&contexts)
	if contexts != 0 {
		t.Fatal("the rebuilt tasks table lost its cascade")
	}
}
