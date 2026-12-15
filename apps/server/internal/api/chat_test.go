package api

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/chat"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

type chatAgent struct {
	reply agents.ChatReply
	err   error
}

func (c *chatAgent) Propose(context.Context, agents.Request) (agents.Proposal, error) {
	return agents.Proposal{}, nil
}
func (c *chatAgent) Chat(context.Context, agents.ChatRequest) (agents.ChatReply, error) {
	return c.reply, c.err
}

func chatHarness(t *testing.T, agent *chatAgent) (*harness, providers.Provider) {
	t.Helper()
	var work providers.Provider
	h := newHarnessWithDB(t, func(d *Deps, conn *sql.DB) {
		d.Chat = chat.New(conn, d.Tasks, d.Memory, d.Sources, d.Providers, nil, func(providers.Provider, string) agents.Client { return agent }, time.Now)
		work, _ = d.Providers.Create(context.Background(), providers.New{Name: "Work", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m", Areas: []string{"work"}})
	})
	h.login()
	return h, work
}

func TestTheOwnerChatsWithAnAgentAndAppliesWhatItProposes(t *testing.T) {
	agent := &chatAgent{reply: agents.ChatReply{Reply: "I can add it.", Actions: []agents.ToolCall{
		{Tool: "create_task", Args: map[string]any{"title": "Prepare the demo"}, Summary: "Create “Prepare the demo”"},
	}}}
	h, work := chatHarness(t, agent)
	rec := h.do("POST", "/api/chats", map[string]any{"provider_id": work.ID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	c := decode[chat.Conversation](t, rec)

	rec = h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "Add a demo task"})
	if rec.Code != http.StatusOK {
		t.Fatalf("send: %d %s", rec.Code, rec.Body)
	}
	sent := decode[SendChatResponse](t, rec)
	if len(sent.Messages) != 2 || len(sent.Messages[1].Actions) != 1 {
		t.Fatalf("sent %+v", sent)
	}
	action := sent.Messages[1].Actions[0]

	rec = h.do("POST", "/api/chats/"+itoa(c.ID)+"/actions/"+itoa(action.ID)+"/apply", nil)
	if rec.Code != http.StatusOK || decode[chat.Action](t, rec).Status != chat.ActionApplied {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	if code := h.do("POST", "/api/chats/"+itoa(c.ID)+"/actions/"+itoa(action.ID)+"/dismiss", nil).Code; code != http.StatusConflict {
		t.Fatalf("settling twice: %d", code)
	}
	list, _ := tasks.NewStore(h.db, time.Now).List(context.Background(), tasks.Filter{})
	if len(list) != 1 || list[0].Title != "Prepare the demo" {
		t.Fatalf("tasks %+v", list)
	}

	detail := decode[ConversationDetail](t, h.do("GET", "/api/chats/"+itoa(c.ID), nil))
	if detail.Conversation.Title != "Add a demo task" || len(detail.Messages) != 3 {
		t.Fatalf("detail %+v", detail)
	}
	all := decode[ConversationList](t, h.do("GET", "/api/chats", nil))
	if len(all.Conversations) != 1 {
		t.Fatalf("list %+v", all)
	}
	if rec := h.do("PATCH", "/api/chats/"+itoa(c.ID), map[string]any{"title": "Demo"}); rec.Code != http.StatusOK || decode[chat.Conversation](t, rec).Title != "Demo" {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body)
	}
	if code := h.do("DELETE", "/api/chats/"+itoa(c.ID), nil).Code; code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if code := h.do("GET", "/api/chats/"+itoa(c.ID), nil).Code; code != http.StatusNotFound {
		t.Fatalf("after delete: %d", code)
	}
}

func TestAChatRefusesWhatItCannotDo(t *testing.T) {
	agent := &chatAgent{err: context.DeadlineExceeded}
	h, work := chatHarness(t, agent)
	if code := h.do("POST", "/api/chats", map[string]any{"provider_id": 999}).Code; code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown agent: %d", code)
	}
	c := decode[chat.Conversation](t, h.do("POST", "/api/chats", map[string]any{"provider_id": work.ID}))
	if code := h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "  "}).Code; code != http.StatusUnprocessableEntity {
		t.Fatalf("empty: %d", code)
	}
	if rec := h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "Hi"}); rec.Code != http.StatusBadGateway {
		t.Fatalf("agent down: %d %s", rec.Code, rec.Body)
	}
	if code := h.do("POST", "/api/chats/"+itoa(c.ID)+"/actions/12345/apply", nil).Code; code != http.StatusNotFound {
		t.Fatalf("no such action: %d", code)
	}
}

