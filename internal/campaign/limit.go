package campaign

import (
	"fmt"
	"sync"
	"time"
)

// Limits on AI calls for the whole app, because every call costs tokens and
// there is no login to limit each person. Briefs and texts are counted apart.
const (
	callsPerMinute = 10
	callsAtOnce    = 2
	// Nobody knows when a running call finishes, so this is a guess.
	busyRetryAfter = 5 * time.Second
)

// LimitError means that the AI was asked too often.
type LimitError struct {
	RetryAfter time.Duration
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("too many AI requests, try again in %s", e.RetryAfter)
}

// callLimit counts the calls of the last minute and the running ones.
type callLimit struct {
	mu      sync.Mutex
	started []time.Time // At most callsPerMinute, oldest first.
	running int
}

// start takes a place or returns a *LimitError. A refused call doesn't count.
// finish must be called once.
func (l *callLimit) start() (finish func(), err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.started) == callsPerMinute {
		if wait := time.Minute - now.Sub(l.started[0]); wait > 0 {
			return nil, &LimitError{wait}
		}
	}
	if l.running == callsAtOnce {
		return nil, &LimitError{busyRetryAfter}
	}
	if len(l.started) == callsPerMinute {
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
