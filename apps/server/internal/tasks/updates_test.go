package tasks

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
)

func TestAnUpdateAddsItsMessagesAndANoteWithoutTouchingTheTask(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	src := addSource(t, conn)
	task, _ := s.Create(ctx, New{Title: "Send the report", Status: StatusDoing})
	got, err := s.AddUpdate(ctx, task.ID, Update{Note: "Laura moved the meeting to Friday", SourceID: &src,
		Context: []Context{{Kind: ContextMessage, Author: "Laura", Body: "Let's meet Friday", SentAt: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusDoing || got.Title != "Send the report" {
		t.Fatalf("task changed: %+v", got)
	}
	_, items, _ := s.Detail(ctx, task.ID)
	if len(items) != 1 || items[0].Body != "Let's meet Friday" || items[0].SourceID == nil || *items[0].SourceID != src {
		t.Fatalf("context %+v", items)
	}
	list, _ := activity.NewStore(conn, nil).List(ctx, 1)
	if list[0].Kind != activity.KindTaskUpdated || list[0].Detail != "Laura moved the meeting to Friday" || *list[0].TaskID != task.ID || *list[0].SourceID != src {
		t.Fatalf("activity %+v", list[0])
	}
}

func TestLikelyDoneWaitsForTheOwnerAndCanGoBack(t *testing.T) {
	s, _ := storeWithDB(t)
	ctx := context.Background()
	task, _ := s.Create(ctx, New{Title: "Pay rent", Status: StatusWaiting})
	got, err := s.AddUpdate(ctx, task.ID, Update{Note: "The landlord confirmed the payment", LikelyDone: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusLikelyDone {
		t.Fatalf("status %s", got.Status)
	}
	back, err := s.Reopen(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.Status != StatusWaiting {
		t.Fatalf("reopened as %s", back.Status)
	}
	if _, err := s.Reopen(ctx, task.ID); !errors.Is(err, ErrNotLikelyDone) {
		t.Fatalf("reopening twice: %v", err)
	}
}

func TestAnAgentNeverClosesOrRevivesTasks(t *testing.T) {
	s, _ := storeWithDB(t)
	ctx := context.Background()
	review, _ := s.Create(ctx, New{Title: "Maybe call Ana"})
	if got, _ := s.AddUpdate(ctx, review.ID, Update{Note: "done", LikelyDone: true}); got.Status != StatusReview {
		t.Fatalf("a proposal became %s", got.Status)
	}
	done, _ := s.Create(ctx, New{Title: "Old", Status: StatusDone})
	if _, err := s.AddUpdate(ctx, done.ID, Update{Note: "again"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("updated a done task: %v", err)
	}
}

func TestMovingOutOfLikelyDoneForgetsThePreviousStatus(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	task, _ := s.Create(ctx, New{Title: "Pay rent", Status: StatusDoing})
	s.AddUpdate(ctx, task.ID, Update{Note: "paid", LikelyDone: true})
	if _, err := s.Move(ctx, task.ID, StatusDone, nil); err != nil {
		t.Fatal(err)
	}
	var previous *string
	conn.QueryRow(`SELECT previous_status FROM tasks WHERE id = ?`, task.ID).Scan(&previous)
	if previous != nil {
		t.Fatalf("previous status kept: %s", *previous)
	}
}
