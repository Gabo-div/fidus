package chat

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/archive"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

type scripted struct {
	replies  []agents.ChatReply
	requests []agents.ChatRequest
	err      error
}

func (s *scripted) Propose(context.Context, agents.Request) (agents.Proposal, error) {
	return agents.Proposal{}, nil
}

func (s *scripted) Chat(_ context.Context, r agents.ChatRequest) (agents.ChatReply, error) {
	s.requests = append(s.requests, r)
	if s.err != nil {
		return agents.ChatReply{}, s.err
	}
	if len(s.replies) == 0 {
		return agents.ChatReply{Reply: "…"}, nil
	}
	r0 := s.replies[0]
	if len(s.replies) > 1 {
		s.replies = s.replies[1:]
	}
	return r0, nil
}

type world struct {
	svc    *Service
	agent  *scripted
	tasks  *tasks.Store
	memory *memory.Store
	db     *sql.DB
	work   providers.Provider
	other  providers.Provider
	mine   sources.Source
	theirs sources.Source
}

func setup(t *testing.T) *world {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{1}, secretbox.KeySize))
	prov := providers.NewStore(conn, box, clock.Now)
	srcs := sources.NewStore(conn, clock.Now)
	ctx := context.Background()
	work, _ := prov.Create(ctx, providers.New{Name: "Work", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m", Areas: []string{"work"}, Instructions: "Answer in English"})
	other, _ := prov.Create(ctx, providers.New{Name: "Home", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m", Areas: []string{"home"}})
	mine, _ := srcs.Create(ctx, sources.New{Name: "Slack", Kind: sources.KindSlack, Enabled: true, ProviderID: &work.ID})
	theirs, _ := srcs.Create(ctx, sources.New{Name: "WhatsApp", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &other.ID})
	w := &world{agent: &scripted{}, tasks: tasks.NewStore(conn, clock.Now), memory: memory.NewStore(conn, clock.Now), db: conn, work: work, other: other, mine: mine, theirs: theirs}
	w.svc = New(conn, w.tasks, w.memory, srcs, prov, nil, func(providers.Provider, string) agents.Client { return w.agent }, clock.Now)
	return w
}

func TestAConversationIsKeptWithItsAgentAndTitledByItsFirstMessage(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, err := w.svc.Create(ctx, w.work.ID)
	if err != nil {
		t.Fatal(err)
	}
	w.agent.replies = []agents.ChatReply{{Reply: "Hi! You have nothing due."}}
	got, err := w.svc.Send(ctx, c.ID, "  What is due this week? I want to plan the sprint before the review on Friday.  ")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Role != RoleOwner || got[1].Role != RoleAgent || got[1].Text != "Hi! You have nothing due." {
		t.Fatalf("messages %+v", got)
	}
	c, msgs, _ := w.svc.Get(ctx, c.ID)
	if c.Title != "What is due this week? I want to plan the sprint before the…" || len(msgs) != 2 {
		t.Fatalf("conversation %+v %d", c, len(msgs))
	}
	r := w.agent.requests[0]
	if r.Agent != "Work" || r.Instructions != "Answer in English" || len(r.Areas) != 1 || r.Turns[0].Text != "What is due this week? I want to plan the sprint before the review on Friday." {
		t.Fatalf("request %+v", r)
	}
	if c, _ := w.svc.Rename(ctx, c.ID, "Sprint"); c.Title != "Sprint" {
		t.Fatalf("renamed %+v", c)
	}
	list, _ := w.svc.List(ctx)
	if len(list) != 1 || list[0].ProviderID != w.work.ID {
		t.Fatalf("list %+v", list)
	}
	if err := w.svc.Delete(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.svc.Get(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestReadsOnlySeeTheAgentsLaneAndComeBackFenced(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	w.tasks.Create(ctx, tasks.New{Title: "Review the PR", Status: tasks.StatusTodo, SourceID: &w.mine.ID})
	w.tasks.Create(ctx, tasks.New{Title: "Buy milk", Status: tasks.StatusTodo, SourceID: &w.theirs.ID})
	w.tasks.Create(ctx, tasks.New{Title: "Plan the offsite", Status: tasks.StatusTodo, Area: "work"})
	w.tasks.Create(ctx, tasks.New{Title: "Paint the fence", Status: tasks.StatusTodo, Area: "home"})
	w.memory.Create(ctx, memory.New{Text: "Ana leads the platform team", Status: memory.StatusConfirmed, SourceID: &w.mine.ID})
	w.memory.Create(ctx, memory.New{Text: "My sister lives in Lima", Status: memory.StatusConfirmed, SourceID: &w.theirs.ID})
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{
		{Reads: []agents.ToolCall{{Tool: "list_tasks", Args: map[string]any{}}, {Tool: "list_facts", Args: map[string]any{}}}},
		{Reply: "You have two."},
	}
	if _, err := w.svc.Send(ctx, c.ID, "What do I have?"); err != nil {
		t.Fatal(err)
	}
	if len(w.agent.requests) != 2 {
		t.Fatalf("calls %d", len(w.agent.requests))
	}
	turns := w.agent.requests[1].Turns
	result := turns[len(turns)-1]
	if result.Role != agents.TurnTool {
		t.Fatalf("turns %+v", turns)
	}
	for _, want := range []string{"Review the PR", "Plan the offsite", "Ana leads"} {
		if !strings.Contains(result.Text, want) {
			t.Errorf("missing %q in %s", want, result.Text)
		}
	}
	for _, hidden := range []string{"Buy milk", "Paint the fence", "sister"} {
		if strings.Contains(result.Text, hidden) {
			t.Errorf("another lane leaked %q", hidden)
		}
	}
}

func TestAnActionWaitsForTheOwnerAndThenStaysInTheAgentsLane(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{{
		Reply:   "I can add it.",
		Actions: []agents.ToolCall{{Tool: "create_task", Args: map[string]any{"title": "Prepare the demo", "area": "Work", "priority": "high", "due": "2026-12-18"}, Summary: "Create “Prepare the demo” for Friday"}},
	}}
	msgs, err := w.svc.Send(ctx, c.ID, "Add a task to prepare the demo for Friday")
	if err != nil {
		t.Fatal(err)
	}
	actions := msgs[len(msgs)-1].Actions
	if len(actions) != 1 || actions[0].Status != ActionPending || actions[0].Summary != "Create “Prepare the demo” for Friday" {
		t.Fatalf("actions %+v", actions)
	}
	if list, _ := w.tasks.List(ctx, tasks.Filter{}); len(list) != 0 {
		t.Fatal("a task was made before the owner applied it")
	}
	a, err := w.svc.Apply(ctx, c.ID, actions[0].ID)
	if err != nil || a.Status != ActionApplied {
		t.Fatalf("apply %+v %v", a, err)
	}
	list, _ := w.tasks.List(ctx, tasks.Filter{})
	if len(list) != 1 || list[0].Status != tasks.StatusTodo || list[0].Area != "work" || list[0].Priority != "high" || list[0].Due == nil || list[0].AgentID == nil || *list[0].AgentID != w.work.ID {
		t.Fatalf("task %+v", list)
	}
	if _, err := w.svc.Apply(ctx, c.ID, actions[0].ID); !errors.Is(err, ErrSettled) {
		t.Fatalf("applying twice: %v", err)
	}
	_, all, _ := w.svc.Get(ctx, c.ID)
	if last := all[len(all)-1]; last.Role != RoleTool || !strings.Contains(last.Text, "Applied") {
		t.Fatalf("the agent is not told: %+v", last)
	}
}

func TestAnActionOnAnotherLaneIsNeverOffered(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	milk, _ := w.tasks.Create(ctx, tasks.New{Title: "Buy milk", Status: tasks.StatusTodo, SourceID: &w.theirs.ID})
	mine, _ := w.tasks.Create(ctx, tasks.New{Title: "Review the PR", Status: tasks.StatusTodo, SourceID: &w.mine.ID})
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{{Reply: "Done.", Actions: []agents.ToolCall{
		{Tool: "delete_task", Args: map[string]any{"id": float64(milk.ID)}, Summary: "Delete Buy milk"},
		{Tool: "format_disk", Args: map[string]any{}, Summary: "Format"},
		{Tool: "move_task", Args: map[string]any{"id": float64(mine.ID), "status": "review"}, Summary: "Back to review"},
		{Tool: "move_task", Args: map[string]any{"id": float64(mine.ID), "status": "done"}, Summary: "Close Review the PR"},
	}}}
	msgs, _ := w.svc.Send(ctx, c.ID, "Clean up")
	actions := msgs[len(msgs)-1].Actions
	if len(actions) != 1 || actions[0].Summary != "Close Review the PR" {
		t.Fatalf("offered %+v", actions)
	}
	if _, err := w.tasks.Get(ctx, milk.ID); err != nil {
		t.Fatal("another lane's task was touched")
	}
}

func TestAnActionChecksTheLaneAgainWhenApplied(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	task, _ := w.tasks.Create(ctx, tasks.New{Title: "Plan the offsite", Status: tasks.StatusTodo, Area: "work"})
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{{Actions: []agents.ToolCall{{Tool: "delete_task", Args: map[string]any{"id": float64(task.ID)}, Summary: "Delete the offsite"}}}}
	msgs, _ := w.svc.Send(ctx, c.ID, "Delete it")
	area := "home"
	w.tasks.Update(ctx, task.ID, tasks.Patch{Area: &area})
	a, err := w.svc.Apply(ctx, c.ID, msgs[len(msgs)-1].Actions[0].ID)
	if err != nil || a.Status != ActionFailed {
		t.Fatalf("applied out of lane: %+v %v", a, err)
	}
	if _, err := w.tasks.Get(ctx, task.ID); err != nil {
		t.Fatal("the task was deleted")
	}
}

func TestADismissedActionChangesNothing(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	task, _ := w.tasks.Create(ctx, tasks.New{Title: "Plan the offsite", Status: tasks.StatusTodo, Area: "work"})
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{{Actions: []agents.ToolCall{{Tool: "move_task", Args: map[string]any{"id": float64(task.ID), "status": "done"}, Summary: "Close it"}}}}
	msgs, _ := w.svc.Send(ctx, c.ID, "Close it")
	a, err := w.svc.Dismiss(ctx, c.ID, msgs[len(msgs)-1].Actions[0].ID)
	if err != nil || a.Status != ActionDismissed {
		t.Fatalf("dismiss %+v %v", a, err)
	}
	if got, _ := w.tasks.Get(ctx, task.ID); got.Status != tasks.StatusTodo {
		t.Fatalf("status %s", got.Status)
	}
}

func TestEveryWriteToolDoesWhatItSays(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	proposal, _ := w.tasks.Create(ctx, tasks.New{Title: "Proposed one", Status: tasks.StatusReview, SourceID: &w.mine.ID})
	junk, _ := w.tasks.Create(ctx, tasks.New{Title: "Junk", Status: tasks.StatusReview, SourceID: &w.mine.ID})
	edit, _ := w.tasks.Create(ctx, tasks.New{Title: "Old title", Status: tasks.StatusTodo, Area: "work"})
	gone, _ := w.tasks.Create(ctx, tasks.New{Title: "Gone", Status: tasks.StatusTodo, Area: "work"})
	c, _ := w.svc.Create(ctx, w.work.ID)
	id := func(t tasks.Task) float64 { return float64(t.ID) }
	w.agent.replies = []agents.ChatReply{{Actions: []agents.ToolCall{
		{Tool: "accept_task", Args: map[string]any{"id": id(proposal)}, Summary: "a"},
		{Tool: "discard_task", Args: map[string]any{"id": id(junk)}, Summary: "b"},
		{Tool: "update_task", Args: map[string]any{"id": id(edit), "title": "New title", "due": "2026-12-20T10:00"}, Summary: "c"},
		{Tool: "delete_task", Args: map[string]any{"id": id(gone)}, Summary: "d"},
		{Tool: "add_fact", Args: map[string]any{"text": "Demo day is the 18th", "area": "work"}, Summary: "e"},
	}}}
	msgs, _ := w.svc.Send(ctx, c.ID, "Do all of it")
	for _, a := range msgs[len(msgs)-1].Actions {
		if got, err := w.svc.Apply(ctx, c.ID, a.ID); err != nil || got.Status != ActionApplied {
			t.Fatalf("%s: %+v %v", a.Tool, got, err)
		}
	}
	if got, _ := w.tasks.Get(ctx, proposal.ID); got.Status != tasks.StatusTodo {
		t.Errorf("accept: %s", got.Status)
	}
	if _, err := w.tasks.Get(ctx, junk.ID); err == nil {
		t.Error("discard kept it")
	}
	if got, _ := w.tasks.Get(ctx, edit.ID); got.Title != "New title" || got.Due == nil {
		t.Errorf("update: %+v", got)
	}
	if _, err := w.tasks.Get(ctx, gone.ID); err == nil {
		t.Error("delete kept it")
	}
	facts, _ := w.memory.List(ctx, memory.Filter{})
	if len(facts) != 1 || facts[0].Status != memory.StatusConfirmed || facts[0].AgentID == nil || *facts[0].AgentID != w.work.ID {
		t.Errorf("fact %+v", facts)
	}
}

func TestTheAgentCannotReadForever(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{{Reads: []agents.ToolCall{{Tool: "list_tasks", Args: map[string]any{}}}}}
	msgs, err := w.svc.Send(ctx, c.ID, "Loop")
	if err != nil {
		t.Fatal(err)
	}
	if len(w.agent.requests) != maxRounds {
		t.Fatalf("calls %d", len(w.agent.requests))
	}
	if last := msgs[len(msgs)-1]; last.Role != RoleAgent || last.Text == "" {
		t.Fatalf("last %+v", last)
	}
}

func TestAnAgentThatFailsLeavesTheOwnersMessage(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.err = errors.New("boom")
	if _, err := w.svc.Send(ctx, c.ID, "Hello"); err == nil {
		t.Fatal("no error")
	}
	_, msgs, _ := w.svc.Get(ctx, c.ID)
	if len(msgs) != 1 || msgs[0].Role != RoleOwner {
		t.Fatalf("messages %+v", msgs)
	}
}

type streaming struct{ scripted }

func (s *streaming) ChatStream(ctx context.Context, r agents.ChatRequest, onReply func(string)) (agents.ChatReply, error) {
	reply, err := s.Chat(ctx, r)
	if err == nil && reply.Reply != "" {
		half := len(reply.Reply) / 2
		onReply(reply.Reply[:half])
		onReply(reply.Reply[half:])
	}
	return reply, err
}

func TestATurnIsToldAsItHappens(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	agent := &streaming{scripted{replies: []agents.ChatReply{
		{Reply: "Let me look", Reads: []agents.ToolCall{{Tool: "list_tasks", Args: map[string]any{}}}},
		{Reply: "Nothing due"},
	}}}
	w.svc.clients = func(providers.Provider, string) agents.Client { return agent }
	c, _ := w.svc.Create(ctx, w.work.ID)
	var got []string
	msgs, err := w.svc.SendStream(ctx, c.ID, "What is due?", func(e Event) {
		switch e.Type {
		case EventMessage:
			got = append(got, "message:"+string(e.Message.Role))
		case EventReading:
			got = append(got, "reading:"+strings.Join(e.Tools, ","))
		case EventDelta:
			got = append(got, "delta:"+e.Text)
		case EventReset:
			got = append(got, "reset")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "message:owner|delta:Let m|delta:e look|reading:list_tasks|reset|message:tool|delta:Nothi|delta:ng due|message:agent"
	if strings.Join(got, "|") != want {
		t.Fatalf("events %q", strings.Join(got, "|"))
	}
	if len(msgs) != 3 {
		t.Fatalf("messages %d", len(msgs))
	}
}

func TestThePanelShowsWhatTheAgentWorksWith(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	w.tasks.Create(ctx, tasks.New{Title: "Review the PR", Status: tasks.StatusTodo, SourceID: &w.mine.ID})
	w.tasks.Create(ctx, tasks.New{Title: "Proposal", Status: tasks.StatusReview, SourceID: &w.mine.ID})
	w.tasks.Create(ctx, tasks.New{Title: "Buy milk", Status: tasks.StatusTodo, SourceID: &w.theirs.ID})
	w.tasks.Create(ctx, tasks.New{Title: "Old", Status: tasks.StatusDone, Area: "work"})
	w.memory.Create(ctx, memory.New{Text: "Ana leads", Status: memory.StatusConfirmed, SourceID: &w.mine.ID})
	w.memory.Create(ctx, memory.New{Text: "Maybe", Status: memory.StatusProposed, Area: "work"})
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{{Reply: "ok", Actions: []agents.ToolCall{{Tool: "create_task", Args: map[string]any{"title": "x"}, Summary: "x"}}}}
	w.svc.Send(ctx, c.ID, "hi")

	got, err := w.svc.Context(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent.Name != "Work" || !got.Agent.HasInstructions || got.Agent.CustomPrompt || len(got.Areas) != 1 || got.Areas[0] != "work" {
		t.Fatalf("agent %+v areas %v", got.Agent, got.Areas)
	}
	if len(got.Sources) != 1 || got.Sources[0].Name != "Slack" {
		t.Fatalf("sources %+v", got.Sources)
	}
	if got.Lane.Open != 2 || got.Lane.Review != 1 || got.Lane.Facts != 1 || got.Lane.ProposedFacts != 1 {
		t.Fatalf("lane %+v", got.Lane)
	}
	if got.Talk.Messages != 2 || got.Talk.Pending != 1 {
		t.Fatalf("talk %+v", got.Talk)
	}
	if _, err := w.svc.Context(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestThePanelAlwaysSendsListsEvenWhenNothingIsOn(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	w.svc.modes = modes.NewStore(w.db, time.Now)
	bare, _ := w.svc.providers.Create(ctx, providers.New{Name: "Bare", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m"})
	c, _ := w.svc.Create(ctx, bare.ID)
	got, err := w.svc.Context(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	for _, want := range []string{`"modes":[]`, `"areas":[]`, `"sources":[]`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("missing %s in %s", want, raw)
		}
	}
}

func TestTheAgentSearchesOnlyItsOwnSourcesMessagesAndCitesTheOriginal(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	box, _ := secretbox.New(bytes.Repeat([]byte{4}, secretbox.KeySize))
	w.svc.Archive = archive.New(w.db, box, time.Now)
	now := time.Now()
	w.svc.Archive.Add(ctx, w.mine.ID, 30, []archive.Entry{
		{ExternalID: "slack-1", ChatRef: "C1", ChatName: "general", Author: "Ana", Body: "The demo moved to Friday", Link: "https://slack.example/archives/C1/p1", SentAt: now},
	})
	w.svc.Archive.Add(ctx, w.theirs.ID, 30, []archive.Entry{
		{ExternalID: "wa-9", ChatRef: "fam", ChatName: "Familia", Author: "Mamá", Body: "The demo of the oven is on Friday", SentAt: now},
	})
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.replies = []agents.ChatReply{
		{Reads: []agents.ToolCall{{Tool: "search_messages", Args: map[string]any{"query": "demo friday"}}}},
		{Reply: "Ana said it moved."},
	}
	if _, err := w.svc.Send(ctx, c.ID, "When is the demo?"); err != nil {
		t.Fatal(err)
	}
	turns := w.agent.requests[1].Turns
	result := turns[len(turns)-1].Text
	for _, want := range []string{"Slack", "general", "Ana", "The demo moved to Friday", "https://slack.example/archives/C1/p1", "slack-1"} {
		if !strings.Contains(result, want) {
			t.Errorf("missing %q in %s", want, result)
		}
	}
	if strings.Contains(result, "oven") || strings.Contains(result, "wa-9") {
		t.Fatalf("another agent's source leaked: %s", result)
	}
	if !strings.Contains(agents.ChatSystemFor(w.agent.requests[0]), "search_messages") {
		t.Fatal("the agent is not told it can search messages")
	}
	ctxInfo, _ := w.svc.Context(ctx, c.ID)
	if ctxInfo.Lane.Messages != 1 {
		t.Fatalf("kept messages in the panel: %d", ctxInfo.Lane.Messages)
	}
}
