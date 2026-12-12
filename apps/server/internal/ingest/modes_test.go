package ingest

import (
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestActiveModesGoToTheSourcesAgent(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	store := modes.NewStore(w.db, w.clock.Now)
	w.p.WithModes(store)
	m, _ := store.Create(ctx, modes.New{Name: "Exams", Instructions: "University comes first this week."})
	store.Create(ctx, modes.New{Name: "Off", Instructions: "not active"})
	store.SetActive(ctx, m.ID, true)
	w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "hola")})
	got := w.agent.requests[0].Modes
	if len(got) != 1 || got[0] != "Exams: University comes first this week." {
		t.Fatalf("modes %v", got)
	}
}
