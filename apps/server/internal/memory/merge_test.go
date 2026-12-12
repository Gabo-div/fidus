package memory

import (
	"context"
	"errors"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestConfirmingAMergeReplacesItsFacts(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Text: "I am in group 1", Status: StatusConfirmed})
	b, _ := s.Create(ctx, New{Text: "Group 1 is for Software", Status: StatusConfirmed})
	keep, _ := s.Create(ctx, New{Text: "Mom's birthday is May 3", Status: StatusConfirmed})
	merged, err := s.Create(ctx, New{Text: "I am in group 1 of Software", Replaces: []int64{a.ID, b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if merged.Status != StatusProposed || len(merged.Replaces) != 2 {
		t.Fatalf("merge %+v", merged)
	}
	if list, _ := s.List(ctx, Filter{}); len(list) != 4 {
		t.Fatalf("nothing is replaced before the owner confirms: %d", len(list))
	}
	if _, err := s.Confirm(ctx, merged.ID); err != nil {
		t.Fatal(err)
	}
	list, _ := s.List(ctx, Filter{})
	if len(list) != 2 {
		t.Fatalf("facts %+v", list)
	}
	for _, f := range list {
		if f.ID != keep.ID && f.ID != merged.ID {
			t.Fatalf("left %+v", f)
		}
		if len(f.Replaces) != 0 {
			t.Fatalf("a confirmed fact still lists what it replaced: %+v", f)
		}
	}
}

func TestRejectingAMergeKeepsTheOriginals(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Text: "a", Status: StatusConfirmed})
	b, _ := s.Create(ctx, New{Text: "b", Status: StatusConfirmed})
	merged, _ := s.Create(ctx, New{Text: "a and b", Replaces: []int64{a.ID, b.ID}})
	if err := s.Delete(ctx, merged.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx, Filter{Status: StatusConfirmed}); len(list) != 2 {
		t.Fatalf("facts %+v", list)
	}
}

func TestAMergeOnlyReplacesConfirmedFacts(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Text: "a", Status: StatusConfirmed})
	p, _ := s.Create(ctx, New{Text: "proposed"})
	if _, err := s.Create(ctx, New{Text: "x", Replaces: []int64{a.ID, p.ID}}); !errors.Is(err, ErrBadMerge) {
		t.Fatalf("merging a proposal: %v", err)
	}
	if _, err := s.Create(ctx, New{Text: "x", Status: StatusConfirmed, Replaces: []int64{a.ID}}); !errors.Is(err, ErrBadMerge) {
		t.Fatalf("a merge must wait for the owner: %v", err)
	}
}
