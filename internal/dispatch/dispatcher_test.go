package dispatch_test

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/mockprovider"
	"insider-campaign/internal/provider"
	"insider-campaign/internal/store"
	"insider-campaign/internal/testdb"
)

func run(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// approved makes a campaign with this many SMS and emails, each for its own person.
func approved(t *testing.T, sms, emails int) *pgxpool.Pool {
	t.Helper()
	pool := testdb.Pool(t)
	run(t, pool, "TRUNCATE users, cart_events, orders, campaigns, messages, mock_provider.deliveries RESTART IDENTITY")
	run(t, pool, "UPDATE channel_limits SET next_slot = now(), paused_until = NULL")
	run(t, pool, `
INSERT INTO users (first_name, last_name, email, phone, city, sms_consent, email_consent, created_at)
SELECT 'Ada', 'Test', 'ada' || n || '@example.com', '+90500' || n, 'Van', true, true, now() FROM generate_series(1, $1::int) n`, max(sms, emails))
	run(t, pool, `
INSERT INTO campaigns (brief, as_of, rule, channels, channels_source, unsupported, ai_source, status, approved_at, approved_total_users, approved_matched_users)
VALUES ('b', now(), '{}', '{sms,email}', 'brief', '[]', 'mock', 'approved', now(), 1, 1)`)
	run(t, pool, "INSERT INTO messages (campaign_id, user_id, channel, address, body) SELECT 1, id, 'sms', phone, 'Merhaba' FROM users WHERE id <= $1", sms)
	run(t, pool, "INSERT INTO messages (campaign_id, user_id, channel, address, subject, body) SELECT 1, id, 'email', email, 'Konu', 'Merhaba' FROM users WHERE id <= $1", emails)
	return pool
}

func statuses(t *testing.T, pool *pgxpool.Pool) map[string]int {
	t.Helper()
	// The test may be over its own time, but the state is still worth showing.
	rows, err := pool.Query(context.WithoutCancel(t.Context()), "SELECT status, count(*) FROM messages GROUP BY status")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			t.Fatal(err)
		}
		counts[status] = count
	}
	return counts
}

// start runs dispatchers until the returned function is called, which waits for them.
func start(t *testing.T, count int, queue dispatch.Queue, sender dispatch.Sender) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	for range count {
		workers.Go(func() { dispatch.New(queue, sender).Run(ctx) })
	}
	stop = func() { cancel(); workers.Wait() }
	t.Cleanup(stop)
	return stop
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	eventuallyWithin(t, 20*time.Second, what, done)
}

func eventuallyWithin(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if done() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// senderFunc answers in place of the provider.
type senderFunc func(ctx context.Context, m provider.Message) (provider.Result, error)

func (f senderFunc) Send(ctx context.Context, m provider.Message) (provider.Result, error) {
	return f(ctx, m)
}

// The rate is measured by the other side, because that is where the limit counts.
func TestWorkersShareTheLimitAndNeverRepeat(t *testing.T) {
	const sms, emails = 270, 60
	pool := approved(t, sms, emails)
	service := mockprovider.New(store.New(pool), mockprovider.Delay{Min: 20 * time.Millisecond, Max: 150 * time.Millisecond})
	var (
		mu       sync.Mutex
		arrivals []time.Time
		refused  int
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		arrivals = append(arrivals, time.Now())
		mu.Unlock()
		answer := httptest.NewRecorder()
		service.ServeHTTP(answer, r)
		if answer.Code != http.StatusOK {
			mu.Lock()
			refused++
			mu.Unlock()
		}
		w.WriteHeader(answer.Code)
	}))
	defer server.Close()

	begin := time.Now()
	stop := start(t, 3, store.New(pool), provider.New(server.URL, 2*3*dispatch.Parallel))
	eventually(t, "all messages", func() bool { return statuses(t, pool)["sent"] == sms+emails })
	took := time.Since(begin)
	stop()

	// The provider refuses more than 100 per second of a channel.
	if refused > 0 || len(arrivals) != sms+emails {
		t.Errorf("%d requests, %d refused, want %d and 0", len(arrivals), refused, sms+emails)
	}
	if fastest := (sms - 1) * time.Second / dispatch.PerSecond; took < fastest {
		t.Errorf("took %s, but the limit allows at least %s", took, fastest)
	} else if took > 2*fastest {
		t.Errorf("took %s, much slower than the limit of %s", took, fastest)
	}
	var delivered int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM mock_provider.deliveries d JOIN messages m ON m.id = d.key").Scan(&delivered); err != nil {
		t.Fatal(err)
	}
	if delivered != sms+emails {
		t.Errorf("%d delivered", delivered)
	}
}

