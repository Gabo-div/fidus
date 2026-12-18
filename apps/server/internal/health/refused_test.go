package health

import (
	"context"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestAnAgentThatRefusedSaysWhyAndWhatToDo(t *testing.T) {
	cases := []struct {
		status int
		fix    string
	}{
		{402, "credits"},
		{401, "key"},
		{403, "key"},
		{429, "limit"},
		{0, "Agents"},
	}
	for _, c := range cases {
		w := setup(t, ready)
		ctx := context.Background()
		agent, _ := w.providers.Create(ctx, providers.New{Name: "OpenRouter", Kind: providers.KindOpenAI, BaseURL: "https://openrouter.ai/api/v1", Model: "m"})
		w.providers.Failed(ctx, agent.ID, c.status, "the reason it gave")
		i := find(run(t, w), AreaAgents, "OpenRouter")
		if i == nil || i.Severity != SeverityError || !strings.Contains(i.Message, "the reason it gave") || !strings.Contains(i.Fix, c.fix) || i.Link != "/agents" {
			t.Fatalf("status %d: %+v", c.status, i)
		}
	}
}

func TestASourceWaitingForItsAgentIsNotToldToReconnect(t *testing.T) {
	w := setup(t, ready)
	ctx := context.Background()
	agent, _ := w.providers.Create(ctx, providers.New{Name: "OpenRouter", Kind: providers.KindOpenAI, BaseURL: "https://openrouter.ai/api/v1", Model: "m"})
	src, _ := w.sources.Create(ctx, sources.New{Name: "WhatsApp", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &agent.ID})
	w.sources.Connect(ctx, src.ID, "+1", []byte("x"))
	w.sources.MarkRead(ctx, src.ID, w.clock.Now())
	w.sources.Fail(ctx, src.ID, "agent for WhatsApp: agent answered 402")
	w.providers.Failed(ctx, agent.ID, 402, "Insufficient credits")
	i := find(run(t, w), AreaSources, "WhatsApp")
	if i == nil || i.Severity != SeverityWarning || !strings.Contains(i.Message, "OpenRouter") || strings.Contains(i.Fix, "Reconnect") {
		t.Fatalf("issue %+v", i)
	}
}
