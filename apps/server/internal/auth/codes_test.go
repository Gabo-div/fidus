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
