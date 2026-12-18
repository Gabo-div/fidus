package tasks

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestTheOwnerSnoozesATaskUntilADate(t *testing.T) {
	clock := testutil.NewClock()
	s := NewStore(testutil.DB(t), clock.Now)
	ctx := context.Background()
	task, _ := s.Create(ctx, New{Title: "Renew passport", Status: StatusTodo})
	monday := clock.Now().Add(72 * time.Hour)

	got, err := s.Snooze(ctx, task.ID, &monday)
	if err != nil {
		t.Fatal(err)
	}
	if got.SnoozedUntil == nil || !got.SnoozedUntil.Equal(monday) || !got.Snoozed(clock.Now()) {
		t.Fatalf("snoozed %+v", got)
	}
	clock.Advance(72*time.Hour + time.Second)
	if got, _ := s.Get(ctx, task.ID); got.Snoozed(clock.Now()) {
		t.Fatal("it wakes up on its own once the date passes")
	}

	later := clock.Now().Add(time.Hour)
	s.Snooze(ctx, task.ID, &later)
	if got, err := s.Snooze(ctx, task.ID, nil); err != nil || got.SnoozedUntil != nil {
		t.Fatalf("wake now: %v %+v", err, got)
	}
}

func TestOnlyOpenTasksAndProposalsSnoozeAndOnlyIntoTheFuture(t *testing.T) {
	clock := testutil.NewClock()
	s := NewStore(testutil.DB(t), clock.Now)
	ctx := context.Background()
	tomorrow := clock.Now().Add(24 * time.Hour)
	proposal, _ := s.Create(ctx, New{Title: "Maybe"})
	if _, err := s.Snooze(ctx, proposal.ID, &tomorrow); err != nil {
		t.Fatalf("a proposal snoozes: %v", err)
	}
	done, _ := s.Create(ctx, New{Title: "Done", Status: StatusDone})
	if _, err := s.Snooze(ctx, done.ID, &tomorrow); !errors.Is(err, ErrCannotSnooze) {
		t.Fatalf("done: %v", err)
	}
	open, _ := s.Create(ctx, New{Title: "Open", Status: StatusTodo})
	past := clock.Now().Add(-time.Minute)
	if _, err := s.Snooze(ctx, open.ID, &past); !errors.Is(err, ErrSnoozeInPast) {
		t.Fatalf("past: %v", err)
	}
	if _, err := s.Snooze(ctx, 999, &tomorrow); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestMovingOrNewsThatItIsDoneEndsTheSnooze(t *testing.T) {
	clock := testutil.NewClock()
	s := NewStore(testutil.DB(t), clock.Now)
	ctx := context.Background()
	tomorrow := clock.Now().Add(24 * time.Hour)

	moved, _ := s.Create(ctx, New{Title: "Moved", Status: StatusTodo})
	s.Snooze(ctx, moved.ID, &tomorrow)
	if got, _ := s.Move(ctx, moved.ID, StatusDoing, nil); got.SnoozedUntil != nil {
		t.Fatal("moving it ends the snooze")
	}

	paid, _ := s.Create(ctx, New{Title: "Pay", Status: StatusTodo})
	s.Snooze(ctx, paid.ID, &tomorrow)
	if got, _ := s.AddUpdate(ctx, paid.ID, Update{Note: "paid", LikelyDone: true}); got.SnoozedUntil != nil || got.Status != StatusLikelyDone {
		t.Fatalf("probably done wakes it: %+v", got)
	}

	noted, _ := s.Create(ctx, New{Title: "Noted", Status: StatusTodo})
	s.Snooze(ctx, noted.ID, &tomorrow)
	if got, _ := s.AddUpdate(ctx, noted.ID, Update{Note: "still pending"}); got.SnoozedUntil == nil {
		t.Fatal("a plain note leaves it snoozed")
	}

	proposal, _ := s.Create(ctx, New{Title: "Proposal"})
	s.Snooze(ctx, proposal.ID, &tomorrow)
	if got, _ := s.Accept(ctx, proposal.ID); got.SnoozedUntil != nil {
		t.Fatal("accepting it ends the snooze")
	}
}
