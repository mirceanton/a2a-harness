package renders

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// identityLimiter keeps one token bucket per Keycloak subject, so one runaway agent cannot exhaust
// the endpoint for the others. Idle entries are evicted on access to keep the map bounded by the
// identities actually uploading.
type identityLimiter struct {
	mu      sync.Mutex
	entries map[string]*identityLimit
	every   time.Duration
	burst   int
}

type identityLimit struct {
	limiter *rate.Limiter
	last    time.Time
}

func newIdentityLimiter(every time.Duration, burst int) *identityLimiter {
	return &identityLimiter{entries: map[string]*identityLimit{}, every: every, burst: burst}
}

func (l *identityLimiter) allow(subject string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, entry := range l.entries {
		if now.Sub(entry.last) > 10*time.Minute {
			delete(l.entries, key)
		}
	}
	entry := l.entries[subject]
	if entry == nil {
		entry = &identityLimit{limiter: rate.NewLimiter(rate.Every(l.every), l.burst)}
		l.entries[subject] = entry
	}
	entry.last = now
	return entry.limiter.AllowN(now, 1)
}
