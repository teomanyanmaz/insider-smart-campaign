package dispatch

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/provider"
)

const (
	// Limit is the most that may be sent in any second on one channel.
	Limit = 100
	// PerSecond is lower, because requests that leave evenly can still arrive
	// closer together.
	PerSecond = 90
	spacing   = time.Second / PerSecond

	// Parallel is how many messages of a channel one worker handles at a time.
	Parallel  = 20
	batchSize = Parallel / 2 // The next batch gets ready while this one is sent.

	leaseTime = 30 * time.Second
	// minLease is what must be left at the last check. It has to be enough for the wait
	// for the slot, the request and saving the result. Otherwise another worker could
	// send the same message at the same time.
	minLease = 10 * time.Second
	// QueueTimeout is the longest that one call of a Queue may take.
	QueueTimeout = 2 * time.Second

	// maxLate keeps delayed messages from leaving together with the ones after them.
	maxLate = 50 * time.Millisecond

	// startEarly is how long before its slot a message is checked. Without it, a
	// database that is always a bit slow would make every message miss its slot.
	startEarly = 250 * time.Millisecond

	idleTime = 500 * time.Millisecond // Until the next look at an empty queue.
)

// Start is what the last check before a request says.
type Start int

const (
	// StartLost means that it can't be sent now: the channel is paused, or too little
	// of the lease is left.
	StartLost Start = iota
	StartSend
	// StartSkipped means that the message is finished without a request. The person
	// may not or can't get it any more, or it was tried too often or for too long.
	StartSkipped
)

// Queue is the database side of sending. Tests make it slow or broken.
type Queue interface {
	// Claim leases up to limit messages that are due, the oldest first. There are
	// none while the channel is paused.
	Claim(ctx context.Context, channel campaign.Channel, limit int, lease time.Duration) ([]Message, error)
	// ReserveSlots books count slots in a row, which no other worker gets. It
	// returns how long after its answer the first one starts.
	ReserveSlots(ctx context.Context, channel campaign.Channel, count int, spacing time.Duration) (time.Duration, error)
	// Start checks the pause, lease, limits, consent and address, and saves the attempt.
	Start(ctx context.Context, m Message, minLease time.Duration) (Start, error)
	// Finish saves the outcome, pauses the channel if it says so, and gives the lease back.
	Finish(ctx context.Context, m Message, outcome Outcome) error
	// Release puts a message back as it was when it was claimed.
	Release(ctx context.Context, m Message) error
}

// Sender sends one message with one request.
type Sender interface {
	Send(ctx context.Context, m provider.Message) (provider.Result, error)
}

// Dispatcher sends what is in the queue. Several can share one queue.
type Dispatcher struct {
	queue  Queue
	sender Sender
}

// New returns a Dispatcher. Nothing happens before Run.
func New(queue Queue, sender Sender) *Dispatcher {
	return &Dispatcher{queue, sender}
}

// Run sends until ctx ends. Then it finishes the running requests and puts the
// other claimed messages back before it returns.
func (d *Dispatcher) Run(ctx context.Context) {
	var channels sync.WaitGroup
	defer channels.Wait()
	for _, channel := range []campaign.Channel{campaign.ChannelSMS, campaign.ChannelEmail} {
		channels.Go(func() { d.runChannel(ctx, channel) })
	}
}

func (d *Dispatcher) runChannel(ctx context.Context, channel campaign.Channel) {
	var sends sync.WaitGroup
	defer sends.Wait()
	busy := make(chan struct{}, Parallel)
	for {
		for range batchSize {
			select {
			case busy <- struct{}{}:
			case <-ctx.Done():
				return
			}
		}
		batch := d.nextBatch(ctx, channel)
		for range batchSize - len(batch) {
			<-busy
		}
		for _, next := range batch {
			sends.Go(func() {
				defer func() { <-busy }()
				d.send(ctx, next.message, next.slot)
			})
		}
		if len(batch) == 0 && !waitUntil(ctx, time.Now().Add(idleTime)) {
			return
		}
	}
}

// slot is when a message may be sent. The database clock decides, and it is only
// known here to within the time that its answer took.
type slot struct {
	from time.Time // Surely not too early.
	to   time.Time // Surely not too late.
}

type claimed struct {
	message Message
	slot    slot
}

// nextBatch claims messages and their slots. After an error it returns none, and
// the next try comes after a pause.
func (d *Dispatcher) nextBatch(ctx context.Context, channel campaign.Channel) []claimed {
	if ctx.Err() != nil {
		return nil
	}
	// A shutdown in the middle would leave messages leased to nobody.
	ctx = context.WithoutCancel(ctx)
	messages, err := d.queue.Claim(ctx, channel, batchSize, leaseTime)
	if err != nil {
		slog.Error("dispatch", "channel", channel, "error", err)
		return nil
	}
	if len(messages) == 0 {
		return nil
	}
	asked := time.Now()
	wait, err := d.queue.ReserveSlots(ctx, channel, len(messages), spacing)
	if err != nil {
		slog.Error("dispatch", "channel", channel, "error", err)
		// All at once, because a shutdown may be waiting and each one can time out.
		var releases sync.WaitGroup
		defer releases.Wait()
		for _, m := range messages {
			releases.Go(func() { d.release(ctx, m) })
		}
		return nil
	}
	answered := time.Now()
	batch := make([]claimed, len(messages))
	for i, m := range messages {
		after := wait + time.Duration(i)*spacing
		batch[i] = claimed{m, slot{from: answered.Add(after), to: asked.Add(after + maxLate)}}
	}
	return batch
}

func (d *Dispatcher) send(ctx context.Context, m Message, slot slot) {
	inTime := waitUntil(ctx, slot.from.Add(-startEarly))
	// A shutdown must not stop a request halfway, or nobody knows if it arrived.
	ctx = context.WithoutCancel(ctx)
	if !inTime {
		d.release(ctx, m)
		return
	}
	start, err := d.queue.Start(ctx, m, minLease)
	switch {
	case err != nil:
		slog.Error("dispatch", "message", m.ID, "error", err)
		d.release(ctx, m) // Nothing was sent, even if the attempt was saved.
		return
	case start == StartSkipped:
		return
	case start == StartLost:
		d.release(ctx, m)
		return
	}
	checked := time.Now()
	waitUntil(ctx, slot.from)
	if time.Now().After(slot.to) {
		slog.Warn("slot given up, because the database was slow", "message", m.ID)
		d.release(ctx, m)
		return
	}

	sentAfter := time.Since(checked)
	result, err := d.sender.Send(ctx, provider.Message{
		ID: m.ID, Channel: string(m.Channel), Address: m.Address, Subject: m.Subject, Body: m.Body,
	})
	if err != nil {
		slog.Warn("dispatch", "message", m.ID, "error", err)
	}
	done := outcome(result, err, m)
	done.SentAfter = sentAfter
	// If this fails, the lease runs out and the message is sent again with the same
	// key. A pause that gets lost is asked for again by the next answer.
	if err := d.queue.Finish(ctx, m, done); err != nil {
		slog.Error("dispatch", "message", m.ID, "error", err)
	}
}

func (d *Dispatcher) release(ctx context.Context, m Message) {
	if err := d.queue.Release(ctx, m); err != nil {
		slog.Error("dispatch", "message", m.ID, "error", err) // Its lease runs out later.
	}
}

// waitUntil reports false when ctx ended first, also when at is already over.
func waitUntil(ctx context.Context, at time.Time) bool {
	timer := time.NewTimer(time.Until(at))
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}
