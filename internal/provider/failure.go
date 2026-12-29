package provider

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Reason says why a request didn't end with an accepted message.
type Reason string

// They are saved, so the database knows the same list.
const (
	ReasonRefused      Reason = "refused"
	ReasonLimited      Reason = "limited"
	ReasonServerError  Reason = "server_error"
	ReasonTimeout      Reason = "timeout"
	ReasonDropped      Reason = "dropped" // The connection ended before the answer.
	ReasonNoConnection Reason = "no_connection"
	ReasonUnexpected   Reason = "unexpected"
)

// Failure is the error of Send.
type Failure struct {
	Reason Reason
	// RetryAfter is only for ReasonLimited and ReasonServerError. It is 0 when the
	// provider didn't say how long to wait, or said something unusable.
	RetryAfter time.Duration
	Err        error
}

func (f *Failure) Error() string { return f.Err.Error() }
func (f *Failure) Unwrap() error { return f.Err }

// maxRetryAfter is the longest wait that is believed. One wrong header would
// otherwise stop a channel for all campaigns.
const maxRetryAfter = 24 * time.Hour

// retryAfter reads the Retry-After header, which holds seconds or a date.
func retryAfter(header http.Header, now time.Time) time.Duration {
	value := strings.TrimSpace(header.Get("Retry-After"))
	var wait time.Duration
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		wait = time.Duration(seconds) * time.Second
	} else if until, err := http.ParseTime(value); err == nil {
		// The date is from the provider's clock, which can differ from ours.
		if theirs, err := http.ParseTime(header.Get("Date")); err == nil {
			now = theirs
		}
		wait = until.Sub(now)
	}
	if wait < 0 || wait > maxRetryAfter {
		return 0
	}
	return wait
}
