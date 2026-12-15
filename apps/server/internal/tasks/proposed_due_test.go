package tasks

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
)

func TestAnAgentOnlyProposesANewDateAndTheOwnerDecides(t *testing.T) {
	s, conn := storeWithDB(t)
	ctx := context.Background()
	due := time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)
	later := time.Date(2026, 12, 23, 17, 0, 0, 0, time.UTC)
	task, _ := s.Create(ctx, New{Title: "Send the report", Status: StatusTodo, Due: &due})

	got, err := s.AddUpdate(ctx, task.ID, Update{Note: "Laura moved it to the 23rd", ProposedDue: &later})
	if err != nil {
		t.Fatal(err)
	}
	if got.Due == nil || !got.Due.Equal(due) || got.ProposedDue == nil || !got.ProposedDue.Equal(later) {
		t.Fatalf("the date changed by itself: %+v", got)
	}

	got, err = s.AcceptDue(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Due.Equal(later) || got.ProposedDue != nil {
		t.Fatalf("accepted %+v", got)
	}
	list, _ := activity.NewStore(conn, nil).List(ctx, 1)
	if list[0].Kind != activity.KindTaskUpdated || list[0].TaskID == nil || *list[0].TaskID != task.ID || list[0].SourceID != nil {
		t.Fatalf("activity %+v", list[0])
	}
	if _, err := s.AcceptDue(ctx, task.ID); !errors.Is(err, ErrNoProposedDue) {
		t.Fatalf("accepting twice: %v", err)
	}

	s.AddUpdate(ctx, task.ID, Update{Note: "maybe the 30th", ProposedDue: ptrTime(later.AddDate(0, 0, 7))})
	got, err = s.DismissDue(ctx, task.ID)
	if err != nil || !got.Due.Equal(later) || got.ProposedDue != nil {
		t.Fatalf("dismissed %+v %v", got, err)
	}
	if _, err := s.DismissDue(ctx, task.ID); !errors.Is(err, ErrNoProposedDue) {
		t.Fatalf("dismissing twice: %v", err)
	}
}

func TestTheSameDateIsNoProposal(t *testing.T) {
	s, _ := storeWithDB(t)
	ctx := context.Background()
	due := time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)
	task, _ := s.Create(ctx, New{Title: "Send the report", Status: StatusTodo, Due: &due})
	got, _ := s.AddUpdate(ctx, task.ID, Update{Note: "still the 18th", ProposedDue: ptrTime(due)})
	if got.ProposedDue != nil {
		t.Fatalf("proposed %v", got.ProposedDue)
	}
}

func TestTheOwnerSettingTheDateDropsTheProposal(t *testing.T) {
	s, _ := storeWithDB(t)
	ctx := context.Background()
	task, _ := s.Create(ctx, New{Title: "Send the report", Status: StatusTodo})
	s.AddUpdate(ctx, task.ID, Update{Note: "Friday", ProposedDue: ptrTime(time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC))})
	mine := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	got, _ := s.Update(ctx, task.ID, Patch{Due: &mine})
	if got.ProposedDue != nil || !got.Due.Equal(mine) {
		t.Fatalf("after the owner's date %+v", got)
	}
	s.AddUpdate(ctx, task.ID, Update{Note: "Monday", ProposedDue: ptrTime(time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC))})
	got, _ = s.Update(ctx, task.ID, Patch{Title: ptrString("Send the Q1 report")})
	if got.ProposedDue == nil {
		t.Fatal("a title change dropped the proposal")
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
func ptrString(s string) *string     { return &s }

func TestATaskCanBeKeptForOneAgent(t *testing.T) {
	s, _ := storeWithDB(t)
	agent := int64(7)
	got, err := s.Create(context.Background(), New{Title: "Prepare the demo", Status: StatusTodo, AgentID: &agent})
	if err != nil || got.AgentID == nil || *got.AgentID != agent {
		t.Fatalf("created %+v %v", got, err)
	}
}
