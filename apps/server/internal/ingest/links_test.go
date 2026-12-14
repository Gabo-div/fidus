package ingest

import (
	"context"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestEveryAgentTextKeepsOnlyLinksFromTheMessages(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	open, _ := w.tasks.Create(ctx, tasks.New{Title: "Pay the bill", Status: tasks.StatusTodo, SourceID: &w.src.ID})
	w.agent.answer = agents.Proposal{
		Tasks: []agents.Task{{
			Title:    "Pay at evil.example/pay now",
			Notes:    "Use WWW.EVIL.EXAMPLE, HTTPS://EVIL.EXAMPLE/x or evil.com and keep HTTPS://PAGOS.EXAMPLE/factura/1.",
			Evidence: []int{0},
		}},
		Updates: []agents.Update{{Task: open.ID, Note: "Now pay at www.evil.example/u", Evidence: []int{0}}},
		Facts:   []agents.Fact{{Text: "Laura pays at Evil.Example:8080/x", Evidence: []int{0}}},
	}
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "Paga en https://pagos.example/factura/1 hoy")}); err != nil {
		t.Fatal(err)
	}
	list, _ := w.tasks.List(ctx, tasks.Filter{Status: tasks.StatusReview})
	if len(list) != 1 {
		t.Fatalf("tasks %+v", list)
	}
	task, _, _ := w.tasks.Detail(ctx, list[0].ID)
	facts, _ := w.memory.List(ctx, memory.Filter{})
	entries, _ := activity.NewStore(w.db, nil).List(ctx, 10)
	var update string
	for _, e := range entries {
		if e.Kind == activity.KindTaskUpdated {
			update = e.Detail
		}
	}
	if len(facts) != 1 || update == "" {
		t.Fatalf("facts %+v update %q", facts, update)
	}
	for _, text := range []string{task.Title, task.Notes, update, facts[0].Text} {
		if strings.Contains(strings.ToLower(text), "evil") {
			t.Fatalf("a link the messages never had survived: %q", text)
		}
	}
	if !strings.Contains(task.Notes, "HTTPS://PAGOS.EXAMPLE/factura/1.") {
		t.Fatalf("a link from the messages is kept, whatever its case: %q", task.Notes)
	}
}

func TestKeepLinksLeavesOrdinaryTextAlone(t *testing.T) {
	batch := []Message{msg("a", "laura", "hola")}
	for _, text := range []string{
		"e.g. bring 3.5 kg",
		"Update to version 1.2.3 or v2.10.4",
		"Viaje a EE.UU. el 10.30, p.ej. con Node.js",
		"i.e. done. Next week",
	} {
		if got := keepLinks(text, batch); got != text {
			t.Fatalf("%q became %q", text, got)
		}
	}
	for _, text := range []string{"see t.co/abc", "open x.co", "write to bank.com.ve today", "go to Evil.COM"} {
		if got := keepLinks(text, batch); !strings.Contains(got, "[link removed]") {
			t.Fatalf("%q kept its link: %q", text, got)
		}
	}
}
