package dispatch

import (
	"math"
	"time"

	"insider-campaign/internal/campaign"
)

// Counts is how many messages of a channel have each status.
type Counts struct {
	Queued, Sent, Failed, Unknown, SkippedConsent, SkippedAddress int
	// Took is the time from the first request to the last result so far.
	Took time.Duration
}

// Average is how many messages were sent per second. There is none before the end,
// or when it was over so quickly that the number would mean nothing.
func (c Counts) Average() (perSecond int, ok bool) {
	if c.Queued > 0 || c.Took < time.Second {
		return 0, false
	}
	return int(math.Round(float64(c.Sent) / c.Took.Seconds())), true
}

// Progress is how far the sending of a campaign is.
type Progress struct {
	SMS, Email Counts
}

// Finished reports whether every message has its final status.
func (p Progress) Finished() bool { return p.SMS.Queued == 0 && p.Email.Queued == 0 }

// CampaignProgress is the progress of one of several campaigns.
type CampaignProgress struct {
	CampaignID int64
	Progress
}

// Overview is what is being sent right now.
type Overview struct {
	// PerSecond counts the messages of all campaigns, because they share the limit.
	PerSecond map[campaign.Channel]int
	Sending   []CampaignProgress // Newest first, without the finished ones.
	// LastApprovedAt shows that there is a new campaign, also when it was sent too
	// quickly to appear in Sending. It is nil when nothing was approved yet.
	LastApprovedAt *time.Time
	Channels       map[campaign.Channel]Activity
	// Failures are the newest requests that failed, the last one first. Those that hit
	// a limit are left out. One pause has many, and they would hide everything else.
	Failures []Failure
}

// GraphSeconds is how far the graph of the dashboard goes back.
const GraphSeconds = 60

// Activity is what a channel did so far, for all campaigns together.
type Activity struct {
	Metrics
	// Seconds are the last ones that are surely complete, the oldest first.
	Seconds [GraphSeconds]Second
}

// Second counts the requests that left within one second of the clock.
type Second struct {
	Requests int
	Failed   int // How many of them the provider didn't accept.
}

// Failure is a request that the provider didn't accept.
type Failure struct {
	ID         int64
	At         time.Time
	CampaignID int64
	Channel    campaign.Channel
	Address    string
	Reason     string
	Status     Status // Of the message now, so it shows how it went on.
}
