package tasks

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func newStore(t *testing.T) *Store {
	return NewStore(testutil.DB(t), testutil.NewClock().Now)
}

func titles(ts []Task) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Title
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCreateAppendsToTheColumn(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	for _, title := range []string{"a", "b", "c"} {
		if _, err := s.Create(ctx, New{Title: title, Status: StatusTodo}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.List(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if !equal(titles(got), []string{"a", "b", "c"}) {
		t.Fatalf("got %v", titles(got))
	}
}

func TestCreateDefaultsToReview(t *testing.T) {
	s := newStore(t)
	task, err := s.Create(context.Background(), New{Title: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != StatusReview {
		t.Fatalf("status %q", task.Status)
	}
}

func TestMovePlacesAfterAnotherTaskOrFirst(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Title: "a", Status: StatusTodo})
	b, _ := s.Create(ctx, New{Title: "b", Status: StatusTodo})
	c, _ := s.Create(ctx, New{Title: "c", Status: StatusTodo})
	d, _ := s.Create(ctx, New{Title: "d", Status: StatusDoing})

	if _, err := s.Move(ctx, c.ID, StatusTodo, &a.ID); err != nil {
		t.Fatal(err)
	}
	todo, _ := s.List(ctx, Filter{Status: StatusTodo})
	if !equal(titles(todo), []string{"a", "c", "b"}) {
		t.Fatalf("after move: %v", titles(todo))
	}

	if _, err := s.Move(ctx, b.ID, StatusDoing, nil); err != nil {
		t.Fatal(err)
	}
	doing, _ := s.List(ctx, Filter{Status: StatusDoing})
	if !equal(titles(doing), []string{"b", "d"}) {
		t.Fatalf("doing: %v", titles(doing))
	}

	if _, err := s.Move(ctx, a.ID, StatusTodo, &d.ID); !errors.Is(err, ErrInvalidMove) {
		t.Fatalf("placed after a task in another column: %v", err)
	}
	if _, err := s.Move(ctx, a.ID, StatusTodo, &a.ID); !errors.Is(err, ErrInvalidMove) {
		t.Fatalf("placed after itself: %v", err)
	}
}

func TestManyMovesKeepOrder(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	a, _ := s.Create(ctx, New{Title: "a", Status: StatusTodo})
	b, _ := s.Create(ctx, New{Title: "b", Status: StatusTodo})
	for i := 0; i < 80; i++ {
		if _, err := s.Move(ctx, b.ID, StatusTodo, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Move(ctx, a.ID, StatusTodo, &b.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Move(ctx, a.ID, StatusTodo, nil); err != nil {
			t.Fatal(err)
		}
	}
	todo, _ := s.List(ctx, Filter{Status: StatusTodo})
	if !equal(titles(todo), []string{"a", "b"}) {
		t.Fatalf("got %v", titles(todo))
	}
}

func TestUpdateChangesOnlyGivenFields(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	due := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	task, _ := s.Create(ctx, New{Title: "a", Notes: "n", Area: "Work", Due: &due})

	title := "renamed"
	got, err := s.Update(ctx, task.ID, Patch{Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "renamed" || got.Notes != "n" || got.Area != "Work" || got.Due == nil || !got.Due.Equal(due) {
		t.Fatalf("got %+v", got)
	}

	got, _ = s.Update(ctx, task.ID, Patch{ClearDue: true})
	if got.Due != nil {
		t.Fatal("due not cleared")
	}
}

func TestListFiltersByArea(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.Create(ctx, New{Title: "w", Area: "Work"})
	s.Create(ctx, New{Title: "p"})
	work, _ := s.List(ctx, Filter{Area: "Work"})
	if !equal(titles(work), []string{"w"}) {
		t.Fatalf("got %v", titles(work))
	}
}

func TestMissingTask(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if _, err := s.Get(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Errorf("get: %v", err)
	}
	if _, err := s.Move(ctx, 99, StatusTodo, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("move: %v", err)
	}
	if err := s.Delete(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete: %v", err)
	}
}
