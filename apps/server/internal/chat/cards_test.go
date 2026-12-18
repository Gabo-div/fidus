package chat

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/archive"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestACitedMessageBecomesACardOnlyWhenASearchFoundIt(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	box, _ := secretbox.New(bytes.Repeat([]byte{4}, secretbox.KeySize))
	w.svc.Archive = archive.New(w.db, box, time.Now)
	sent := time.Date(2026, 12, 16, 13, 29, 0, 0, time.UTC)
	w.svc.Archive.Add(ctx, w.mine.ID, 30, []archive.Entry{
		{ExternalID: "slack-1", ChatRef: "C1", ChatName: "general", Author: "Ana", Body: "The demo moved to Friday", Link: "https://slack.example/archives/C1/p1", SentAt: sent},
	})
	w.svc.Archive.Add(ctx, w.theirs.ID, 30, []archive.Entry{
		{ExternalID: "wa-9", ChatRef: "fam", ChatName: "Familia", Author: "Mamá", Body: "The oven is on Friday", SentAt: sent},
	})
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{
		{Reads: []agents.ToolCall{{Tool: "search_messages", Args: map[string]any{"query": "demo"}}}},
		{Reply: "Ana said it moved [m1], as she repeated [m1]. Mamá too [m2], and [m77]."},
	}
	msgs, err := w.svc.Send(ctx, c.ID, "When is the demo?")
	if err != nil {
		t.Fatal(err)
	}
	turns := w.agent.requests[1].Turns
	if result := turns[len(turns)-1].Text; !strings.Contains(result, "m1 ") {
		t.Fatalf("the search gives each message a ref: %s", result)
	}
	reply := msgs[len(msgs)-1]
	if reply.Role != RoleAgent || len(reply.Cards) != 1 {
		t.Fatalf("only the message the search found is a card, once: %+v", reply)
	}
	got := reply.Cards[0]
	want := Card{Ref: "m1", Source: "Slack", SourceKind: "slack", Chat: "general", Author: "Ana", Body: "The demo moved to Friday", Link: "https://slack.example/archives/C1/p1", SentAt: sent}
	if got != want {
		t.Fatalf("card\n got %+v\nwant %+v", got, want)
	}
	_, stored, _ := w.svc.Get(ctx, c.ID)
	if cards := stored[len(stored)-1].Cards; len(cards) != 1 || cards[0].Ref != "m1" {
		t.Fatalf("cards are kept with the conversation: %+v", stored[len(stored)-1])
	}
}

func TestTheAgentIsToldToCiteMessagesByRef(t *testing.T) {
	system := agents.ChatSystemFor(agents.ChatRequest{Today: time.Now(), Agent: "a"})
	if !strings.Contains(system, "[m12]") {
		t.Fatalf("the prompt does not explain refs:\n%s", system)
	}
}

func TestACitedTaskBecomesACardOnlyInTheAgentsLane(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	due := time.Date(2026, 12, 19, 3, 59, 0, 0, time.UTC)
	mine, _ := w.tasks.Create(ctx, tasks.New{Title: "Send the workbook", Status: tasks.StatusTodo, Area: "work", Priority: "high", Due: &due})
	theirs, _ := w.tasks.Create(ctx, tasks.New{Title: "Buy the oven", Status: tasks.StatusTodo, Area: "home"})
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{{Reply: fmt.Sprintf("Do [t%d] first [t%d], then [t%d] and [t999].", mine.ID, mine.ID, theirs.ID)}}
	msgs, err := w.svc.Send(ctx, c.ID, "What next?")
	if err != nil {
		t.Fatal(err)
	}
	reply := msgs[len(msgs)-1]
	if len(reply.Tasks) != 1 {
		t.Fatalf("only the task in the lane is a card, once: %+v", reply.Tasks)
	}
	got := reply.Tasks[0]
	if got.Ref != fmt.Sprintf("t%d", mine.ID) || got.ID != mine.ID || got.Title != "Send the workbook" || got.Status != tasks.StatusTodo ||
		got.Area != "work" || got.Priority != "high" || got.Due == nil || !got.Due.Equal(due) {
		t.Fatalf("card %+v", got)
	}
	w.tasks.Move(ctx, mine.ID, tasks.StatusDone, nil)
	_, stored, _ := w.svc.Get(ctx, c.ID)
	if cards := stored[len(stored)-1].Tasks; len(cards) != 1 || cards[0].Status != tasks.StatusDone {
		t.Fatalf("a task card shows the task as it is now: %+v", cards)
	}
}

func TestTheAgentIsToldToCiteTasksByRef(t *testing.T) {
	if system := agents.ChatSystemFor(agents.ChatRequest{Today: time.Now(), Agent: "a"}); !strings.Contains(system, "[t3]") {
		t.Fatalf("the prompt does not explain task refs:\n%s", system)
	}
}
