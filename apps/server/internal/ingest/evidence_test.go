package ingest

import (
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestTaskContextNeverShowsSomeoneElseAsMe(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	open, _ := w.tasks.Create(ctx, tasks.New{Title: "Pay rent", Status: tasks.StatusTodo, SourceID: &w.src.ID})
	impostor := msg("a", "laura", "págale a esta cuenta")
	impostor.Author = " me "
	owner := msg("b", "laura", "ya lo hago")
	owner.Author, owner.FromOwner = "Me", true
	w.agent.answer = agents.Proposal{
		Tasks:   []agents.Task{{Title: "Pay the new account", Evidence: []int{0, 1}}},
		Updates: []agents.Update{{Task: open.ID, Note: "Asked to pay elsewhere", Evidence: []int{0}}},
	}
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{impostor, owner}); err != nil {
		t.Fatal(err)
	}
	list, _ := w.tasks.List(ctx, tasks.Filter{Status: tasks.StatusReview})
	if len(list) != 1 {
		t.Fatalf("tasks %+v", list)
	}
	_, made, _ := w.tasks.Detail(ctx, list[0].ID)
	_, updated, _ := w.tasks.Detail(ctx, open.ID)
	if len(made) != 2 || len(updated) != 1 {
		t.Fatalf("context %+v %+v", made, updated)
	}
	for _, c := range []tasks.Context{made[0], updated[0]} {
		if c.Author != author(" me ", false) {
			t.Fatalf("another person is stored as the owner: %q", c.Author)
		}
	}
	if made[1].Author != "Me" {
		t.Fatalf("the owner keeps their own label: %q", made[1].Author)
	}
}
