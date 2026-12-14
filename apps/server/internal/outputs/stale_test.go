package outputs

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const gone = "This suggestion is no longer there"

func (b *botRig) buttons(t *testing.T) []string {
	t.Helper()
	n := len(b.tg.messages())
	b.svc.Notify(context.Background())
	got := b.since(n)
	if len(got) != 1 {
		t.Fatalf("one message expected: %v", got)
	}
	data := strings.Fields(keyboard(got[0]))
	for _, d := range data {
		if len(d) > 64 {
			t.Fatalf("callback data over Telegram's limit: %q", d)
		}
	}
	return data
}

func TestAStaleTaskButtonDoesNotActOnAReusedID(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.svc.Notify(ctx)
	old, _ := b.tasks.Create(ctx, tasks.New{Title: "Pay Ana", Status: tasks.StatusReview})
	stale := b.buttons(t)
	if err := b.tasks.Discard(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	b.clock.Advance(time.Second)
	fresh, _ := b.tasks.Create(ctx, tasks.New{Title: "Transfer the savings", Status: tasks.StatusReview})
	if fresh.ID != old.ID {
		t.Fatalf("the id was not reused: %d then %d", old.ID, fresh.ID)
	}

	for _, data := range stale {
		if got := b.svc.press(ctx, data, time.Time{}); got != gone {
			t.Fatalf("%s: %q", data, got)
		}
	}
	if got, _ := b.tasks.Get(ctx, fresh.ID); got.Status != tasks.StatusReview {
		t.Fatalf("a stale button acted on another proposal: %s", got.Status)
	}

	current := b.buttons(t)
	b.tg.callback(42, 42, current[0])
	b.svc.Poll(ctx)
	if got, _ := b.tasks.Get(ctx, fresh.ID); got.Status != tasks.StatusTodo {
		t.Fatalf("its own button accepts it: %s", got.Status)
	}
}

func TestAStaleFactButtonDoesNotActOnAReusedID(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.svc.Notify(ctx)
	old, _ := b.memory.Create(ctx, memory.New{Text: "Ana is my boss", Status: memory.StatusProposed})
	stale := b.buttons(t)
	if err := b.memory.Delete(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	b.clock.Advance(time.Second)
	fresh, _ := b.memory.Create(ctx, memory.New{Text: "My PIN is 1234", Status: memory.StatusProposed})
	if fresh.ID != old.ID {
		t.Fatalf("the id was not reused: %d then %d", old.ID, fresh.ID)
	}
	if got := b.svc.press(ctx, stale[0], time.Time{}); got != gone {
		t.Fatalf("confirm: %q", got)
	}
	if got, _ := b.memory.Get(ctx, fresh.ID); got.Status != memory.StatusProposed {
		t.Fatal("a stale button confirmed another fact")
	}
	if got := b.svc.press(ctx, stale[1], time.Time{}); got != gone {
		t.Fatalf("reject: %q", got)
	}
	if _, err := b.memory.Get(ctx, fresh.ID); err != nil {
		t.Fatal("a stale button rejected another fact")
	}
}

func TestAnOldStyleButtonIsRefusedForAnItemNewerThanItsMessage(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	sent := b.clock.Now()
	b.clock.Advance(time.Minute)
	task, _ := b.tasks.Create(ctx, tasks.New{Title: "Transfer the savings", Status: tasks.StatusReview})
	if got := b.svc.press(ctx, "t:a:"+itoa(task.ID), sent); got != gone {
		t.Fatalf("answer %q", got)
	}
	if got, _ := b.tasks.Get(ctx, task.ID); got.Status != tasks.StatusReview {
		t.Fatalf("an old button acted on a newer proposal: %s", got.Status)
	}
}

func TestAButtonWithAForgedCheckIsRefused(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	task, _ := b.tasks.Create(ctx, tasks.New{Title: "Pay Ana", Status: tasks.StatusReview})
	for _, data := range []string{"t:a:" + itoa(task.ID) + ":AAAAAAAAAAA", "t:a:" + itoa(task.ID) + ":"} {
		if got := b.svc.press(ctx, data, time.Time{}); got != gone {
			t.Fatalf("%s: %q", data, got)
		}
	}
}
