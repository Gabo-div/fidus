package inbox

import (
	"bytes"
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestOnlyAnEnabledSourceBuffersAndDisablingDropsItsBuffer(t *testing.T) {
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{5}, secretbox.KeySize))
	ctx := context.Background()
	p, _ := providers.NewStore(conn, box, clock.Now).Create(ctx, providers.New{Name: "a", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m"})
	srcs := sources.NewStore(conn, clock.Now)
	s := NewStore(conn, clock.Now)
	a, _ := srcs.Create(ctx, sources.New{Name: "Phone", Kind: sources.KindWhatsApp, ProviderID: &p.ID})
	b, _ := srcs.Create(ctx, sources.New{Name: "Work phone", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &p.ID})

	if kept, err := s.AddIfEnabled(ctx, a.ID, msg("1")); err != nil || kept {
		t.Fatalf("a disabled source buffered a message: %v %v", kept, err)
	}
	if batch, _ := s.Poll(ctx, a, nil, ""); len(batch.Messages) != 0 {
		t.Fatalf("messages %+v", batch.Messages)
	}

	on := true
	a, _ = srcs.Update(ctx, a.ID, sources.Patch{Enabled: &on})
	if kept, err := s.AddIfEnabled(ctx, a.ID, msg("2")); err != nil || !kept {
		t.Fatalf("an enabled source must buffer: %v %v", kept, err)
	}
	s.AddIfEnabled(ctx, b.ID, msg("other"))

	off := false
	if _, err := srcs.Update(ctx, a.ID, sources.Patch{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	if batch, _ := s.Poll(ctx, a, nil, ""); len(batch.Messages) != 0 {
		t.Fatalf("disabling must drop the buffer: %+v", batch.Messages)
	}
	if batch, _ := s.Poll(ctx, b, nil, ""); len(batch.Messages) != 1 {
		t.Fatalf("another source keeps its buffer: %+v", batch.Messages)
	}
}
