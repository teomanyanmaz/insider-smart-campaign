package dispatch

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/provider"
)

// slowest holds one message, and everything takes as long as it may.
type slowest struct {
	claimed        bool
	minLease       time.Duration
	checked, saved time.Time
	sent           bool
	done           func()
}

func (s *slowest) Claim(_ context.Context, channel campaign.Channel, _ int, _ time.Duration) ([]Message, error) {
	if channel != campaign.ChannelSMS || s.claimed {
		return nil, nil
	}
	s.claimed = true
	return []Message{{ID: "1"}}, nil
}

func (s *slowest) ReserveSlots(context.Context, campaign.Channel, int, time.Duration) (time.Duration, error) {
	return time.Second, nil
}

func (s *slowest) Start(_ context.Context, _ Message, minLease time.Duration) (Start, error) {
	s.checked, s.minLease = time.Now(), minLease
	time.Sleep(startEarly + maxLate) // A later answer gives the slot up.
	return StartSend, nil
}

func (s *slowest) Send(context.Context, provider.Message) (provider.Result, error) {
	s.sent = true
	time.Sleep(provider.Timeout)
	return provider.Uncertain, errors.New("no answer")
}

func (s *slowest) Finish(context.Context, Message, Outcome) error {
	time.Sleep(QueueTimeout)
	s.saved = time.Now()
	s.done()
	return nil
}

func (s *slowest) Release(context.Context, Message) error {
	s.done()
	return nil
}

// If the lease ended before the result is saved, another worker could send the same
// message while the first request is still running. The time in here is not real.
func TestLeaseIsLongEnoughForTheSlowestRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		s := &slowest{done: cancel}
		New(s, s).Run(ctx)
		if !s.sent || s.saved.IsZero() {
			t.Fatal("nothing was sent")
		}
		if needed := s.saved.Sub(s.checked); needed >= s.minLease {
			t.Errorf("a request can need %s after the check, but only %s of the lease must be left", needed, s.minLease)
		}
	})
}
