package dispatch

import (
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/provider"
)

// Metrics is the state of one channel, for all campaigns and workers together.
type Metrics struct {
	Channel  campaign.Channel
	Messages map[Status]int
	// Requests counts by result: "accepted" or a provider.Reason. A message can have
	// several, and one whose worker crashed has none.
	Requests map[string]int
	// Retrying is how many queued messages were already tried and wait for the next time.
	Retrying int
	Paused   time.Duration // How much longer the channel is paused.
}

// NewMetrics returns metrics that name every status and result. One that is missing
// until it happens the first time would look like a gap, not like a 0.
func NewMetrics(channel campaign.Channel) Metrics {
	return Metrics{
		Channel: channel,
		Messages: map[Status]int{
			StatusQueued: 0, StatusSent: 0, StatusFailed: 0, StatusUnknown: 0, StatusSkippedConsent: 0, StatusSkippedAddress: 0,
		},
		Requests: map[string]int{
			"accepted": 0, string(provider.ReasonRefused): 0, string(provider.ReasonLimited): 0,
			string(provider.ReasonServerError): 0, string(provider.ReasonTimeout): 0, string(provider.ReasonDropped): 0,
			string(provider.ReasonNoConnection): 0, string(provider.ReasonUnexpected): 0,
		},
	}
}
