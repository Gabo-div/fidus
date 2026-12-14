package ingest

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

type fakeAgent struct {
	requests []agents.Request
	answer   agents.Proposal
	err      error
}

func (f *fakeAgent) Propose(_ context.Context, r agents.Request) (agents.Proposal, error) {
	f.requests = append(f.requests, r)
	return f.answer, f.err
}

type world struct {
	p       *Pipeline
	agent   *fakeAgent
	sources *sources.Store
	tasks   *tasks.Store
	memory  *memory.Store
	db      *sql.DB
	src     sources.Source
	clock   *testutil.Clock
}

func setup(t *testing.T, kind sources.Kind) *world {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{1}, secretbox.KeySize))
	prov := providers.NewStore(conn, box, clock.Now)
	srcs := sources.NewStore(conn, clock.Now)
	ctx := context.Background()
	agent, _ := prov.Create(ctx, providers.New{Name: "fake", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m", Areas: []string{"personal"}})
	src, err := srcs.Create(ctx, sources.New{Name: "WhatsApp", Kind: kind, Enabled: true, ProviderID: &agent.ID})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{agent: &fakeAgent{}, sources: srcs, tasks: tasks.NewStore(conn, clock.Now), memory: memory.NewStore(conn, clock.Now), db: conn, src: src, clock: clock}
	w.p = New(conn, srcs, w.tasks, w.memory, prov, func(providers.Provider, string) agents.Client { return w.agent }, clock.Now)
	return w
}

func msg(id, chat, body string) Message {
	return Message{ExternalID: id, ChatRef: chat, ChatName: chat, ChatKind: sources.ChatPerson, Author: "Laura", Body: body, SentAt: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC), Kind: tasks.ContextMessage}
}

func TestProposalsBecomeReviewTasksWithTheirMessages(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	w.agent.answer = agents.Proposal{
		Tasks: []agents.Task{{Title: "Send Laura the Q1 comments", Priority: "high", Due: "2026-12-18", Evidence: []int{1}}},
		Facts: []agents.Fact{{Text: "Laura runs finance", Evidence: []int{0, 1}}},
	}
	res, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "hola"), msg("b", "laura", "necesito comentarios antes del viernes")})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 2 || res.Tasks != 1 || res.Facts != 1 {
		t.Fatalf("result %+v", res)
	}
	list, _ := w.tasks.List(ctx, tasks.Filter{})
	if len(list) != 1 || list[0].Status != tasks.StatusReview || list[0].Area != "personal" || list[0].Priority != "high" || list[0].Due == nil || *list[0].SourceID != w.src.ID {
		t.Fatalf("task %+v", list)
	}
	_, items, _ := w.tasks.Detail(ctx, list[0].ID)
	if len(items) != 1 || !strings.Contains(items[0].Body, "viernes") {
		t.Fatalf("context %+v", items)
	}
	facts, _ := w.memory.List(ctx, memory.Filter{})
	if len(facts) != 1 || facts[0].Status != memory.StatusProposed || *facts[0].SourceID != w.src.ID {
		t.Fatalf("facts %+v", facts)
	}
	src, _ := w.sources.Get(ctx, w.src.ID)
	if src.LastReadAt == nil {
		t.Fatal("last read is recorded")
	}
	chats, _ := w.sources.Chats(ctx, w.src.ID)
	if len(chats) != 1 || chats[0].Ref != "laura" {
		t.Fatalf("chats are recorded: %+v", chats)
	}
}

func TestMessagesAreProcessedOnce(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "uno")})
	res, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "uno"), msg("b", "laura", "dos")})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 1 || len(w.agent.requests) != 2 || len(w.agent.requests[1].Messages) != 1 || w.agent.requests[1].Messages[0].Body != "dos" {
		t.Fatalf("result %+v requests %+v", res, w.agent.requests)
	}
}

func TestAFailedAgentLeavesMessagesForTheNextRun(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	w.agent.err = errors.New("rate limited")
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "uno")}); err == nil {
		t.Fatal("the agent error must surface")
	}
	w.agent.err = nil
	res, _ := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "uno")})
	if res.New != 1 {
		t.Fatalf("the message must be retried: %+v", res)
	}
}

