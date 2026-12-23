package auth

import (
	"errors"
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
	}
	return err
}
