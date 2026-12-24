package auth

import (
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestWrongCodesRunOutForTheDay(t *testing.T) {
	t.Parallel()
	clock := testutil.NewClock()
	l := NewCodeLimiter(clock.Now)
	right := func() error { return nil }
	wrong := func() error { return ErrWrongCode }

	for range 60 {
		clock.Advance(time.Minute)
		if err := l.Try(right); err != nil {
			t.Fatalf("right codes used up the budget: %v", err)
		}
	}
	tried := 0
	for range 24 * 60 {
		clock.Advance(time.Minute)
		if errors.Is(l.Try(wrong), ErrWrongCode) {
			tried++
		}
	}
	if tried < wrongCodesPerDay || tried > 2*wrongCodesPerDay {
		t.Fatalf("%d wrong codes tried in a day", tried)
	}
	if err := l.Try(right); !errors.Is(err, ErrThrottled) {
		t.Fatalf("a right code with the budget gone: err = %v", err)
	}
	clock.Advance(24 * time.Hour)
	if err := l.Try(right); err != nil {
		t.Fatalf("a day later: %v", err)
	}
}

func TestWrongCodes(t *testing.T) {
	t.Parallel()
	clock := testutil.NewClock()
	l := NewCodeLimiter(clock.Now)
	try := func(err error) { _ = l.Try(func() error { return err }) }
	want := func(step string, count int, last time.Time) {
		t.Helper()
		if n, at := l.Wrong(); n != count || !at.Equal(last) {
			t.Errorf("%s: %d at %v, want %d at %v", step, n, at, count, last)
		}
	}
	want("none yet", 0, time.Time{})
	first := clock.Now()
	try(ErrWrongCode)
	try(nil)
	try(errors.New("the database is busy"))
	want("only wrong ones count", 1, first)
	clock.Advance(time.Hour)
	second := clock.Now()
	try(ErrWrongCode)
	want("two", 2, second)
	clock.Advance(23 * time.Hour)
	want("the first a day old", 1, second)
	clock.Advance(time.Hour)
	want("both", 0, time.Time{})
}
