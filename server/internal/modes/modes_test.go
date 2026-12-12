package modes

import (
	"context"
	"errors"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func provider(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(`INSERT INTO ai_providers (name, kind, base_url, model, created_at, updated_at) VALUES (?, 'openai', 'x', 'm', 0, 0) RETURNING id`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestActiveModesReachTheAgentsTheyAreFor(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()
	work, personal := provider(t, s, "claude"), provider(t, s, "openrouter")
	support, err := s.Create(ctx, New{Name: "Support rotation", Instructions: "HPC tickets come first.", ProviderID: &work})
	if err != nil {
		t.Fatal(err)
	}
	trip, _ := s.Create(ctx, New{Name: "Travelling", Instructions: "I am in Madrid until the 20th."})
	if got, _ := s.Active(ctx, work); len(got) != 0 {
		t.Fatalf("modes start off: %v", got)
	}
	if _, err := s.SetActive(ctx, support.ID, true); err != nil {
		t.Fatal(err)
	}
	s.SetActive(ctx, trip.ID, true)
	if got, _ := s.Active(ctx, work); len(got) != 2 || got[0] != "Support rotation: HPC tickets come first." {
		t.Fatalf("work agent gets %v", got)
	}
	if got, _ := s.Active(ctx, personal); len(got) != 1 || got[0] != "Travelling: I am in Madrid until the 20th." {
		t.Fatalf("personal agent gets %v", got)
	}
}

func TestModeNamesAreUniqueAndValidated(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()
	if _, err := s.Create(ctx, New{Name: "Exams", Instructions: "Exams this week"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, New{Name: "exams", Instructions: "x"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := s.Create(ctx, New{Name: " ", Instructions: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	if _, err := s.SetActive(ctx, 999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing mode: %v", err)
	}
}

func TestUpdateAndDelete(t *testing.T) {
	s := NewStore(testutil.DB(t), testutil.NewClock().Now)
	ctx := context.Background()
	m, _ := s.Create(ctx, New{Name: "Exams", Instructions: "Exams this week"})
	name := "Finals"
	got, err := s.Update(ctx, m.ID, Patch{Name: &name, ClearProvider: true})
	if err != nil || got.Name != "Finals" || got.Instructions != "Exams this week" {
		t.Fatalf("%+v %v", got, err)
	}
	if err := s.Delete(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx); len(list) != 0 {
		t.Fatalf("list %+v", list)
	}
}
