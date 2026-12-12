package sources

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func newStore(t *testing.T) (*Store, *sql.DB) {
	conn := testutil.DB(t)
	return NewStore(conn, testutil.NewClock().Now), conn
}

func ptr[T any](v T) *T { return &v }

func provider(t *testing.T, conn *sql.DB, name string) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRow(`INSERT INTO ai_providers (name, kind, base_url, model, created_at, updated_at)
		VALUES (?, 'openai', 'https://x.example/v1', 'm', 0, 0) RETURNING id`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCreateRoutesASourceToAProvider(t *testing.T) {
	s, conn := newStore(t)
	ctx := context.Background()
	pid := provider(t, conn, "claude")
	src, err := s.Create(ctx, New{Name: "Gmail trabajo", Kind: KindGmail, Area: "trabajo", ProviderID: &pid, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if src.Name != "Gmail trabajo" || src.Kind != KindGmail || src.Area != "trabajo" || !src.Enabled || src.ProviderID == nil || *src.ProviderID != pid {
		t.Fatalf("got %+v", src)
	}
}

func TestAnEnabledSourceNeedsAProvider(t *testing.T) {
	s, conn := newStore(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, New{Name: "x", Kind: KindTelegram, Enabled: true}); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("create: %v", err)
	}
	src, err := s.Create(ctx, New{Name: "x", Kind: KindTelegram})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, src.ID, Patch{Enabled: ptr(true)}); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("enable without provider: %v", err)
	}
	pid := provider(t, conn, "p")
	src, err = s.Update(ctx, src.ID, Patch{Enabled: ptr(true), ProviderID: &pid})
	if err != nil || !src.Enabled {
		t.Fatalf("enable: %+v %v", src, err)
	}
	if _, err := s.Update(ctx, src.ID, Patch{ClearProvider: true}); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("clear provider while enabled: %v", err)
	}
	src, err = s.Update(ctx, src.ID, Patch{Enabled: ptr(false), ClearProvider: true})
	if err != nil || src.Enabled || src.ProviderID != nil {
		t.Fatalf("disable and clear: %+v %v", src, err)
	}
}

func TestUnknownProviderIsRejected(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	missing := int64(99)
	if _, err := s.Create(ctx, New{Name: "x", Kind: KindWhatsApp, ProviderID: &missing}); !errors.Is(err, ErrUnknownProvider) {
		t.Fatalf("create: %v", err)
	}
	src, _ := s.Create(ctx, New{Name: "x", Kind: KindWhatsApp})
	if _, err := s.Update(ctx, src.ID, Patch{ProviderID: &missing}); !errors.Is(err, ErrUnknownProvider) {
		t.Fatalf("update: %v", err)
	}
}

func TestUpdateKeepsUntouchedFields(t *testing.T) {
	s, conn := newStore(t)
	ctx := context.Background()
	pid := provider(t, conn, "p")
	src, _ := s.Create(ctx, New{Name: "a", Kind: KindGmail, Area: "personal", ProviderID: &pid, Enabled: true})
	src, err := s.Update(ctx, src.ID, Patch{Name: ptr("b")})
	if err != nil {
		t.Fatal(err)
	}
	if src.Name != "b" || src.Area != "personal" || !src.Enabled || *src.ProviderID != pid || src.Kind != KindGmail {
		t.Fatalf("got %+v", src)
	}
}

func TestListAndDelete(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	b, _ := s.Create(ctx, New{Name: "b", Kind: KindGmail})
	s.Create(ctx, New{Name: "a", Kind: KindTelegram})
	list, err := s.List(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "a" {
		t.Fatalf("list %+v, err %v", list, err)
	}
	if err := s.Delete(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := s.Update(ctx, b.ID, Patch{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
}
