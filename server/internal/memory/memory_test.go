package memory

import (
	"context"
	"errors"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestProposeConfirmAndList(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()

	p, err := s.Create(ctx, New{Text: "Mica leads integrations", Area: "Work", Source: "gmail:work"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != StatusProposed {
		t.Fatalf("new fact is %q, not proposed", p.Status)
	}
	owner, _ := s.Create(ctx, New{Text: "I prefer mornings", Status: StatusConfirmed})

	confirmed, _ := s.List(ctx, Filter{Status: StatusConfirmed})
	if len(confirmed) != 1 || confirmed[0].ID != owner.ID {
		t.Fatalf("confirmed: %+v", confirmed)
	}

	got, err := s.Confirm(ctx, p.ID)
	if err != nil || got.Status != StatusConfirmed {
		t.Fatalf("confirm: %+v %v", got, err)
	}
	work, _ := s.List(ctx, Filter{Area: "Work", Status: StatusConfirmed})
	if len(work) != 1 || work[0].Source != "gmail:work" {
		t.Fatalf("work: %+v", work)
	}
}

func TestUpdateAndDelete(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()
	f, _ := s.Create(ctx, New{Text: "a"})
	text := "b"
	got, err := s.Update(ctx, f.ID, Patch{Text: &text})
	if err != nil || got.Text != "b" {
		t.Fatalf("update: %+v %v", got, err)
	}
	if err := s.Delete(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, f.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
	if _, err := s.Confirm(ctx, f.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("confirm missing: %v", err)
	}
}
