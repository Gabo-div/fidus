package sources

import (
	"context"
	"testing"
)

func TestAnotherAccountDoesNotResumeTheOldCursor(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "GitHub", Kind: KindGitHub})
	if _, err := s.ConnectIdentity(ctx, src.ID, "42", "@old", []byte("x")); err != nil {
		t.Fatal(err)
	}
	s.SetCursor(ctx, src.ID, "100")

	if _, err := s.ConnectIdentity(ctx, src.ID, "42", "@renamed", []byte("y")); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Cursor(ctx, src.ID); c != "100" {
		t.Fatalf("a reconnect of the same account must resume: %q", c)
	}

	if _, err := s.ConnectIdentity(ctx, src.ID, "43", "@other", []byte("z")); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Cursor(ctx, src.ID); c != "" {
		t.Fatalf("another account got the old cursor: %q", c)
	}
}

func TestAnotherAccountByNameDoesNotResumeTheOldCursor(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	src, _ := s.Create(ctx, New{Name: "Gmail", Kind: KindGmail})
	s.Connect(ctx, src.ID, "a@example.com", []byte("x"))
	s.SetCursor(ctx, src.ID, "7")

	s.Connect(ctx, src.ID, "A@example.com", []byte("y"))
	if c, _ := s.Cursor(ctx, src.ID); c != "7" {
		t.Fatalf("a reconnect of the same account must resume: %q", c)
	}

	s.Connect(ctx, src.ID, "b@example.com", []byte("z"))
	if c, _ := s.Cursor(ctx, src.ID); c != "" {
		t.Fatalf("another account got the old cursor: %q", c)
	}
}
