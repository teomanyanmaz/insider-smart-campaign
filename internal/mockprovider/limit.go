package mockprovider

import (
	"sync"
	"time"
)

const maxPerSecond = 100

// limiter allows maxPerSecond requests in any second, not only in each second of
// the clock. Otherwise 200 could pass around the change from one to the next.
type limiter struct {
	mu   sync.Mutex
	last [maxPerSecond]time.Time // When the last ones were allowed, as a ring.
	next int                     // The oldest, which is replaced next.
}

// allow returns 0, or how long to wait. A refused request doesn't count, or a
// client that keeps trying would never get through.
func (l *limiter) allow(now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if wait := l.last[l.next].Add(time.Second).Sub(now); wait > 0 {
		return wait
	}
	l.last[l.next] = now
	l.next = (l.next + 1) % maxPerSecond
	return 0
}
