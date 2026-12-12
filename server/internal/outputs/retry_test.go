package outputs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func (f *fakeTelegram) fail(n int) {
	f.mu.Lock()
	f.failSend = n
	f.mu.Unlock()
}

func (f *fakeTelegram) tries() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts
}

func TestOneBotServesOneOutput(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if _, err := r.svc.Create(ctx, Create{Name: "Morning", Token: token, Times: []string{"08:00"}, Days: daily}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Create(ctx, Create{Name: "Evening", Token: token, Times: []string{"20:00"}, Days: daily}); !errors.Is(err, ErrBotInUse) {
		t.Fatalf("a second output on the same bot would steal its updates: %v", err)
	}
}

func TestANoticeThatFailedIsSentLater(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.svc.Notify(ctx)
	soon := b.clock.T.Add(90 * time.Minute)
	b.tasks.Create(ctx, tasks.New{Title: "Call the bank", Status: tasks.StatusTodo, Due: &soon})
	b.tg.fail(1)
	b.svc.Notify(ctx)
	b.svc.Notify(ctx)
	var got int
	for _, m := range b.tg.messages() {
		if strings.Contains(text(m), "Call the bank") {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("the reminder must arrive exactly once after the failure, got %d", got)
	}
}

func TestAFailedSummaryIsNotRetriedEveryMinute(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	linked(t, r)
	r.clock.Advance(31 * time.Minute)
	r.tg.fail(100)
	before := r.tg.tries()
	r.svc.SendDue(ctx)
	r.clock.Advance(time.Minute)
	r.svc.SendDue(ctx)
	if r.tg.tries()-before != 1 {
		t.Fatalf("one attempt, then a pause: %d", r.tg.tries()-before)
	}
	r.tg.fail(0)
	r.clock.Advance(15 * time.Minute)
	r.svc.SendDue(ctx)
	if r.tg.tries()-before != 2 || len(r.tg.messages()) < 2 {
		t.Fatalf("retried after the pause: %d", r.tg.tries()-before)
	}
}
