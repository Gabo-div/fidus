package providers

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func newStore(t *testing.T) (*Store, *sql.DB) {
	conn := testutil.DB(t)
	box, _ := secretbox.New(bytes.Repeat([]byte{7}, secretbox.KeySize))
	return NewStore(conn, box, testutil.NewClock().Now), conn
}

func ptr[T any](v T) *T { return &v }

func TestCreateStoresTheKeyEncrypted(t *testing.T) {
	s, conn := newStore(t)
	ctx := context.Background()
	p, err := s.Create(ctx, New{Name: "OpenRouter", Kind: KindOpenAI, BaseURL: "https://openrouter.ai/api/v1", Model: "x/y", APIKey: "sk-secret-value"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.HasAPIKey || p.Name != "OpenRouter" || p.Kind != KindOpenAI || p.Model != "x/y" {
		t.Fatalf("got %+v", p)
	}
	var raw []byte
	if err := conn.QueryRow(`SELECT api_key FROM ai_providers WHERE id = ?`, p.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("sk-secret-value")) {
		t.Fatal("api key stored in plaintext")
	}
	key, err := s.APIKey(ctx, p.ID)
	if err != nil || key != "sk-secret-value" {
		t.Fatalf("key %q, err %v", key, err)
	}
}

func TestAKeyCopiedToAnotherProviderDoesNotOpen(t *testing.T) {
	s, conn := newStore(t)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Name: "a", Kind: KindOpenAI, BaseURL: "https://a.example/v1", Model: "m", APIKey: "key-a"})
	b, _ := s.Create(ctx, New{Name: "b", Kind: KindOpenAI, BaseURL: "https://b.example/v1", Model: "m"})
	if _, err := conn.Exec(`UPDATE ai_providers SET api_key = (SELECT api_key FROM ai_providers WHERE id = ?) WHERE id = ?`, a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.APIKey(ctx, b.ID); err == nil {
		t.Fatal("a key moved between providers must not open")
	}
}

func TestProviderWithoutKey(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	p, err := s.Create(ctx, New{Name: "Claude", Kind: KindClaudeCode, BaseURL: "http://claude:8080", Model: "haiku"})
	if err != nil {
		t.Fatal(err)
	}
	if p.HasAPIKey {
		t.Fatal("no key was given")
	}
	if key, err := s.APIKey(ctx, p.ID); err != nil || key != "" {
		t.Fatalf("key %q, err %v", key, err)
	}
}

func TestUpdateReplacesOrClearsTheKey(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "a", Kind: KindOpenAI, BaseURL: "https://a.example/v1", Model: "m", APIKey: "old"})

	p, err := s.Update(ctx, p.ID, Patch{Model: ptr("n"), APIKey: ptr("new")})
	if err != nil {
		t.Fatal(err)
	}
	if key, _ := s.APIKey(ctx, p.ID); key != "new" || p.Model != "n" || p.Name != "a" {
		t.Fatalf("key %q, provider %+v", key, p)
	}

	p, err = s.Update(ctx, p.ID, Patch{ClearAPIKey: true})
	if err != nil {
		t.Fatal(err)
	}
	if key, _ := s.APIKey(ctx, p.ID); key != "" || p.HasAPIKey {
		t.Fatalf("key %q, provider %+v", key, p)
	}
}

func TestListAndDelete(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Name: "b-second", Kind: KindOpenAI, BaseURL: "https://a.example/v1", Model: "m"})
	s.Create(ctx, New{Name: "a-first", Kind: KindOpenAI, BaseURL: "https://a.example/v1", Model: "m"})
	list, err := s.List(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "a-first" {
		t.Fatalf("list %+v, err %v", list, err)
	}
	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := s.Update(ctx, a.ID, Patch{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
}

func TestDeleteRefusesAProviderInUse(t *testing.T) {
	s, conn := newStore(t)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "a", Kind: KindOpenAI, BaseURL: "https://a.example/v1", Model: "m"})
	if _, err := conn.Exec(`INSERT INTO sources (name, kind, enabled, provider_id, created_at, updated_at) VALUES ('s', 'gmail', 1, ?, 0, 0)`, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, p.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("got %v", err)
	}
}

func TestAnAgentOwnsAListOfAreas(t *testing.T) {
	s, conn := newStore(t)
	ctx := context.Background()
	p, err := s.Create(ctx, New{Name: "DeepSeek", Kind: KindOpenAI, BaseURL: "https://x/v1", Model: "m", Areas: []string{" University", "personal", "university", "", "Dolita"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(p.Areas, ",") != "Dolita,personal,University" {
		t.Fatalf("areas %q", p.Areas)
	}
	p, _ = s.Update(ctx, p.ID, Patch{Areas: &[]string{"Courses"}})
	if strings.Join(p.Areas, ",") != "Courses" {
		t.Fatalf("after update %q", p.Areas)
	}
	p, _ = s.Update(ctx, p.ID, Patch{Name: ptr("Personal agent")})
	list, _ := s.List(ctx)
	if len(list) != 1 || strings.Join(list[0].Areas, ",") != "Courses" || p.Name != "Personal agent" {
		t.Fatalf("list %+v", list)
	}
	other, _ := s.Create(ctx, New{Name: "Bare", Kind: KindOpenAI, BaseURL: "https://x/v1", Model: "m"})
	if other.Areas == nil || len(other.Areas) != 0 {
		t.Fatalf("an agent without areas has %#v", other.Areas)
	}
	s.Delete(ctx, p.ID)
	var left int
	conn.QueryRow(`SELECT COUNT(*) FROM agent_areas`).Scan(&left)
	if left != 0 {
		t.Fatal("areas outlived their agent")
	}
}

func TestTheItemsOfADeletedAgentReachNoOtherAgent(t *testing.T) {
	s, conn := newStore(t)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "old", Kind: KindOpenAI, BaseURL: "https://x/v1", Model: "m"})
	for _, q := range []string{
		`INSERT INTO tasks (title, status, area, position, created_at, updated_at, agent_id) VALUES ('t', 'todo', '', 1, 0, 0, ?)`,
		`INSERT INTO memory_facts (text, area, status, created_at, updated_at, agent_id) VALUES ('f', '', 'confirmed', 0, 0, ?)`,
	} {
		if _, err := conn.Exec(q, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Delete(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	var tasks, facts int64
	conn.QueryRow(`SELECT agent_id FROM tasks`).Scan(&tasks)
	conn.QueryRow(`SELECT agent_id FROM memory_facts`).Scan(&facts)
	if tasks != 0 || facts != 0 {
		t.Fatalf("agent ids %d %d", tasks, facts)
	}
}
