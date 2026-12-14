package auth

import (
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	maxLimiterEntries       = 4096
	globalFailuresPerMinute = 20
)

// Limiter throttles login attempts per client, and every client at once when too many attempts fail.
type Limiter struct {
	mu       sync.Mutex
	now      func() time.Time
	every    rate.Limit
	burst    int
	per      time.Duration
	entries  map[string]*limiterEntry
	failures *rate.Limiter
}

type limiterEntry struct {
	limiter *rate.Limiter
	seen    time.Time
}

func NewLimiter(burst int, per time.Duration, now func() time.Time) *Limiter {
	return &Limiter{
		now:      now,
		every:    rate.Every(per / time.Duration(burst)),
		burst:    burst,
		per:      per,
		entries:  map[string]*limiterEntry{},
		failures: rate.NewLimiter(rate.Every(time.Minute/globalFailuresPerMinute), globalFailuresPerMinute),
	}
}

// Allow lets an anonymous client try, within its own budget and the cap on failures shared by every client.
func (l *Limiter) Allow(key string) bool {
	return l.allow(key, false)
}

// AllowMember is Allow for a client the proxy vouches for (a tailnet user): only its own budget applies, so failures
// from anonymous clients never lock the owner out, while those clients still meet the shared cap.
func (l *Limiter) AllowMember(key string) bool {
	return l.allow(key, true)
}

func (l *Limiter) allow(key string, member bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !member && l.failures.TokensAt(now) < 1 {
		return false
	}
	key = clientKey(key)
	e, ok := l.entries[key]
	if !ok {
		l.makeRoom(now)
		e = &limiterEntry{limiter: rate.NewLimiter(l.every, l.burst)}
		l.entries[key] = e
	}
	e.seen = now
	return e.limiter.AllowN(now, 1)
}

// Fail counts a failed attempt against the cap shared by every client.
func (l *Limiter) Fail() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures.AllowN(l.now(), 1)
}

func (l *Limiter) makeRoom(now time.Time) {
	if len(l.entries) < maxLimiterEntries {
		return
	}
	for k, e := range l.entries {
		if now.Sub(e.seen) >= l.per {
			delete(l.entries, k)
		}
	}
	for len(l.entries) >= maxLimiterEntries {
		var oldest string
		var at time.Time
		for k, e := range l.entries {
			if oldest == "" || e.seen.Before(at) {
				oldest, at = k, e.seen
			}
		}
		delete(l.entries, oldest)
	}
}

// clientKey groups IPv6 clients by /64, the block a single host usually holds.
func clientKey(key string) string {
	addr, err := netip.ParseAddr(key)
	if err != nil {
		return key
	}
	addr = addr.Unmap().WithZone("")
	if !addr.Is6() {
		return addr.String()
	}
	prefix, err := addr.Prefix(64)
	if err != nil {
		return key
	}
	return prefix.String()
}
