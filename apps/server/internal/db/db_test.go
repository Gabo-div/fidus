package db

import (
	"fmt"
	"path/filepath"
	"strings"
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

func TestSourceAreasMoveToTheirAgents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	conn, err := openAt(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO ai_providers (id, name, kind, base_url, model, created_at, updated_at) VALUES (1, 'Claude', 'claude_code', 'http://claude:8080', 'haiku', 0, 0)`,
		`INSERT INTO ai_providers (id, name, kind, base_url, model, created_at, updated_at) VALUES (2, 'DeepSeek', 'openai', 'https://x/v1', 'm', 0, 0)`,
		`INSERT INTO sources (name, kind, enabled, provider_id, area, created_at, updated_at) VALUES ('Hyros', 'gmail', 1, 1, 'Work', 0, 0)`,
		`INSERT INTO sources (name, kind, enabled, provider_id, area, created_at, updated_at) VALUES ('Ensolvers', 'gmail', 1, 1, 'Work', 0, 0)`,
		`INSERT INTO sources (name, kind, enabled, provider_id, area, created_at, updated_at) VALUES ('WhatsApp', 'whatsapp', 1, 2, '', 0, 0)`,
		`INSERT INTO sources (name, kind, enabled, provider_id, area, created_at, updated_at) VALUES ('Spare', 'gmail', 0, NULL, 'Spare', 0, 0)`,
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
	rows, err := conn.Query(`SELECT provider_id, area FROM agent_areas ORDER BY provider_id, area`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id int
		var area string
		rows.Scan(&id, &area)
		got = append(got, fmt.Sprintf("%d:%s", id, area))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "1:Work" {
		t.Fatalf("agent areas %v", got)
	}
	if _, err := conn.Exec(`SELECT area FROM sources`); err == nil {
		t.Fatal("sources still have an area")
	}
	if _, err := conn.Exec(`DELETE FROM sources; DELETE FROM ai_providers WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var left int
	conn.QueryRow(`SELECT COUNT(*) FROM agent_areas`).Scan(&left)
	if left != 0 {
		t.Fatal("deleting an agent kept its areas")
	}
}
