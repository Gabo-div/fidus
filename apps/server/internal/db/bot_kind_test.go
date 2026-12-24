package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

// The migration that makes room for bot accounts rebuilds sources; db.go's part of the rule that they are not
// sources is in the sources package.
func TestBotsAreNotSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	conn, err := openAt(path, 31)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO ai_providers (id, name, kind, base_url, model, created_at, updated_at) VALUES (3, 'a', 'openai', 'https://x.example', 'm', 0, 0)`,
		`INSERT INTO sources VALUES (1, 'Phone', 'telegram', 1, 3, 11, 12, 'allow', 'error', 13, '@me', x'0102', 'c9',
			'broken', 14, 'short', '@before', '42', '41', 90)`,
		`INSERT INTO source_chats (source_id, ref, name, kind, selected) VALUES (1, 'user:2', 'Ana', 'person', 1)`,
		`INSERT INTO integrations (id, name, manifest, created_at, updated_at) VALUES (1, 'Helper', '{}', 0, 0)`,
		`INSERT INTO integration_grants (id, integration_id, source_id, capabilities) VALUES (1, 1, 1, '["send.start"]')`,
		`INSERT INTO integration_grant_chats (grant_id, chat_ref) VALUES (1, 'user:2')`,
	} {
		if _, err := conn.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	before := []any{dump(t, conn, "sources"), dump(t, conn, "source_chats"), dump(t, conn, "integration_grants"),
		dump(t, conn, "integration_grant_chats")}
	conn.Close()

	conn, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	after := []any{dump(t, conn, "sources"), dump(t, conn, "source_chats"), dump(t, conn, "integration_grants"),
		dump(t, conn, "integration_grant_chats")}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("before %v\nafter  %v", before, after)
	}
	var indexed bool
	if err := conn.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'sources_provider')`).
		Scan(&indexed); err != nil || !indexed {
		t.Fatalf("the index on the agent is gone: %v", err)
	}
	insert := func(kind, account string) error {
		_, err := conn.Exec(`INSERT INTO sources (name, kind, enabled, account_id, created_at, updated_at) VALUES ('x', ?, 1, ?, 0, 0)`,
			kind, account)
		return err
	}
	if err := insert("telegram_bot", "555"); err != nil {
		t.Fatalf("a bot is on without an agent: %v", err)
	}
	if insert("telegram_bot", "555") == nil {
		t.Fatal("one bot twice")
	}
	if insert("telegram", "556") == nil {
		t.Fatal("any other source still needs an agent to be on")
	}
}

// dump is every column of every row, by name.
func dump(t *testing.T, conn *sql.DB, table string) []string {
	t.Helper()
	rows, err := conn.Query(`SELECT * FROM ` + table + ` ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		values := make([]any, len(names))
		into := make([]any, len(names))
		for i := range values {
			into[i] = &values[i]
		}
		if err := rows.Scan(into...); err != nil {
			t.Fatal(err)
		}
		row := map[string]any{}
		for i, name := range names {
			row[name] = values[i]
		}
		out = append(out, fmt.Sprint(row))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
