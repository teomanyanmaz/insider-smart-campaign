package campaign

import (
	"fmt"
	"sync"
	"time"
)

// Limits on briefs for the whole app, because every brief costs AI tokens and
// there is no login to limit each person.
const (
	briefsPerMinute = 10
	briefsAtOnce    = 2
	// Nobody knows when a running brief finishes, so this is a guess.
	busyRetryAfter = 5 * time.Second
)

// LimitError means that too many briefs were sent.
type LimitError struct {
	RetryAfter time.Duration
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("too many briefs, try again in %s", e.RetryAfter)
}

// briefLimit counts the briefs of the last minute and the running ones.
type briefLimit struct {
	mu      sync.Mutex
	started []time.Time // At most briefsPerMinute, oldest first.
	running int
}

// start takes a place or returns a *LimitError. A refused brief doesn't count.
// finish must be called once.
func (l *briefLimit) start() (finish func(), err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.started) == briefsPerMinute {
		if wait := time.Minute - now.Sub(l.started[0]); wait > 0 {
			return nil, &LimitError{wait}
		}
	}
	if l.running == briefsAtOnce {
		return nil, &LimitError{busyRetryAfter}
	}
	if len(l.started) == briefsPerMinute {
		l.started = l.started[1:]
	}
	l.started = append(l.started, now)
	l.running++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.running--
	}, nil
}
