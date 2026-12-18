package tasks

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
)

func TestAutoAcceptIsOffUntilTheOwnerSetsAThreshold(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if got, err := s.AutoAccept(ctx); err != nil || got != nil {
		t.Fatalf("default %v %v", got, err)
	}
	for _, bad := range []int{49, 101, -1} {
		if err := s.SetAutoAccept(ctx, &bad); !errors.Is(err, ErrBadThreshold) {
			t.Fatalf("threshold %d: %v", bad, err)
		}
	}
	at := 85
	if err := s.SetAutoAccept(ctx, &at); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AutoAccept(ctx); got == nil || *got != 85 {
		t.Fatalf("set %v", got)
	}
	if err := s.SetAutoAccept(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AutoAccept(ctx); got != nil {
		t.Fatalf("off again %v", *got)
	}
}

func TestAnAutoAcceptedTaskStartsInToDoAndIsStillAProposalToTheRecord(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	src := addSource(t, conn)
	sure := 92
	task, err := s.Create(ctx, New{Title: "Send the Q1 report", SourceID: &src, Confidence: &sure, AutoAccepted: true})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != StatusTodo || !task.AutoAccepted || task.Confidence == nil || *task.Confidence != 92 {
		t.Fatalf("task %+v", task)
	}
	if k := kinds(t, conn); !reflect.DeepEqual(k, []activity.Kind{activity.KindTaskProposed, activity.KindTaskAutoAccepted}) {
		t.Fatalf("activity %v", k)
	}
	list, _ := activity.NewStore(conn, nil).List(ctx, 1)
	if list[0].Detail != "92% sure" || list[0].TaskID == nil || *list[0].TaskID != task.ID {
		t.Fatalf("entry %+v", list[0])
	}

	unsure := 40
	review, _ := s.Create(ctx, New{Title: "Maybe call Ana", SourceID: &src, Confidence: &unsure})
	if review.Status != StatusReview || review.AutoAccepted || *review.Confidence != 40 {
		t.Fatalf("review %+v", review)
	}
}

func TestTheOwnerCanStillDismissAnAutoAcceptedTaskUntilTheyMoveIt(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	src := addSource(t, conn)
	sure := 95
	auto, _ := s.Create(ctx, New{Title: "auto", SourceID: &src, Confidence: &sure, AutoAccepted: true})
	if err := s.Discard(ctx, auto.ID); err != nil {
		t.Fatalf("dismiss auto: %v", err)
	}
	moved, _ := s.Create(ctx, New{Title: "moved", SourceID: &src, Confidence: &sure, AutoAccepted: true})
	if _, err := s.Move(ctx, moved.ID, StatusDoing, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Discard(ctx, moved.ID); !errors.Is(err, ErrNotProposal) {
		t.Fatalf("dismiss after the owner moved it: %v", err)
	}
	mine, _ := s.Create(ctx, New{Title: "mine", Status: StatusTodo})
	if err := s.Discard(ctx, mine.ID); !errors.Is(err, ErrNotProposal) {
		t.Fatalf("dismiss the owner's task: %v", err)
	}
}
