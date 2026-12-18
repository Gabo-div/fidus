package providers

import (
	"bytes"
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestAnAgentKeepsItsLastFailureUntilItAnswers(t *testing.T) {
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{3}, secretbox.KeySize))
	s := NewStore(conn, box, clock.Now)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "OpenRouter", Kind: KindOpenAI, BaseURL: "https://openrouter.ai/api/v1", Model: "m"})
	if err := s.Failed(ctx, p.ID, 402, "Insufficient credits"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, p.ID)
	if got.LastError != "Insufficient credits" || got.LastErrorStatus != 402 || got.LastErrorAt == nil || !got.LastErrorAt.Equal(clock.Now()) {
		t.Fatalf("after failing %+v", got)
	}
	if list, _ := s.List(ctx); list[0].LastError != "Insufficient credits" {
		t.Fatalf("listed %+v", list[0])
	}
	if err := s.Answered(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, p.ID); got.LastError != "" || got.LastErrorStatus != 0 || got.LastErrorAt != nil {
		t.Fatalf("after answering %+v", got)
	}
}