// A worker sent the message and crashed before it could save that.
func TestAnotherWorkerTakesOverAfterACrash(t *testing.T) {
	crash := "UPDATE messages SET lease = gen_random_uuid(), lease_until = now() + interval '300 milliseconds', attempts = 1, maybe_delivered = true, first_attempt_at = now(), last_attempt_at = now()"
	tests := []struct {
		name, change string
		want         string
		requests     int
	}{
		{"nothing changed", "SELECT 1", "sent", 1},
		{"consent withdrawn", "UPDATE users SET sms_consent = false", "unknown", 0},
		{"address changed", "UPDATE users SET phone = '+905551112233'", "unknown", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pool := approved(t, 1, 0)
			run(t, pool, "INSERT INTO mock_provider.deliveries (key, channel) SELECT id, channel FROM messages")
			run(t, pool, crash)
			run(t, pool, test.change)
			db := store.New(pool)
			service := mockprovider.New(db, mockprovider.Delay{})
			var mu sync.Mutex
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests++
				mu.Unlock()
				service.ServeHTTP(w, r)
			}))
			defer server.Close()
			stop := start(t, 2, db, provider.New(server.URL, 1))
			eventually(t, test.want, func() bool { return statuses(t, pool)[test.want] == 1 })
			stop()

			var delivered int
			if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM mock_provider.deliveries").Scan(&delivered); err != nil {
				t.Fatal(err)
			}
			if requests != test.requests || delivered != 1 {
				t.Errorf("%d requests and %d deliveries, want %d and 1", requests, delivered, test.requests)
			}
		})
	}
}

func TestWithdrawnConsentIsNeverSent(t *testing.T) {
	pool := approved(t, 30, 0)
	run(t, pool, "UPDATE users SET sms_consent = false WHERE id % 3 = 0")
	run(t, pool, "UPDATE users SET phone = NULL WHERE id % 3 = 1")
	var mu sync.Mutex
	sent := map[string]bool{}
	stop := start(t, 2, store.New(pool), senderFunc(func(_ context.Context, m provider.Message) (provider.Result, error) {
		mu.Lock()
		defer mu.Unlock()
		sent[m.Address] = true
		return provider.Accepted, nil
	}))
	eventually(t, "all messages", func() bool { return statuses(t, pool)["queued"] == 0 })
	stop()
	want := map[string]int{"sent": 10, "skipped_consent": 10, "skipped_address": 10}
	if got := statuses(t, pool); !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if len(sent) != 10 {
		t.Errorf("sent to %d people", len(sent))
	}
}

func TestShutdownFinishesRunningRequests(t *testing.T) {
	pool := approved(t, 60, 0)
	running, finish := make(chan struct{}, 60), make(chan struct{})
	stop := start(t, 1, store.New(pool), senderFunc(func(ctx context.Context, _ provider.Message) (provider.Result, error) {
		running <- struct{}{}
		<-finish
		if ctx.Err() != nil {
			t.Error("the shutdown stopped a running request")
		}
		return provider.Accepted, nil
	}))
	for range 3 {
		<-running
	}
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Error("stopped while a request was running")
	case <-time.After(300 * time.Millisecond):
	}
	close(finish)
	<-stopped

	counts := statuses(t, pool)
	if counts["sent"] < 3 || counts["sent"] > dispatch.Parallel || counts["sent"]+counts["queued"] != 60 {
		t.Errorf("after the shutdown: %v", counts)
	}
	var held int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM messages WHERE lease IS NOT NULL OR (status = 'queued' AND (maybe_delivered OR attempts > 0))").Scan(&held); err != nil {
		t.Fatal(err)
	}
	if held != 0 {
		t.Errorf("%d messages were not put back as they were", held)
	}
}

// slowQueue answers the first calls late or not at all.
type slowQueue struct {
	*store.Store
	mu      sync.Mutex
	trouble []func() error // For the next calls of Start.
	noSlots int            // How many of the next calls of ReserveSlots fail.
}

func (q *slowQueue) ReserveSlots(ctx context.Context, channel campaign.Channel, count int, spacing time.Duration) (time.Duration, error) {
	q.mu.Lock()
	fail := q.noSlots > 0
	if fail {
		q.noSlots--
	}
	q.mu.Unlock()
	if fail {
		return 0, errors.New("no connection")
	}
	return q.Store.ReserveSlots(ctx, channel, count, spacing)
}

func (q *slowQueue) Start(ctx context.Context, m dispatch.Message, minLease time.Duration) (dispatch.Start, error) {
	q.mu.Lock()
	var trouble func() error
	if len(q.trouble) > 0 {
		trouble, q.trouble = q.trouble[0], q.trouble[1:]
	}
	q.mu.Unlock()
	start, err := q.Store.Start(ctx, m, minLease)
	if trouble != nil && err == nil {
		err = trouble()
	}
	return start, err
}

