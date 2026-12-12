package sources

import (
	"context"
	"errors"
	"testing"
)

func TestConnectStoresTheAccountAndCredentials(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "Gmail", Kind: KindGmail})
	got, err := s.Connect(ctx, src.ID, "owner@example.com", []byte("sealed"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusConnected || got.Account != "owner@example.com" || got.LastError != "" {
		t.Fatalf("source %+v", got)
	}
	creds, err := s.Credentials(ctx, src.ID)
	if err != nil || string(creds) != "sealed" {
		t.Fatalf("creds %q err %v", creds, err)
	}
	if err := s.SetCursor(ctx, src.ID, "12345"); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Cursor(ctx, src.ID); c != "12345" {
		t.Fatalf("cursor %q", c)
	}
}

func TestTheSameAccountCannotBeConnectedTwice(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Name: "A", Kind: KindGmail})
	b, _ := s.Create(ctx, New{Name: "B", Kind: KindGmail})
	w, _ := s.Create(ctx, New{Name: "W", Kind: KindWhatsApp})
	s.Connect(ctx, a.ID, "owner@example.com", []byte("x"))
	if _, err := s.Connect(ctx, b.ID, "Owner@Example.com", []byte("y")); !errors.Is(err, ErrAccountInUse) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := s.Connect(ctx, w.ID, "owner@example.com", []byte("z")); err != nil {
		t.Fatalf("another kind may reuse the label: %v", err)
	}
	if _, err := s.Connect(ctx, a.ID, "owner@example.com", []byte("again")); err != nil {
		t.Fatalf("reconnecting the same source is fine: %v", err)
	}
}

func TestFailAndDisconnect(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "Gmail", Kind: KindGmail})
	s.Connect(ctx, src.ID, "owner@example.com", []byte("x"))
	s.SetCursor(ctx, src.ID, "9")
	if err := s.Fail(ctx, src.ID, "token revoked"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, src.ID)
	if got.Status != StatusError || got.LastError != "token revoked" {
		t.Fatalf("failed %+v", got)
	}
	got, err := s.Disconnect(ctx, src.ID)
	if err != nil || got.Status != StatusDisconnected || got.Account != "" || got.LastError != "" {
		t.Fatalf("disconnected %+v %v", got, err)
	}
	if creds, _ := s.Credentials(ctx, src.ID); creds != nil {
		t.Fatal("credentials are wiped")
	}
	if c, _ := s.Cursor(ctx, src.ID); c != "" {
		t.Fatal("cursor is reset")
	}
	if _, err := s.Connect(ctx, 999, "x", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestClearErrorOnlyClearsThatReason(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "WA", Kind: KindWhatsApp})
	s.Connect(ctx, src.ID, "+1", []byte("x"))
	s.Fail(ctx, src.ID, "agent answered 401")
	s.ClearError(ctx, src.ID, "logged out")
	if got, _ := s.Get(ctx, src.ID); got.Status != StatusError {
		t.Fatalf("another reason must stay: %+v", got)
	}
	s.ClearError(ctx, src.ID, "agent answered 401")
	if got, _ := s.Get(ctx, src.ID); got.Status != StatusConnected || got.LastError != "" {
		t.Fatalf("same reason clears: %+v", got)
	}
}
