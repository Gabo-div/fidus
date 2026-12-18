package ingest

import (
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func statusOf(t *testing.T, w *world, title string) tasks.Task {
	t.Helper()
	list, _ := w.tasks.List(context.Background(), tasks.Filter{})
	for _, task := range list {
		if task.Title == title {
			return task
		}
	}
	t.Fatalf("no task %q in %+v", title, list)
	return tasks.Task{}
}

func TestOnlyTasksAtOrAboveTheThresholdSkipReview(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	at := 80
	if err := w.tasks.SetAutoAccept(ctx, &at); err != nil {
		t.Fatal(err)
	}
	w.agent.answer = agents.Proposal{Tasks: []agents.Task{
		{Title: "Send the report", Confidence: 80, Evidence: []int{0}},
		{Title: "Maybe call Ana", Confidence: 79, Evidence: []int{0}},
		{Title: "Overconfident", Confidence: 250, Evidence: []int{0}},
		{Title: "No evidence", Confidence: 100},
	}}
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "send the report")}); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(t, w, "Send the report"); got.Status != tasks.StatusTodo || !got.AutoAccepted || *got.Confidence != 80 {
		t.Fatalf("sure %+v", got)
	}
	if got := statusOf(t, w, "Maybe call Ana"); got.Status != tasks.StatusReview || got.AutoAccepted || *got.Confidence != 79 {
		t.Fatalf("unsure %+v", got)
	}
	if got := statusOf(t, w, "Overconfident"); got.Status != tasks.StatusTodo || *got.Confidence != 100 {
		t.Fatalf("clamped %+v", got)
	}
	if list, _ := w.tasks.List(ctx, tasks.Filter{}); len(list) != 3 {
		t.Fatalf("the guards still run: %d tasks", len(list))
	}
}

func TestEverythingWaitsForReviewWhileAutoAcceptIsOff(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	w.agent.answer = agents.Proposal{Tasks: []agents.Task{{Title: "Send the report", Confidence: 100, Evidence: []int{0}}}}
	w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "send the report")})
	if got := statusOf(t, w, "Send the report"); got.Status != tasks.StatusReview || got.AutoAccepted {
		t.Fatalf("off %+v", got)
	}
}