func TestAChatNeedsASession(t *testing.T) {
	h := newHarness(t)
	for _, r := range [][2]string{{"GET", "/api/chats"}, {"POST", "/api/chats"}, {"POST", "/api/chats/1/messages"}, {"POST", "/api/chats/1/actions/1/apply"}} {
		if code := h.do(r[0], r[1], map[string]any{}).Code; code != http.StatusUnauthorized {
			t.Errorf("%s %s: %d", r[0], r[1], code)
		}
	}
}

type streamingAgent struct{ chatAgent }

func (s *streamingAgent) ChatStream(_ context.Context, _ agents.ChatRequest, onReply func(string)) (agents.ChatReply, error) {
	onReply("Hola, ")
	onReply("Ana")
	return s.reply, s.err
}

func TestATurnStreamsAsServerSentEvents(t *testing.T) {
	var work providers.Provider
	agent := &streamingAgent{chatAgent{reply: agents.ChatReply{Reply: "Hola, Ana"}}}
	h := newHarnessWithDB(t, func(d *Deps, conn *sql.DB) {
		d.Chat = chat.New(conn, d.Tasks, d.Memory, d.Sources, d.Providers, nil, func(providers.Provider, string) agents.Client { return agent }, time.Now)
		work, _ = d.Providers.Create(context.Background(), providers.New{Name: "Work", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m"})
	})
	h.login()
	c := decode[chat.Conversation](t, h.do("POST", "/api/chats", map[string]any{"provider_id": work.ID}))
	rec := h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "Hola"}, "Accept", "text/event-stream")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	body := rec.Body.String()
	for _, want := range []string{"event: message\ndata: {", `"role":"owner"`, "event: delta\ndata: {\"type\":\"delta\",\"text\":\"Hola, \"}", `"role":"agent"`, "event: done\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
	if strings.Index(body, `"role":"owner"`) > strings.Index(body, "event: delta") || strings.Index(body, "event: delta") > strings.Index(body, `"role":"agent"`) {
		t.Fatalf("events out of order:\n%s", body)
	}

	agent.err = context.DeadlineExceeded
	rec = h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "Otra"}, "Accept", "text/event-stream")
	if !strings.Contains(rec.Body.String(), "event: error\ndata: {\"error\":\"the agent did not answer; try again\"}") {
		t.Fatalf("error event:\n%s", rec.Body.String())
	}
	if code := h.do("POST", "/api/chats/99999/messages", map[string]any{"text": "x"}, "Accept", "text/event-stream").Code; code != http.StatusNotFound {
		t.Fatalf("unknown conversation: %d", code)
	}
}

func TestTheConversationPanelHasItsContext(t *testing.T) {
	h, work := chatHarness(t, &chatAgent{})
	c := decode[chat.Conversation](t, h.do("POST", "/api/chats", map[string]any{"provider_id": work.ID}))
	rec := h.do("GET", "/api/chats/"+itoa(c.ID)+"/context", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := decode[chat.Context](t, rec); got.Agent.Name != "Work" || len(got.Areas) != 1 {
		t.Fatalf("context %+v", got)
	}
	if code := h.do("GET", "/api/chats/999/context", nil).Code; code != http.StatusNotFound {
		t.Fatalf("unknown: %d", code)
	}
}

func TestTheOwnerChoosesHowLongASourceKeepsWhatItReads(t *testing.T) {
	h := newHarness(t)
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "WhatsApp", "kind": "whatsapp"}))
	if src.ArchiveDays != 30 {
		t.Fatalf("default %d", src.ArchiveDays)
	}
	rec := h.do("PATCH", "/api/sources/"+itoa(src.ID), map[string]any{"archive_days": 0})
	if rec.Code != http.StatusOK || decode[sources.Source](t, rec).ArchiveDays != 0 {
		t.Fatalf("off: %d %s", rec.Code, rec.Body)
	}
	if code := h.do("PATCH", "/api/sources/"+itoa(src.ID), map[string]any{"archive_days": 400}).Code; code != http.StatusUnprocessableEntity {
		t.Fatalf("too long: %d", code)
	}
}
