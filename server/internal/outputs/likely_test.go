package outputs

import (
	"context"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestProbablyDoneTasksAskTheOwner(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.svc.Notify(ctx)
	n := len(b.tg.messages())
	pay, _ := b.tasks.Create(ctx, tasks.New{Title: "Pay <rent>", Status: tasks.StatusWaiting})
	note, _ := b.tasks.Create(ctx, tasks.New{Title: "Send report", Status: tasks.StatusTodo})
	b.tasks.AddUpdate(ctx, pay.ID, tasks.Update{Note: "The landlord confirmed it", LikelyDone: true})
	b.tasks.AddUpdate(ctx, note.ID, tasks.Update{Note: "Laura asked about it"})
	b.svc.Notify(ctx)
	got := b.since(n)
	if len(got) != 1 || !strings.Contains(text(got[0]), "Pay &lt;rent&gt;") || !strings.Contains(text(got[0]), "The landlord confirmed it") {
		t.Fatalf("messages %v", got)
	}
	if !strings.Contains(keyboard(got[0]), "l:d:"+itoa(pay.ID)) || !strings.Contains(keyboard(got[0]), "l:r:"+itoa(pay.ID)) {
		t.Fatalf("buttons %v", got[0])
	}
	b.tg.callback(42, 42, "l:r:"+itoa(pay.ID))
	b.svc.Poll(ctx)
	if got, _ := b.tasks.Get(ctx, pay.ID); got.Status != tasks.StatusWaiting {
		t.Fatalf("not yet puts it back: %s", got.Status)
	}
	b.tasks.AddUpdate(ctx, pay.ID, tasks.Update{Note: "again", LikelyDone: true})
	b.tg.callback(42, 42, "l:d:"+itoa(pay.ID))
	b.tg.callback(42, 42, "l:d:"+itoa(note.ID))
	b.svc.Poll(ctx)
	if got, _ := b.tasks.Get(ctx, pay.ID); got.Status != tasks.StatusDone {
		t.Fatalf("done closes it: %s", got.Status)
	}
	if got, _ := b.tasks.Get(ctx, note.ID); got.Status != tasks.StatusTodo {
		t.Fatalf("the done button only closes probably done tasks: %s", got.Status)
	}
}

func TestAMergeShowsWhatItReplaces(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.svc.Notify(ctx)
	n := len(b.tg.messages())
	a, _ := b.memory.Create(ctx, memory.New{Text: "I am in group 1", Status: memory.StatusConfirmed})
	c, _ := b.memory.Create(ctx, memory.New{Text: "Group 1 meets Tuesdays", Status: memory.StatusConfirmed})
	b.memory.Create(ctx, memory.New{Text: "I am in group 1, which meets Tuesdays", Replaces: []int64{a.ID, c.ID}})
	b.svc.Notify(ctx)
	got := b.since(n)
	if len(got) != 1 || !strings.Contains(text(got[0]), "Group 1 meets Tuesdays") || !strings.Contains(text(got[0]), "Replaces") {
		t.Fatalf("messages %v", got)
	}
}

func TestModesCanBeSwitchedFromTheBot(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	store := modes.NewStore(b.store.db, b.clock.Now)
	b.svc.WithCommands(Commands{Sources: b.sources, Modes: store})
	m, _ := store.Create(ctx, modes.New{Name: "Support rotation", Instructions: "HPC first"})
	n := len(b.tg.messages())
	b.tg.start(42, "private", "/modes")
	b.svc.Poll(ctx)
	got := b.since(n)
	if len(got) != 1 || !strings.Contains(text(got[0]), "Support rotation") || !strings.Contains(keyboard(got[0]), "m:t:"+itoa(m.ID)) {
		t.Fatalf("modes %v", got)
	}
	b.tg.callback(42, 42, "m:t:"+itoa(m.ID))
	b.svc.Poll(ctx)
	if got, _ := store.Get(ctx, m.ID); !got.Active {
		t.Fatal("the button switches the mode on")
	}
}

func TestTheSummaryListsProbablyDoneTasks(t *testing.T) {
	r := setup(t)
	now := r.clock.T
	text := summary(now, now.Location(), "", []tasks.Task{{Title: "Pay rent", Status: tasks.StatusLikelyDone, Due: &now}}, nil)
	if !strings.Contains(text, "Probably done") || !strings.Contains(text, "Pay rent") || strings.Contains(text, "Due today") {
		t.Fatalf("summary %s", text)
	}
}

func TestPlainUpdatesDoNotCrowdOutProposals(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.svc.Notify(ctx)
	n := len(b.tg.messages())
	busy, _ := b.tasks.Create(ctx, tasks.New{Title: "Busy task", Status: tasks.StatusTodo})
	for i := 0; i < maxPerNotify+5; i++ {
		b.tasks.AddUpdate(ctx, busy.ID, tasks.Update{Note: "more news"})
	}
	b.tasks.Create(ctx, tasks.New{Title: "Reply to Ana", Status: tasks.StatusReview})
	b.svc.Notify(ctx)
	got := b.since(n)
	if len(got) != 1 || !strings.Contains(text(got[0]), "Reply to Ana") {
		t.Fatalf("messages %v", got)
	}
}
