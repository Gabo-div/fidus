package api

import (
	"net/http"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/chat"
)

func TestTheOwnerSettlesAConversationAndReadsItsAnswer(t *testing.T) {
	h, work := chatHarness(t, &chatAgent{reply: agents.ChatReply{Reply: "Done."}})
	c := decode[chat.Conversation](t, h.do("POST", "/api/chats", map[string]any{"provider_id": work.ID}))
	if rec := h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "Hi"}); rec.Code != http.StatusOK {
		t.Fatalf("send: %d %s", rec.Code, rec.Body)
	}
	if list := decode[ConversationList](t, h.do("GET", "/api/chats", nil)); !list.Conversations[0].Unread {
		t.Fatalf("the answer is not unread: %+v", list)
	}
	if code := h.do("PUT", "/api/chats/"+itoa(c.ID)+"/seen", nil).Code; code != http.StatusNoContent {
		t.Fatalf("seen: %d", code)
	}
	if list := decode[ConversationList](t, h.do("GET", "/api/chats", nil)); list.Conversations[0].Unread {
		t.Fatal("still unread")
	}
	rec := h.do("PUT", "/api/chats/"+itoa(c.ID)+"/settled", map[string]any{"settled": true})
	if rec.Code != http.StatusOK || !decode[chat.Conversation](t, rec).Settled {
		t.Fatalf("settle: %d %s", rec.Code, rec.Body)
	}
	if code := h.do("PUT", "/api/chats/999/settled", map[string]any{"settled": true}).Code; code != http.StatusNotFound {
		t.Fatalf("settle a missing one: %d", code)
	}
	if code := h.do("PUT", "/api/chats/999/seen", nil).Code; code != http.StatusNotFound {
		t.Fatalf("seen a missing one: %d", code)
	}
}
