package dispatch

import (
	"errors"
	"testing"
	"time"

	"insider-campaign/internal/provider"
)

// Messages that failed together would otherwise all come back at once.
func TestWaitsAreDifferent(t *testing.T) {
	waits := map[time.Duration]bool{}
	for range 50 {
		waits[outcome(provider.NotAccepted, errors.New("?"), Message{}).RetryIn] = true
	}
	if len(waits) < 10 {
		t.Errorf("only %d different waits", len(waits))
	}
}

func TestOutcome(t *testing.T) {
	because := func(reason provider.Reason, wait time.Duration) error {
		return &provider.Failure{Reason: reason, RetryAfter: wait, Err: errors.New("a test")}
	}
	broken, dropped := because(provider.ReasonServerError, 0), because(provider.ReasonDropped, 0)
	refused := because(provider.ReasonRefused, 0)
	tests := []struct {
		name     string
		result   provider.Result
		err      error
		attempts int // Before this one.
		before   bool
		want     Outcome // RetryIn is the shortest wait.
	}{
		{"accepted", provider.Accepted, nil, 0, false, Outcome{Status: StatusSent, MaybeDelivered: true, Result: "accepted"}},
		{"accepted after an uncertain attempt", provider.Accepted, nil, 1, true, Outcome{Status: StatusSent, MaybeDelivered: true, Result: "accepted"}},
		{"accepted at last", provider.Accepted, nil, 4, false, Outcome{Status: StatusSent, MaybeDelivered: true, Result: "accepted"}},
		{"refused", provider.Refused, refused, 0, false, Outcome{Status: StatusFailed, Result: "refused"}},
		{"refused after an uncertain attempt", provider.Refused, refused, 1, true, Outcome{Status: StatusUnknown, MaybeDelivered: true, Result: "refused"}},

		{"not accepted", provider.NotAccepted, broken, 0, false, Outcome{Status: StatusQueued, RetryIn: 5 * time.Second, Result: "server_error"}},
		{"not accepted after an uncertain attempt", provider.NotAccepted, broken, 1, true, Outcome{Status: StatusQueued, MaybeDelivered: true, RetryIn: 20 * time.Second, Result: "server_error"}},
		{"third time", provider.NotAccepted, broken, 2, false, Outcome{Status: StatusQueued, RetryIn: time.Minute, Result: "server_error"}},
		{"fourth time", provider.NotAccepted, broken, 3, false, Outcome{Status: StatusQueued, RetryIn: 3 * time.Minute, Result: "server_error"}},
		{"fifth time", provider.NotAccepted, broken, 4, false, Outcome{Status: StatusFailed, Result: "server_error"}},
		{"fifth time after an uncertain attempt", provider.NotAccepted, broken, 4, true, Outcome{Status: StatusUnknown, MaybeDelivered: true, Result: "server_error"}},
		{"the provider wants a longer wait", provider.NotAccepted, because(provider.ReasonServerError, 10*time.Minute), 0, false, Outcome{Status: StatusQueued, RetryIn: 10 * time.Minute, Result: "server_error"}},
		{"the provider wants a shorter wait", provider.NotAccepted, because(provider.ReasonServerError, time.Second), 2, false, Outcome{Status: StatusQueued, RetryIn: time.Minute, Result: "server_error"}},
		{"a longer wait after the last attempt", provider.NotAccepted, because(provider.ReasonServerError, time.Minute), 4, false, Outcome{Status: StatusFailed, Result: "server_error"}},
		{"uncertain", provider.Uncertain, dropped, 0, false, Outcome{Status: StatusQueued, MaybeDelivered: true, RetryIn: 5 * time.Second, Result: "dropped"}},
		{"uncertain at last", provider.Uncertain, dropped, 4, false, Outcome{Status: StatusUnknown, MaybeDelivered: true, Result: "dropped"}},
		{"an error without a reason", provider.NotAccepted, errors.New("?"), 0, false, Outcome{Status: StatusQueued, RetryIn: 5 * time.Second, Result: "unexpected"}},

		{"limited", provider.Limited, because(provider.ReasonLimited, 7*time.Minute), 0, false, Outcome{Status: StatusQueued, RetryIn: 7 * time.Minute, Limited: true, Result: "limited"}},
		{"limited without a time", provider.Limited, because(provider.ReasonLimited, 0), 0, true, Outcome{Status: StatusQueued, MaybeDelivered: true, RetryIn: 5 * time.Second, Limited: true, Result: "limited"}},
		{"limited doesn't use up the last attempt", provider.Limited, because(provider.ReasonLimited, time.Second), 4, false, Outcome{Status: StatusQueued, RetryIn: time.Second, Limited: true, Result: "limited"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := outcome(test.result, test.err, Message{Attempts: test.attempts, MaybeDelivered: test.before})
			longest := test.want.RetryIn
			if !test.want.Limited {
				longest += test.want.RetryIn / 5 // The random part.
			}
			if got.RetryIn < test.want.RetryIn || got.RetryIn > longest {
				t.Errorf("wait = %s, want %s to %s", got.RetryIn, test.want.RetryIn, longest)
			}
			got.RetryIn = test.want.RetryIn
			if got != test.want {
				t.Errorf("got %+v, want %+v", got, test.want)
			}
		})
	}
}
