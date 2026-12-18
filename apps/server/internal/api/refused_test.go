package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/chat"
)

func TestAChatTellsWhyTheProviderRefused(t *testing.T) {
	agent := &chatAgent{err: &agents.Refused{Status: 402, Message: "Insufficient credits"}}
	h, work := chatHarness(t, agent)
	c := decode[chat.Conversation](t, h.do("POST", "/api/chats", map[string]any{"provider_id": work.ID}))
	rec := h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "Hola"})
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "refused (402): Insufficient credits") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	rec = h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "Hola"}, "Accept", "text/event-stream")
	if !strings.Contains(rec.Body.String(), "refused (402): Insufficient credits") {
		t.Fatalf("error event:\n%s", rec.Body.String())
	}
}
