package dispatch

import (
	"testing"

	"insider-campaign/internal/provider"
)

func TestOutcome(t *testing.T) {
	tests := []struct {
		name   string
		result provider.Result
		before bool
		want   Outcome
	}{
		{"accepted", provider.Accepted, false, Outcome{Status: StatusSent, MaybeDelivered: true}},
		{"accepted after an uncertain attempt", provider.Accepted, true, Outcome{Status: StatusSent, MaybeDelivered: true}},
		{"refused", provider.Refused, false, Outcome{Status: StatusFailed}},
		{"refused after an uncertain attempt", provider.Refused, true, Outcome{Status: StatusUnknown, MaybeDelivered: true}},
		{"not accepted", provider.NotAccepted, false, Outcome{Status: StatusQueued, RetryIn: retryIn}},
		{"not accepted after an uncertain attempt", provider.NotAccepted, true, Outcome{Status: StatusQueued, MaybeDelivered: true, RetryIn: retryIn}},
		{"uncertain", provider.Uncertain, false, Outcome{Status: StatusQueued, MaybeDelivered: true, RetryIn: retryIn}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := outcome(test.result, test.before); got != test.want {
				t.Errorf("got %+v, want %+v", got, test.want)
			}
		})
	}
}
