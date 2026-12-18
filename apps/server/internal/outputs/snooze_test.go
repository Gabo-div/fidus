package outputs

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestASnoozedTaskStaysOutOfTheSummary(t *testing.T) {
	now := at(14, 8, 0)
	yesterday, tomorrow := now.Add(-24*time.Hour), now.Add(24*time.Hour)
	text := summary(now, caracas, "", []tasks.Task{
		{ID: 1, Title: "Snoozed proposal", Status: tasks.StatusReview, SnoozedUntil: &tomorrow},
		{ID: 2, Title: "Snoozed overdue", Status: tasks.StatusTodo, Due: &yesterday, SnoozedUntil: &tomorrow},
		{ID: 3, Title: "Awake again", Status: tasks.StatusTodo, Due: &yesterday, SnoozedUntil: &yesterday},
	}, nil)
	if strings.Contains(text, "Snoozed") || !strings.Contains(text, "Awake again") {
		t.Fatalf("summary:\n%s", text)
	}
}

func TestNoReminderWhileATaskIsSnoozed(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.svc.Notify(ctx)
	n := len(b.tg.messages())
	soon, wake := b.clock.T.Add(90*time.Minute), b.clock.T.Add(30*time.Minute)
	task, _ := b.tasks.Create(ctx, tasks.New{Title: "Call the bank", Status: tasks.StatusTodo, Due: &soon})
	b.tasks.Snooze(ctx, task.ID, &wake)
	b.svc.Notify(ctx)
	for _, m := range b.since(n) {
		if strings.Contains(text(m), "⏰") {
			t.Fatalf("reminded while snoozed: %s", text(m))
		}
	}
	b.clock.Advance(31 * time.Minute)
	b.svc.Notify(ctx)
	found := false
	for _, m := range b.since(n) {
		found = found || strings.Contains(text(m), "⏰")
	}
	if !found {
		t.Fatal("reminds once it wakes")
	}
}
