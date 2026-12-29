// Package dispatch sends the messages of approved campaigns.
package dispatch

import (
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

// Outcome is what an attempt changes about a message.
type Outcome struct {
	Status         Status
	MaybeDelivered bool
	RetryIn        time.Duration // Only for StatusQueued.
	SentAfter      time.Duration // How long after the answer of Start the request left.
}

// outcome decides what happens after a request. before says whether an earlier
// attempt may have arrived.
func outcome(result provider.Result, before bool) Outcome {
	switch result {
	case provider.Accepted:
		return Outcome{Status: StatusSent, MaybeDelivered: true}
	case provider.Refused:
		if before {
			return Outcome{Status: StatusUnknown, MaybeDelivered: true}
		}
		return Outcome{Status: StatusFailed}
	case provider.NotAccepted:
		return Outcome{Status: StatusQueued, MaybeDelivered: before, RetryIn: retryIn}
	default: // It may have arrived. The same key makes trying again safe.
		return Outcome{Status: StatusQueued, MaybeDelivered: true, RetryIn: retryIn}
	}
}
