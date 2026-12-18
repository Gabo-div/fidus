package ingest

import (
	"context"
	"errors"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
)

func TestAnAgentThatFailsIsMarkedUntilItAnswers(t *testing.T) {
	w := setup(t, "whatsapp")
	ctx := context.Background()
	w.agent.err = &agents.Refused{Status: 402, Message: "Insufficient credits"}
	_, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "uno")})
	var failed *AgentError
	if !errors.As(err, &failed) || failed.AgentID != *w.src.ProviderID {
		t.Fatalf("want an agent error, got %v", err)
	}
	agent, _ := w.p.providers.Get(ctx, *w.src.ProviderID)
	if agent.LastErrorStatus != 402 || agent.LastError != "Insufficient credits" {
		t.Fatalf("agent %+v", agent)
	}

	w.agent.err = nil
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "uno")}); err != nil {
		t.Fatal(err)
	}
	if agent, _ := w.p.providers.Get(ctx, *w.src.ProviderID); agent.LastError != "" || agent.LastErrorStatus != 0 {
		t.Fatalf("agent %+v", agent)
	}
}

func TestAnAgentFailureWithoutAStatusKeepsItsText(t *testing.T) {
	w := setup(t, "whatsapp")
	ctx := context.Background()
	w.agent.err = errors.New("agent did not answer with the expected JSON")
	w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "uno")})
	agent, _ := w.p.providers.Get(ctx, *w.src.ProviderID)
	if agent.LastErrorStatus != 0 || agent.LastError != "agent did not answer with the expected JSON" {
		t.Fatalf("agent %+v", agent)
	}
}