// Both times the attempt is saved, but nothing is sent.
func TestMissedSlotIsUndone(t *testing.T) {
	pool := approved(t, 1, 0)
	queue := &slowQueue{Store: store.New(pool), trouble: []func() error{
		func() error { time.Sleep(400 * time.Millisecond); return nil },
		func() error { return errors.New("the answer got lost") },
	}}
	var requests []provider.Message
	stop := start(t, 1, queue, senderFunc(func(_ context.Context, m provider.Message) (provider.Result, error) {
		requests = append(requests, m) // Only one message, so never in parallel.
		return provider.Refused, errors.New("refused")
	}))
	// It would be unknown if one of the first two still counted as an attempt.
	eventually(t, "the failed message", func() bool { return statuses(t, pool)["failed"] == 1 })
	stop()
	var attempts int
	if err := pool.QueryRow(t.Context(), "SELECT attempts FROM messages").Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || attempts != 1 {
		t.Errorf("%d requests and %d attempts, want 1", len(requests), attempts)
	}
}

// verySlowQueue is always slow, like a database with a busy disk.
type verySlowQueue struct{ *store.Store }

func (q verySlowQueue) Start(ctx context.Context, m dispatch.Message, minLease time.Duration) (dispatch.Start, error) {
	time.Sleep(100 * time.Millisecond)
	return q.Store.Start(ctx, m, minLease)
}

func TestSlowDatabaseStillSends(t *testing.T) {
	pool := approved(t, 60, 0)
	stop := start(t, 1, verySlowQueue{store.New(pool)}, senderFunc(func(context.Context, provider.Message) (provider.Result, error) {
		return provider.Accepted, nil
	}))
	eventually(t, "all messages", func() bool { return statuses(t, pool)["sent"] == 60 })
	stop()
}

// Without the release, the messages would wait until their lease runs out.
func TestFailedReservationReleasesTheMessages(t *testing.T) {
	pool := approved(t, 5, 0)
	begin := time.Now()
	stop := start(t, 1, &slowQueue{Store: store.New(pool), noSlots: 2}, senderFunc(func(context.Context, provider.Message) (provider.Result, error) {
		return provider.Accepted, nil
	}))
	eventually(t, "all messages", func() bool { return statuses(t, pool)["sent"] == 5 })
	stop()
	if took := time.Since(begin); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestUncertainMessageIsTriedAgain(t *testing.T) {
	pool := approved(t, 2, 0) // To +905001 and +905002.
	second := map[string]provider.Result{"+905001": provider.Accepted, "+905002": provider.Refused}
	type request struct {
		id string
		at time.Time
	}
	var mu sync.Mutex
	requests := map[string][]request{}
	stop := start(t, 2, store.New(pool), senderFunc(func(_ context.Context, m provider.Message) (provider.Result, error) {
		mu.Lock()
		defer mu.Unlock()
		requests[m.Address] = append(requests[m.Address], request{m.ID, time.Now()})
		if len(requests[m.Address]) == 1 {
			return provider.Uncertain, errors.New("dropped connection")
		}
		return second[m.Address], nil
	}))
	eventually(t, "both messages", func() bool { return statuses(t, pool)["queued"] == 0 })
	stop()

	if got, want := statuses(t, pool), map[string]int{"sent": 1, "unknown": 1}; !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for address, sent := range requests {
		if len(sent) != 2 || sent[0].id != sent[1].id || sent[1].at.Sub(sent[0].at) < 5*time.Second {
			t.Errorf("requests to %s: %v", address, sent)
		}
	}
	var attempts int
	if err := pool.QueryRow(t.Context(), "SELECT min(attempts) + max(attempts) FROM messages").Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 4 {
		t.Errorf("%d attempts together, want 2 for each", attempts)
	}
}

// The message is checked well before its slot, and the answer takes a while. The
// saved time must be neither of the two.
func TestSavedTimeIsWhenTheRequestLeft(t *testing.T) {
	pool := approved(t, 1, 0)
	run(t, pool, "UPDATE channel_limits SET next_slot = now() + interval '1 second'")
	var slot time.Time
	if err := pool.QueryRow(t.Context(), "SELECT next_slot FROM channel_limits WHERE channel = 'sms'").Scan(&slot); err != nil {
		t.Fatal(err)
	}
	stop := start(t, 1, store.New(pool), senderFunc(func(context.Context, provider.Message) (provider.Result, error) {
		time.Sleep(300 * time.Millisecond)
		return provider.Accepted, nil
	}))
	eventually(t, "the message", func() bool { return statuses(t, pool)["sent"] == 1 })
	stop()
	var first, last, finished time.Time
	if err := pool.QueryRow(t.Context(), "SELECT first_attempt_at, last_attempt_at, finished_at FROM messages").Scan(&first, &last, &finished); err != nil {
		t.Fatal(err)
	}
	if early := slot.Sub(last); early > 100*time.Millisecond || !first.Equal(last) {
		t.Errorf("saved %s before the slot, first attempt %s, last %s", early, first, last)
	}
	if answer := finished.Sub(last); answer < 300*time.Millisecond {
		t.Errorf("saved %s before the end, but the answer took 300ms", answer)
	}
}
