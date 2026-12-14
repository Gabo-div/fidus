package db

import (
	"path/filepath"
	"testing"
)

func TestASourceCanReadAnyAddressAndKeepsTheRowsBeforeIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	conn, err := openAt(path, 15)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO sources (id, name, kind, enabled, created_at, updated_at) VALUES (1, 'Work', 'slack', 0, 0, 0)`,
		`INSERT INTO source_chats (source_id, ref, name, kind) VALUES (1, 'C1', 'general', 'group')`,
		`INSERT INTO tasks (title, status, position, created_at, updated_at, source_id) VALUES ('Reply', 'todo', 1, 0, 0, 1)`,
	} {
		if _, err := conn.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(`INSERT INTO sources (name, kind, enabled, created_at, updated_at) VALUES ('API', 'feed', 0, 0, 0)`); err == nil {
		t.Fatal("feed is not a kind yet before the migration")
	}
	conn.Close()

	conn, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`INSERT INTO sources (name, kind, enabled, created_at, updated_at) VALUES ('API', 'feed', 0, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	var chats, tasks int
	conn.QueryRow(`SELECT COUNT(*) FROM source_chats WHERE source_id = 1`).Scan(&chats)
	conn.QueryRow(`SELECT COUNT(*) FROM tasks WHERE source_id = 1`).Scan(&tasks)
	if chats != 1 || tasks != 1 {
		t.Fatalf("chats %d, tasks %d", chats, tasks)
	}
}