func TestChatFilters(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	w.sources.UpsertChats(ctx, w.src.ID, []sources.Chat{{Ref: "mama", Name: "Mamá", Kind: sources.ChatPerson}, {Ref: "spam", Name: "Spam", Kind: sources.ChatGroup}})

	w.sources.SetFilter(ctx, w.src.ID, sources.FilterAllow, []string{"mama"})
	w.p.Ingest(ctx, w.src.ID, []Message{msg("1", "mama", "a"), msg("2", "spam", "b"), msg("3", "nuevo", "c")})
	if got := w.agent.requests[0].Messages; len(got) != 1 || got[0].Body != "a" {
		t.Fatalf("allow list reads only chosen chats: %+v", got)
	}

	w.sources.SetFilter(ctx, w.src.ID, sources.FilterBlock, []string{"spam"})
	w.p.Ingest(ctx, w.src.ID, []Message{msg("4", "mama", "d"), msg("5", "spam", "e"), msg("6", "nuevo", "f")})
	if got := w.agent.requests[1].Messages; len(got) != 2 || got[0].Body != "d" || got[1].Body != "f" {
		t.Fatalf("block list reads everything else: %+v", got)
	}
}

func TestSourcesThatAreOffOrHaveNoAgentAreSkipped(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	off := false
	w.sources.Update(ctx, w.src.ID, sources.Patch{Enabled: &off})
	res, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "x")})
	if err != nil || res.New != 0 || len(w.agent.requests) != 0 {
		t.Fatalf("result %+v err %v", res, err)
	}
	if chats, _ := w.sources.Chats(ctx, w.src.ID); len(chats) != 1 {
		t.Fatal("chats are still listed so the owner can choose them")
	}
}

func TestGuardsKeepOnlyValidNewSuggestions(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	w.tasks.Create(ctx, tasks.New{Title: "Pay the internet bill", Status: tasks.StatusTodo, Area: "personal"})
	w.memory.Create(ctx, memory.New{Text: "Laura runs finance", Area: "personal", Status: memory.StatusConfirmed})
	many := make([]agents.Task, 0, 15)
	for i := 0; i < 15; i++ {
		many = append(many, agents.Task{Title: "Task " + strings.Repeat("x", i), Evidence: []int{0}})
	}
	w.agent.answer = agents.Proposal{
		Tasks: append([]agents.Task{
			{Title: "  ", Evidence: []int{0}},
			{Title: "pay the INTERNET bill", Evidence: []int{0}},
			{Title: "Made up", Evidence: []int{7}},
			{Title: "No evidence"},
			{Title: "Weird priority", Priority: "urgent!!", Due: "next week", Evidence: []int{0}},
		}, many...),
		Facts: []agents.Fact{{Text: "laura runs finance", Evidence: []int{0}}, {Text: strings.Repeat("y", 600), Evidence: []int{0}}},
	}
	res, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "x")})
	if err != nil {
		t.Fatal(err)
	}
	if res.Tasks != MaxTasks || res.Facts != 0 {
		t.Fatalf("result %+v", res)
	}
	list, _ := w.tasks.List(ctx, tasks.Filter{Status: tasks.StatusReview})
	if list[0].Title != "Weird priority" || list[0].Priority != "" || list[0].Due != nil {
		t.Fatalf("a bad priority or date is dropped, not the task: %+v", list[0])
	}
	if !strings.Contains(strings.Join(titlesOf(w.agent.requests[0].OpenTasks), "|"), "Pay the internet bill") || len(w.agent.requests[0].Facts) != 1 {
		t.Fatalf("the agent sees open tasks and known facts: %+v", w.agent.requests[0])
	}
}

func TestLongBacklogsAreSentInBatches(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	msgs := make([]Message, 0, BatchSize+5)
	for i := 0; i < BatchSize+5; i++ {
		msgs = append(msgs, msg(string(rune('A'+i%26))+strings.Repeat("z", i), "laura", "m"))
	}
	if _, err := w.p.Ingest(ctx, w.src.ID, msgs); err != nil {
		t.Fatal(err)
	}
	if len(w.agent.requests) != 2 || len(w.agent.requests[0].Messages) != BatchSize || len(w.agent.requests[1].Messages) != 5 {
		t.Fatalf("batches %d", len(w.agent.requests))
	}
}

func TestTheAgentGetsItsOwnInstructionsAndTemplates(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	prov := providers.NewStore(w.db, nil, w.clock.Now)
	if _, err := prov.Update(ctx, *w.src.ProviderID, providers.Patch{Instructions: ptrTo("Titles in English"), SystemPrompt: ptrTo("You track invoices."), ContextTemplate: ptrTo("{{messages}}")}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "hola")}); err != nil {
		t.Fatal(err)
	}
	r := w.agent.requests[0]
	if r.AgentInstructions != "Titles in English" || r.SystemTemplate != "You track invoices." || r.ContextTemplate != "{{messages}}" {
		t.Fatalf("request %+v", r)
	}
}

func ptrTo[T any](v T) *T { return &v }
