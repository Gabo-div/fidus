package ingest

import (
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestTheAgentSeesOnlyWhatTheOwnerDiscardedFromIt(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	mine, _ := w.tasks.Create(ctx, tasks.New{Title: "Weekly promo", SourceID: &w.src.ID})
	if err := w.tasks.Discard(ctx, mine.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.tasks.Explain(ctx, mine.ID, tasks.ReasonNoise, "newsletters are never tasks"); err != nil {
		t.Fatal(err)
	}
	var other int64
	if err := w.db.QueryRow(`INSERT INTO ai_providers (name, kind, base_url, model, created_at, updated_at) VALUES ('other', 'openai', 'x', 'm', 0, 0) RETURNING id`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	theirs, _ := w.tasks.Create(ctx, tasks.New{Title: "Their secret", AgentID: &other})
	if err := w.tasks.Discard(ctx, theirs.ID); err != nil {
		t.Fatal(err)
	}

	w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "hola")})
	got := w.agent.requests[0].Discarded
	want := []agents.Discarded{{Title: "Weekly promo", Reason: "noise", Note: "newsletters are never tasks"}}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("discarded %+v", got)
	}
}
