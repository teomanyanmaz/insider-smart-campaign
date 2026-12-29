// Package dispatch sends the messages of approved campaigns.
package dispatch

import (
	"errors"
	"math/rand/v2"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/provider"
)

// Status is where a message is on its way. Every status except StatusQueued is final.
type Status string

const (
	StatusQueued Status = "queued"
	StatusSent   Status = "sent"
	StatusFailed Status = "failed"
	// StatusUnknown means that it may have arrived, but nobody can tell.
	StatusUnknown Status = "unknown"
	// The skipped ones surely didn't arrive.
	StatusSkippedConsent Status = "skipped_consent"
	StatusSkippedAddress Status = "skipped_address"
)

// Message is claimed by one worker. It holds the values from before this attempt,
// so that an attempt that never happened can be undone.
type Message struct {
	ID    string // Also the idempotency key.
	Lease string
	campaign.Message
	Attempts       int
	FirstAttemptAt *time.Time
	LastAttemptAt  *time.Time
	MaybeDelivered bool
}

const (
	// MaxAttempts is how often a message is sent at most.
	MaxAttempts = 5
	// MaxRetryTime is how long after its first attempt a message is tried again. An
	// old message may no longer make sense.
	MaxRetryTime = 15 * time.Minute

	// defaultPause is for a provider that wants a pause but doesn't say how long.
	defaultPause = 5 * time.Second
)

// backoff is how long to wait after each attempt. Together it is more than 4
// minutes, so that a short outage of the provider doesn't end whole campaigns.
var backoff = [MaxAttempts - 1]time.Duration{5 * time.Second, 20 * time.Second, time.Minute, 3 * time.Minute}

// Outcome is what an attempt changes about a message.
type Outcome struct {
	// Status is StatusQueued when the message should be tried again. It ends anyway
	// when that would be after MaxRetryTime.
	Status         Status
	MaybeDelivered bool
	RetryIn        time.Duration // Only for StatusQueued.
	// Limited pauses the whole channel for RetryIn, and the attempt doesn't count.
	Limited   bool
	Result    string        // For the list of attempts: "accepted" or a provider.Reason.
	SentAfter time.Duration // How long after the answer of Start the request left.
}

// outcome decides what happens after a request. err explains the result.
func outcome(result provider.Result, err error, m Message) Outcome {
	done := Outcome{Status: StatusQueued, MaybeDelivered: m.MaybeDelivered, Result: string(provider.ReasonUnexpected)}
	failure, known := errors.AsType[*provider.Failure](err)
	if known {
		done.Result = string(failure.Reason)
	}
	switch result {
	case provider.Accepted:
		return Outcome{Status: StatusSent, MaybeDelivered: true, Result: "accepted"}
	case provider.Limited:
		done.Limited, done.RetryIn = true, defaultPause
		if known && failure.RetryAfter > 0 {
			done.RetryIn = failure.RetryAfter
		}
		return done
	case provider.Refused:
		return done.ended()
	case provider.NotAccepted:
	default: // It may have arrived. The same key makes trying again safe.
		done.MaybeDelivered = true
	}
	if m.Attempts+1 >= MaxAttempts {
		return done.ended()
	}
	wait := backoff[m.Attempts]
	// Messages that failed together must not all come back together.
	random := rand.N(wait / 5)
	if known {
		// Trying earlier would only use up the attempts.
		wait = max(wait, failure.RetryAfter)
	}
	done.RetryIn = wait + random
	return done
}

// ended gives a message that won't be tried again its final status.
func (o Outcome) ended() Outcome {
	o.Status = StatusFailed
	if o.MaybeDelivered {
		o.Status = StatusUnknown
	}
	return o
}
