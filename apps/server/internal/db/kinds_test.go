package db

import (
	"path/filepath"
	"testing"
)

func TestSourcesOfTheNewKindsKeepTheRowsThatReferenceThem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	conn, err := openAt(path, 14)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO sources (id, name, kind, enabled, created_at, updated_at) VALUES (1, 'Phone', 'whatsapp', 0, 0, 0)`,
		`INSERT INTO source_chats (source_id, ref, name, kind) VALUES (1, 'c1', 'Ana', 'person')`,
		`INSERT INTO tasks (title, status, position, created_at, updated_at, source_id) VALUES ('Call Ana', 'todo', 1, 0, 0, 1)`,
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
	for i, kind := range []string{"github", "jira", "bitbucket", "slack", "discord"} {
		if _, err := conn.Exec(`INSERT INTO sources (name, kind, enabled, created_at, updated_at) VALUES (?, ?, 0, 0, 0)`, kind, kind); err != nil {
			t.Fatalf("kind %s (%d): %v", kind, i, err)
		}
	}
	var chats, tasks int
	conn.QueryRow(`SELECT COUNT(*) FROM source_chats WHERE source_id = 1`).Scan(&chats)
	conn.QueryRow(`SELECT COUNT(*) FROM tasks WHERE source_id = 1`).Scan(&tasks)
	if chats != 1 || tasks != 1 {
		t.Fatalf("chats %d, tasks %d", chats, tasks)
	}
	if _, err := conn.Exec(`INSERT INTO sources (name, kind, enabled, created_at, updated_at) VALUES ('x', 'fax', 0, 0, 0)`); err == nil {
		t.Fatal("an unknown kind is still refused")
	}
}
