package syncer

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

type refusing struct{}

func (refusing) Propose(context.Context, agents.Request) (agents.Proposal, error) {
	return agents.Proposal{}, &agents.Refused{Status: 402, Message: "Insufficient credits"}
}

func TestAnAgentThatRefusesDoesNotBreakTheSource(t *testing.T) {
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{2}, secretbox.KeySize))
	prov := providers.NewStore(conn, box, clock.Now)
	srcs := sources.NewStore(conn, clock.Now)
	ctx := context.Background()
	p, _ := prov.Create(ctx, providers.New{Name: "a", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m"})
	src, _ := srcs.Create(ctx, sources.New{Name: "Gmail", Kind: sources.KindGmail, Enabled: true, ProviderID: &p.ID})
	sealed, _ := Seal(box, src.ID, []byte("token-1"))
	srcs.Connect(ctx, src.ID, "owner@example.com", sealed)
	pipeline := ingest.New(conn, srcs, tasks.NewStore(conn, clock.Now), memory.NewStore(conn, clock.Now), prov, func(providers.Provider, string) agents.Client { return refusing{} }, clock.Now)
	poller := &fakePoller{batch: Batch{Messages: []ingest.Message{{ExternalID: "m1", Body: "hola", SentAt: time.Now(), Kind: tasks.ContextEmail}}, Cursor: "1"}}
	s := New(srcs, box, pipeline, map[sources.Kind]Poller{sources.KindGmail: poller})

	if _, err := s.SyncSource(ctx, src.ID); err == nil {
		t.Fatal("the refusal surfaces")
	}
	got, _ := srcs.Get(ctx, src.ID)
	if got.Status != sources.StatusConnected || got.LastError != "" {
		t.Fatalf("the source is fine, its agent is not: %+v", got)
	}
	if c, _ := srcs.Cursor(ctx, src.ID); c != "" {
		t.Fatalf("the messages are read again once the agent answers, cursor %q", c)
	}
}
