package chat

import (
	"context"
	"errors"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
)

func TestAChatRefusalMarksTheAgentUntilItAnswers(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.err = &agents.Refused{Status: 402, Message: "Insufficient credits"}
	_, err := w.svc.Send(ctx, c.ID, "What is due?")
	var refused *agents.Refused
	if !errors.As(err, &refused) {
		t.Fatalf("want the refusal, got %v", err)
	}
	if agent, _ := w.svc.providers.Get(ctx, w.work.ID); agent.LastErrorStatus != 402 || agent.LastError != "Insufficient credits" {
		t.Fatalf("agent %+v", agent)
	}
	w.agent.err = nil
	if _, err := w.svc.Send(ctx, c.ID, "What is due?"); err != nil {
		t.Fatal(err)
	}
	if agent, _ := w.svc.providers.Get(ctx, w.work.ID); agent.LastError != "" {
		t.Fatalf("agent %+v", agent)
	}
}
