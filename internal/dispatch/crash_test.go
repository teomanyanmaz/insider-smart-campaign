package dispatch_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/mockprovider"
	"insider-campaign/internal/provider"
	"insider-campaign/internal/store"
)

// watched counts what arrives at a provider, because the limit and the repeats
// matter there and not in the workers.
type watched struct {
	url string
	mu  sync.Mutex
	at  map[string][]time.Time // By channel.
	key map[string][]time.Time // By idempotency key.
}

// watch puts the counting in front of service. Answers are held back this long after
// the message was delivered.
func watch(t *testing.T, service http.Handler, hold time.Duration) *watched {
	t.Helper()
	w := &watched{at: map[string][]time.Time{}, key: map[string][]time.Time{}}
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		now := time.Now()
		// The channel is only in the body, which the service has to read too. A worker
		// that crashed can leave half a body.
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		channel, key := "email", r.Header.Get("Idempotency-Key")
		if bytes.Contains(body, []byte(`"channel":"sms"`)) {
			channel = "sms"
		}
		w.mu.Lock()
		w.at[channel] = append(w.at[channel], now)
		w.key[key] = append(w.key[key], now)
		w.mu.Unlock()
		if hold == 0 {
			service.ServeHTTP(rw, r)
			return
		}
		answer := httptest.NewRecorder()
		// What was counted is also delivered, even if the worker is killed right now.
		service.ServeHTTP(answer, r.WithContext(context.WithoutCancel(r.Context())))
		time.Sleep(hold)
		rw.WriteHeader(answer.Code)
	}))
	t.Cleanup(server.Close)
	w.url = server.URL
	return w
}

func (w *watched) requests() (count int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, at := range w.at {
		count += len(at)
	}
	return count
}

func (w *watched) of(key string) []time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.key[key])
}

// checkLimit fails if more than the limit arrived in any second.
func (w *watched) checkLimit(t *testing.T) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	for channel, at := range w.at {
		slices.SortFunc(at, time.Time.Compare)
		for i := dispatch.Limit; i < len(at); i++ {
			if within := at[i].Sub(at[i-dispatch.Limit]); within < time.Second {
				t.Errorf("%s: %d requests within %s", channel, dispatch.Limit+1, within)
				break
			}
		}
	}
}

func number(t *testing.T, pool *pgxpool.Pool, sql string) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const (
	workerDatabase = "WORKER_PROCESS_DATABASE"
	workerProvider = "WORKER_PROCESS_PROVIDER"
)

// TestWorkerProcess is not a test. It is the worker that TestKilledWorker kills,
// which has to be another process.
func TestWorkerProcess(t *testing.T) {
	if os.Getenv(workerDatabase) == "" {
		t.Skip("only for TestKilledWorker")
	}
	config, err := pgxpool.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.Database = os.Getenv(workerDatabase)
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	// Ends by itself if the test that should kill it is gone.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	dispatch.New(store.New(pool), provider.New(os.Getenv(workerProvider), 2*dispatch.Parallel)).Run(ctx)
}

