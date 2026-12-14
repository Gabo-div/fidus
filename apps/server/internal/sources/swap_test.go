package sources

import (
	"context"
	"testing"
)

func TestSwapCredentialsOnlyReplacesTheCredentialsItRead(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "Gmail", Kind: KindGmail})
	s.Connect(ctx, src.ID, "owner@example.com", []byte("old"))

	if ok, err := s.SwapCredentials(ctx, src.ID, []byte("old"), []byte("refreshed")); err != nil || !ok {
		t.Fatalf("swap of the current credentials: %v %v", ok, err)
	}
	if creds, _ := s.Credentials(ctx, src.ID); string(creds) != "refreshed" {
		t.Fatalf("creds %q", creds)
	}

	s.Connect(ctx, src.ID, "other@example.com", []byte("other"))
	if ok, err := s.SwapCredentials(ctx, src.ID, []byte("refreshed"), []byte("stale")); err != nil || ok {
		t.Fatalf("a reconnect must win: %v %v", ok, err)
	}
	if creds, _ := s.Credentials(ctx, src.ID); string(creds) != "other" {
		t.Fatalf("creds %q", creds)
	}

	s.Disconnect(ctx, src.ID)
	if ok, err := s.SwapCredentials(ctx, src.ID, []byte("other"), []byte("stale")); err != nil || ok {
		t.Fatalf("a disconnect must win: %v %v", ok, err)
	}
	if creds, _ := s.Credentials(ctx, src.ID); creds != nil {
		t.Fatalf("creds %q", creds)
	}
}

func TestAdvanceCursorOnlyForTheCredentialsItRead(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "Gmail", Kind: KindGmail})
	s.Connect(ctx, src.ID, "owner@example.com", []byte("old"))
	if ok, err := s.AdvanceCursor(ctx, src.ID, []byte("old"), "100"); err != nil || !ok {
		t.Fatalf("advance: %v %v", ok, err)
	}
	if c, _ := s.Cursor(ctx, src.ID); c != "100" {
		t.Fatalf("cursor %q", c)
	}
	s.Disconnect(ctx, src.ID)
	if ok, err := s.AdvanceCursor(ctx, src.ID, []byte("old"), "200"); err != nil || ok {
		t.Fatalf("a disconnect must win: %v %v", ok, err)
	}
	if c, _ := s.Cursor(ctx, src.ID); c != "" {
		t.Fatalf("cursor %q", c)
	}
}
