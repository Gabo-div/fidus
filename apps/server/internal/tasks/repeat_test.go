package tasks

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func repeating(t *testing.T, s *Store, title string, due time.Time, every Repeat) Task {
	t.Helper()
	ctx := context.Background()
	task, err := s.Create(ctx, New{Title: title, Notes: "from the bank", Area: "home", Priority: "high", Status: StatusDoing, Due: &due})
	if err != nil {
		t.Fatal(err)
	}
	task, err = s.Update(ctx, task.ID, Patch{Repeat: &every})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func open(t *testing.T, s *Store) []Task {
	t.Helper()
	all, err := s.List(context.Background(), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var out []Task
	for _, task := range all {
		if task.Status != StatusDone {
			out = append(out, task)
		}
	}
	return out
}

func TestFinishingARepeatingTaskBringsTheNextOne(t *testing.T) {
	caracas := time.FixedZone("VET", -4*3600)
	s := NewStore(testutil.DB(t), testutil.NewClock().Now).In(caracas)
	ctx := context.Background()
	due := time.Date(2026, 12, 12, 9, 0, 0, 0, caracas)
	rent := repeating(t, s, "Pay rent", due, RepeatMonthly)
	if rent.Repeat != RepeatMonthly {
		t.Fatalf("repeat %q", rent.Repeat)
	}

	done, err := s.Move(ctx, rent.ID, StatusDone, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Repeat != RepeatNone {
		t.Fatalf("the finished one hands the repeat on, got %q", done.Repeat)
	}
	next := open(t, s)
	if len(next) != 1 {
		t.Fatalf("open after done: %+v", next)
	}
	n := next[0]
	want := time.Date(2027, 1, 12, 9, 0, 0, 0, caracas)
	if n.Title != "Pay rent" || n.Notes != "from the bank" || n.Area != "home" || n.Priority != "high" || n.Status != StatusTodo || n.Repeat != RepeatMonthly || n.Due == nil || !n.Due.Equal(want) {
		t.Fatalf("next %+v due %v", n, n.Due)
	}

	if _, err := s.Move(ctx, done.ID, StatusTodo, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, done.ID, StatusDone, nil); err != nil {
		t.Fatal(err)
	}
	if got := open(t, s); len(got) != 1 {
		t.Fatalf("finishing it again brings no second copy: %d open", len(got))
	}
}

func TestTheNextDateSkipsWhatAlreadyPassed(t *testing.T) {
	clock := testutil.NewClock()
	s := NewStore(testutil.DB(t), clock.Now)
	ctx := context.Background()
	late := repeating(t, s, "Water plants", clock.Now().AddDate(0, 0, -10), RepeatWeekly)
	if _, err := s.Move(ctx, late.ID, StatusDone, nil); err != nil {
		t.Fatal(err)
	}
	got := open(t, s)[0].Due
	if want := clock.Now().AddDate(0, 0, 4); !got.Equal(want) {
		t.Fatalf("next %v, want %v", got, want)
	}
}

func TestEachRepeatStepsFromTheDate(t *testing.T) {
	cases := []struct {
		every    Repeat
		from, to time.Time
	}{
		{RepeatDaily, time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC), time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)},
		{RepeatWeekly, time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC), time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)},
		{RepeatMonthly, time.Date(2027, 1, 31, 8, 0, 0, 0, time.UTC), time.Date(2027, 2, 28, 8, 0, 0, 0, time.UTC)},
		{RepeatMonthly, time.Date(2027, 3, 15, 8, 0, 0, 0, time.UTC), time.Date(2027, 4, 15, 8, 0, 0, 0, time.UTC)},
		{RepeatYearly, time.Date(2028, 2, 29, 8, 0, 0, 0, time.UTC), time.Date(2029, 2, 28, 8, 0, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		s := newStore(t)
		task := repeating(t, s, "x", c.from, c.every)
		if _, err := s.Move(context.Background(), task.ID, StatusDone, nil); err != nil {
			t.Fatal(err)
		}
		if got := open(t, s)[0].Due; !got.Equal(c.to) {
			t.Errorf("%s from %v: got %v, want %v", c.every, c.from, got, c.to)
		}
	}
}

func TestAMonthlyRepeatKeepsItsDayAfterAShortMonth(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	first := repeating(t, s, "Invoice", time.Date(2027, 1, 31, 8, 0, 0, 0, time.UTC), RepeatMonthly)
	if _, err := s.Move(ctx, first.ID, StatusDone, nil); err != nil {
		t.Fatal(err)
	}
	feb := open(t, s)[0]
	if _, err := s.Move(ctx, feb.ID, StatusDone, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := *open(t, s)[0].Due, time.Date(2027, 3, 31, 8, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("after February: %v, want %v", got, want)
	}
}

func TestMovingTheDateMovesTheRepeat(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	task := repeating(t, s, "Report", time.Date(2027, 1, 31, 8, 0, 0, 0, time.UTC), RepeatMonthly)
	moved := time.Date(2027, 1, 15, 8, 0, 0, 0, time.UTC)
	if _, err := s.Update(ctx, task.ID, Patch{Due: &moved}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, task.ID, StatusDone, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := *open(t, s)[0].Due, time.Date(2027, 2, 15, 8, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestARepeatNeedsADate(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	task, _ := s.Create(ctx, New{Title: "someday", Status: StatusTodo})
	weekly := RepeatWeekly
	if _, err := s.Update(ctx, task.ID, Patch{Repeat: &weekly}); !errors.Is(err, ErrRepeatNeedsDue) {
		t.Fatalf("repeat without a date: %v", err)
	}
	if _, err := s.Update(ctx, task.ID, Patch{Repeat: ptr(Repeat("hourly"))}); !errors.Is(err, ErrBadRepeat) {
		t.Fatalf("unknown repeat: %v", err)
	}

	dated := repeating(t, s, "gym", time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC), RepeatWeekly)
	cleared, err := s.Update(ctx, dated.ID, Patch{ClearDue: true})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Repeat != RepeatNone {
		t.Fatalf("removing the date stops the repeat, got %q", cleared.Repeat)
	}
	none := RepeatNone
	again := repeating(t, s, "gym", time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC), RepeatWeekly)
	if stopped, _ := s.Update(ctx, again.ID, Patch{Repeat: &none}); stopped.Repeat != RepeatNone {
		t.Fatalf("stop: %q", stopped.Repeat)
	}
}

func ptr[T any](v T) *T { return &v }

func TestATaskCanRepeatFromTheStart(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	due := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	gym, err := s.Create(ctx, New{Title: "Gym", Status: StatusTodo, Due: &due, Repeat: RepeatWeekly})
	if err != nil || gym.Repeat != RepeatWeekly {
		t.Fatalf("create: %v %+v", err, gym)
	}
	if _, err := s.Create(ctx, New{Title: "x", Status: StatusTodo, Repeat: RepeatDaily}); !errors.Is(err, ErrRepeatNeedsDue) {
		t.Fatalf("no date: %v", err)
	}
	if _, err := s.Create(ctx, New{Title: "x", Status: StatusTodo, Due: &due, Repeat: "hourly"}); !errors.Is(err, ErrBadRepeat) {
		t.Fatalf("unknown: %v", err)
	}
}
