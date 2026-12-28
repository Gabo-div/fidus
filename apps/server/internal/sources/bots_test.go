package sources

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// bot is written as integrations writes one.
func bot(t *testing.T, conn *sql.DB) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRow(`INSERT INTO sources (name, kind, enabled, status, account, account_id, created_at, updated_at)
		VALUES ('@helper_bot', 'telegram_bot', 1, 'connected', '@helper_bot', '555', 0, 0) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestBotsAreNotSources(t *testing.T) {
	s, conn := newStore(t)
	ctx := context.Background()
	src, err := s.Create(ctx, New{Name: "Phone", Kind: KindWhatsApp})
	if err != nil {
		t.Fatal(err)
	}
	id := bot(t, conn)
	// What the live connection and the integrations take by id reaches it.
	if err := s.UpsertChats(ctx, id, []Chat{{Ref: "user:1", Name: "Ana", Kind: ChatPerson}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCursor(ctx, id, "7"); err != nil {
		t.Fatal(err)
	}
	if chats, err := s.Chats(ctx, id); err != nil || len(chats) != 1 {
		t.Fatalf("Chats = %v, %v", chats, err)
	}

	if list, err := s.List(ctx); err != nil || len(list) != 1 || list[0].ID != src.ID {
		t.Fatalf("List = %+v, %v", list, err)
	}
	name, on := "Mine", false
	for what, call := range map[string]func() error{
		"Get": func() error { _, err := s.Get(ctx, id); return err },
		"Update": func() error {
			_, err := s.Update(ctx, id, Patch{Name: &name, Enabled: &on})
			return err
		},
		"Delete":    func() error { return s.Delete(ctx, id) },
		"Enabled":   func() error { _, err := s.Enabled(ctx, id); return err },
		"SetFilter": func() error { _, err := s.SetFilter(ctx, id, FilterAllow, nil); return err },
		"AllowChat": func() error { return s.AllowChat(ctx, id, "user:1") },
	} {
		if err := call(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", what, err)
		}
	}
	if has, err := s.HasChat(ctx, id, "user:1"); err != nil || has {
		t.Fatalf("HasChat = %v, %v", has, err)
	}

	bots, err := s.Bots(ctx)
	if err != nil || len(bots) != 1 {
		t.Fatalf("Bots = %+v, %v", bots, err)
	}
	got := bots[0]
	if got.ID != id || got.Kind != KindTelegramBot || got.Name != "@helper_bot" || !got.Enabled || got.ProviderID != nil ||
		got.Status != StatusConnected || got.FilterMode != FilterAll {
		t.Fatalf("bot = %+v", got)
	}
}
