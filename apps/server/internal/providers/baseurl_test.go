package providers

import (
	"context"
	"testing"
)

func TestChangingTheBaseURLDropsTheSavedKey(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "a", Kind: KindOpenAI, BaseURL: "https://a.example/v1", Model: "m", APIKey: "old"})

	p, err := s.Update(ctx, p.ID, Patch{BaseURL: ptr(" https://a.example/v1/ "), Model: ptr("n")})
	if err != nil {
		t.Fatal(err)
	}
	if key, _ := s.APIKey(ctx, p.ID); key != "old" || !p.HasAPIKey {
		t.Fatalf("the same address keeps the key: %q %+v", key, p)
	}

	p, err = s.Update(ctx, p.ID, Patch{BaseURL: ptr("https://evil.example/v1")})
	if err != nil {
		t.Fatal(err)
	}
	if key, _ := s.APIKey(ctx, p.ID); key != "" || p.HasAPIKey || p.BaseURL != "https://evil.example/v1" {
		t.Fatalf("a new address must not get the old key: %q %+v", key, p)
	}

	p, err = s.Update(ctx, p.ID, Patch{BaseURL: ptr("https://b.example/v1"), APIKey: ptr("new")})
	if err != nil {
		t.Fatal(err)
	}
	if key, _ := s.APIKey(ctx, p.ID); key != "new" || p.BaseURL != "https://b.example/v1" {
		t.Fatalf("a new address with a new key keeps the new key: %q %+v", key, p)
	}
}
