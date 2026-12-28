package chat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
)

// slow answers only when told to, so a test can look at a turn while it runs.
type slow struct {
	scripted
	release chan struct{}
}

func (s *slow) Chat(ctx context.Context, r agents.ChatRequest) (agents.ChatReply, error) {
	<-s.release
	return s.scripted.Chat(ctx, r)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting until %s", what)
}

func TestAConversationIsWorkingWhileItsAgentAnswersAndThenHasAnUnreadAnswer(t *testing.T) {
	w := setup(t)
	agent := &slow{release: make(chan struct{})}
	w.svc.clients = func(providers.Provider, string) agents.Client { return agent }
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	if c.WorkingSince != nil || c.Unread || c.Settled {
		t.Fatalf("a new conversation %+v", c)
	}
	done := make(chan error)
	go func() {
		_, err := w.svc.Send(ctx, c.ID, "Plan my week")
		done <- err
	}()
	waitFor(t, "the turn shows as working", func() bool {
		list, _ := w.svc.List(ctx)
		return len(list) == 1 && list[0].WorkingSince != nil
	})
	if got, _, _ := w.svc.Get(ctx, c.ID); got.WorkingSince == nil {
		t.Fatal("the open conversation does not say it is working")
	}
	if _, err := w.svc.Send(ctx, c.ID, "Hello?"); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second turn while one runs: %v", err)
	}
	close(agent.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, _, _ := w.svc.Get(ctx, c.ID)
	if got.WorkingSince != nil || !got.Unread {
		t.Fatalf("after the answer %+v", got)
	}
	if err := w.svc.Seen(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := w.svc.Get(ctx, c.ID); got.Unread {
		t.Fatal("still unread once seen")
	}
}

func TestAFailedTurnStopsWorkingAndLeavesNothingUnread(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	w.agent.err = errors.New("down")
	w.svc.Send(ctx, c.ID, "Hi")
	if got, _, _ := w.svc.Get(ctx, c.ID); got.WorkingSince != nil || got.Unread {
		t.Fatalf("after a failed turn %+v", got)
	}
}

func TestTheOwnerSettlesAConversationAndANewMessageBringsItBack(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	got, err := w.svc.Settle(ctx, c.ID, true)
	if err != nil || !got.Settled {
		t.Fatalf("settled %+v %v", got, err)
	}
	if list, _ := w.svc.List(ctx); !list[0].Settled {
		t.Fatal("the list does not show it settled")
	}
	w.svc.Send(ctx, c.ID, "One more thing")
	if got, _, _ := w.svc.Get(ctx, c.ID); got.Settled {
		t.Fatal("a new message left it settled")
	}
	if _, err := w.svc.Settle(ctx, 999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("settling a missing conversation: %v", err)
	}
}
