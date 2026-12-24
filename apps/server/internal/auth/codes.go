package auth

import (
	"errors"
	"slices"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	codesPerMinute   = 5
	wrongCodesPerDay = 20
)

// CodeLimiter throttles the authenticator codes tried from a session. A minute's limit alone would let a stolen
// session go through enough codes in a month to find one, so wrong ones also have a budget for the day.
type CodeLimiter struct {
	mu    sync.Mutex
	now   func() time.Time
	tries *rate.Limiter
	wrong *rate.Limiter
	// failed is when the wrong codes of the last day were tried, the oldest first; the budget keeps it short.
	failed []time.Time
}

func NewCodeLimiter(now func() time.Time) *CodeLimiter {
	return &CodeLimiter{
		now:   now,
		tries: rate.NewLimiter(rate.Every(time.Minute/codesPerMinute), codesPerMinute),
		wrong: rate.NewLimiter(rate.Every(24*time.Hour/wrongCodesPerDay), wrongCodesPerDay),
	}
}

// Try runs confirm unless too many codes were tried. One at a time, so that guesses sent together all count.
func (l *CodeLimiter) Try(confirm func() error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if l.wrong.TokensAt(now) < 1 || !l.tries.AllowN(now, 1) {
		return ErrThrottled
	}
	err := confirm()
	if errors.Is(err, ErrWrongCode) {
		l.wrong.AllowN(now, 1)
		l.failed = append(lastDay(l.failed, now), now)
	}
	return err
}

// Wrong counts the wrong codes of the last 24 hours and says when the latest was. A restart forgets them.
func (l *CodeLimiter) Wrong() (count int, last time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failed = lastDay(l.failed, l.now())
	if len(l.failed) == 0 {
		return 0, time.Time{}
	}
	return len(l.failed), l.failed[len(l.failed)-1]
}

func lastDay(times []time.Time, now time.Time) []time.Time {
	return slices.DeleteFunc(times, func(then time.Time) bool { return now.Sub(then) >= 24*time.Hour })
}