// The provider delivers and then takes a while to answer, so the worker is killed
// while it waits for answers about messages that did arrive.
func TestKilledWorker(t *testing.T) {
	const sms = 200
	pool := approved(t, sms, 0)
	arrived := watch(t, mockprovider.New(store.New(pool), mockprovider.Delay{}), 150*time.Millisecond)

	worker := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWorkerProcess$")
	worker.Env = append(os.Environ(), workerDatabase+"="+pool.Config().ConnConfig.Database, workerProvider+"="+arrived.url)
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	kill := sync.OnceFunc(func() {
		if err := worker.Process.Kill(); err != nil {
			t.Error(err)
		}
		_ = worker.Wait() // It says that the worker was killed.
	})
	t.Cleanup(kill)
	eventually(t, "the first messages", func() bool { return arrived.requests() >= 60 })
	kill()
	// What was on its way still arrives and is saved.
	time.Sleep(200 * time.Millisecond)

	// The rest of the 30 seconds would only make the test slow.
	run(t, pool, "UPDATE messages SET lease_until = now() + interval '2 seconds' WHERE lease IS NOT NULL")
	rows, err := pool.Query(t.Context(), `
SELECT m.id::text, m.lease_until, d.key IS NOT NULL
FROM messages m LEFT JOIN mock_provider.deliveries d ON d.key = m.id WHERE m.lease IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	type held struct {
		until     time.Time
		delivered bool
	}
	left := map[string]held{}
	unanswered := 0
	for rows.Next() {
		var id string
		var h held
		if err := rows.Scan(&id, &h.until, &h.delivered); err != nil {
			t.Fatal(err)
		}
		left[id] = h
		if h.delivered {
			unanswered++
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if unanswered == 0 {
		t.Fatal("no message arrived without being saved, so this proves nothing")
	}
	before := arrived.requests()

	stop := start(t, 2, store.New(pool), provider.New(arrived.url, 2*dispatch.Parallel))
	eventually(t, "all messages", func() bool { return statuses(t, pool)["queued"] == 0 })
	stop()

	if got := statuses(t, pool); !maps.Equal(got, map[string]int{"sent": sms}) {
		t.Errorf("got %v, want all sent", got)
	}
	if delivered := number(t, pool, "SELECT count(*) FROM mock_provider.deliveries d JOIN messages m ON m.id = d.key"); delivered != sms {
		t.Errorf("%d delivered, want %d", delivered, sms)
	}
	// Only the unanswered ones are sent again, with the same key.
	if got := arrived.requests(); got != sms+unanswered {
		t.Errorf("%d requests, %d of them before the crash, want %d and %d repeats", got, before, sms, unanswered)
	}
	for id, h := range left {
		at, want := arrived.of(id), 1
		if h.delivered {
			want = 2
		}
		if len(at) != want || at[len(at)-1].Before(h.until) {
			t.Errorf("message %s arrived at %v, want %d times and the last one after %s", id, at, want, h.until)
		}
	}
	arrived.checkLimit(t)
}

// Every fault at once, and much more often than in the app.
func TestFaultsNeverRepeatOrLoseAMessage(t *testing.T) {
	const each = 120 // Enough for about 15 messages that use up all attempts.
	pool := approved(t, each, each)
	arrived := watch(t, mockprovider.NewFaulty(store.New(pool), mockprovider.Delay{Min: 10 * time.Millisecond, Max: 80 * time.Millisecond},
		mockprovider.Faults{ServerError: 0.3, Drop: 0.4, Limit: 0.01, LimitFor: time.Second}), 0)
	stop := start(t, 3, store.New(pool), provider.New(arrived.url, 2*3*dispatch.Parallel))
	// The number of pauses is random, and each one takes about 2 seconds.
	eventuallyWithin(t, time.Minute, "all messages", func() bool {
		// The real waits are together more than 4 minutes. TestOutcome checks them.
		run(t, pool, "UPDATE messages SET next_attempt_at = now() WHERE status = 'queued' AND lease IS NULL AND next_attempt_at > now()")
		return statuses(t, pool)["queued"] == 0
	})
	stop()

	const deliveries = "SELECT count(*) FROM messages m LEFT JOIN mock_provider.deliveries d ON d.key = m.id WHERE "
	for what, sql := range map[string]string{
		"sent but not delivered":             deliveries + "m.status = 'sent' AND d.key IS NULL",
		"failed but delivered":               deliveries + "m.status = 'failed' AND d.key IS NOT NULL",
		"with a status that can't happen":    deliveries + "m.status NOT IN ('sent', 'failed', 'unknown')",
		"tried too often":                    deliveries + "m.attempts > 5",
		"delivered with an unknown key":      "SELECT count(*) FROM mock_provider.deliveries WHERE key NOT IN (SELECT id FROM messages)",
		"with another number of requests":    "SELECT count(*) FROM messages m WHERE attempts <> (SELECT count(*) FROM send_attempts a WHERE a.message_id = m.id AND a.result <> 'limited')",
		"still leased although all are done": deliveries + "m.lease IS NOT NULL",
	} {
		if count := number(t, pool, sql); count != 0 {
			t.Errorf("%d messages %s", count, what)
		}
	}
	const attempts = "SELECT count(*) FROM send_attempts a JOIN messages m ON m.id = a.message_id WHERE a.result " // Others left theirs.
	// Without a connection, nothing arrives.
	if listed, got := number(t, pool, attempts+"<> 'no_connection'"), arrived.requests(); listed != got {
		t.Errorf("%d requests listed, but %d arrived", listed, got)
	}
	for _, result := range []string{"server_error", "dropped"} {
		if number(t, pool, attempts+"= '"+result+"'") == 0 {
			t.Errorf("no request ended with %s, so this proves nothing", result)
		}
	}
	arrived.checkLimit(t)
}

// shortLease makes the lease shorter than the pause of the test. The real 30 seconds
// would make the test slow.
type shortLease struct{ *store.Store }

func (s shortLease) Claim(ctx context.Context, channel campaign.Channel, limit int, _ time.Duration) ([]dispatch.Message, error) {
	return s.Store.Claim(ctx, channel, limit, 1500*time.Millisecond)
}

func (s shortLease) Start(ctx context.Context, m dispatch.Message, _ time.Duration) (dispatch.Start, error) {
	return s.Store.Start(ctx, m, 500*time.Millisecond)
}

// A message that is held during the pause would lose its lease, and then two workers
// would send it.
func TestPauseCanBeLongerThanTheLease(t *testing.T) {
	const sms, pause = 60, 4 * time.Second
	pool := approved(t, sms, 0)
	var (
		mu    sync.Mutex
		began time.Time
		sent  = map[string][]time.Duration{} // After the pause began.
	)
	stop := start(t, 2, shortLease{store.New(pool)}, senderFunc(func(_ context.Context, m provider.Message) (provider.Result, error) {
		mu.Lock()
		defer mu.Unlock()
		if began.IsZero() {
			began = time.Now()
			return provider.Limited, &provider.Failure{Reason: provider.ReasonLimited, RetryAfter: pause, Err: errors.New("too many")}
		}
		sent[m.ID] = append(sent[m.ID], time.Since(began))
		return provider.Accepted, nil
	}))
	eventually(t, "the pause", func() bool {
		return number(t, pool, "SELECT count(*) FROM channel_limits WHERE channel = 'sms' AND paused_until > now()") == 1
	})
	time.Sleep(time.Second) // For the requests that were already on their way.
	if held := number(t, pool, "SELECT count(*) FROM messages WHERE lease IS NOT NULL"); held != 0 {
		t.Errorf("%d messages are held during the pause", held)
	}
	eventually(t, "all messages", func() bool { return statuses(t, pool)["sent"] == sms })
	stop()

	if len(sent) != sms {
		t.Errorf("%d messages sent, want %d", len(sent), sms)
	}
	waited := 0
	for id, at := range sent {
		if len(at) != 1 {
			t.Errorf("message %s was sent %d times", id, len(at))
		}
		if at[0] > time.Second && at[0] < pause {
			t.Errorf("message %s was sent %s into the pause", id, at[0])
		}
		if at[0] >= pause {
			waited++
		}
	}
	// Up to 250 ms of messages were already checked when the pause began, and a few more
	// left before it was saved. Without the check in Start, all 40 claimed ones would.
	if waited < 25 {
		t.Errorf("only %d messages waited for the end of the pause", waited)
	}
}
