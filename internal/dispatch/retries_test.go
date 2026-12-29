package dispatch_test

import (
	"bytes"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/mockprovider"
	"insider-campaign/internal/provider"
	"insider-campaign/internal/store"
)

// switching is a provider whose faults change with every request.
func switching(t *testing.T, pool *pgxpool.Pool, faults ...mockprovider.Faults) (url string, requests func() int) {
	t.Helper()
	var services []http.Handler
	for _, f := range faults {
		services = append(services, mockprovider.NewFaulty(store.New(pool), mockprovider.Delay{}, f))
	}
	var mu sync.Mutex
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		service := services[min(count, len(services)-1)] // The last one goes on.
		count++
		mu.Unlock()
		service.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL, func() int { mu.Lock(); defer mu.Unlock(); return count }
}

func TestRetriesEndWithTheRightStatus(t *testing.T) {
	broken, drops, works := mockprovider.Faults{ServerError: 1}, mockprovider.Faults{Drop: 1}, mockprovider.Faults{}
	tests := []struct {
		name      string
		faults    []mockprovider.Faults
		want      string
		requests  int
		delivered int
	}{
		{"never accepted", []mockprovider.Faults{broken}, "failed", 5, 0},
		{"accepted without an answer, then only errors", []mockprovider.Faults{drops, broken}, "unknown", 5, 1},
		{"accepted without an answer, then a repeat", []mockprovider.Faults{drops, works}, "sent", 2, 1},
		{"works at last", []mockprovider.Faults{broken, broken, broken, broken, works}, "sent", 5, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pool := approved(t, 1, 0)
			url, requests := switching(t, pool, test.faults...)
			stop := start(t, 2, store.New(pool), provider.New(url, dispatch.Parallel))
			eventually(t, test.want, func() bool {
				// The real waits are together more than 4 minutes. TestOutcome checks them.
				run(t, pool, "UPDATE messages SET next_attempt_at = now() WHERE status = 'queued' AND lease IS NULL")
				return statuses(t, pool)["queued"] == 0
			})
			stop()
			if got := statuses(t, pool); !maps.Equal(got, map[string]int{test.want: 1}) {
				t.Errorf("got %v, want %s", got, test.want)
			}
			var delivered, listed int
			if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM mock_provider.deliveries),
    (SELECT count(*) FROM send_attempts a JOIN messages m ON m.id = a.message_id)`).Scan(&delivered, &listed); err != nil {
				t.Fatal(err)
			}
			if requests() != test.requests || delivered != test.delivered || listed != test.requests {
				t.Errorf("%d requests, %d delivered, %d listed, want %d, %d and all listed", requests(), delivered, listed, test.requests, test.delivered)
			}
		})
	}
}

// The provider refuses SMS for 3 seconds. The workers must wait, without a burst
// afterwards, and the emails must go on.
func TestPauseIsRespectedByAllWorkers(t *testing.T) {
	for _, format := range []string{"seconds", "date"} {
		t.Run(format, func(t *testing.T) {
			const sms, emails, pause = 60, 200, 3 * time.Second
			pool := approved(t, sms, emails)
			service := mockprovider.New(store.New(pool), mockprovider.Delay{Min: 20 * time.Millisecond, Max: 60 * time.Millisecond})
			var (
				mu         sync.Mutex
				until      time.Time
				texts      []time.Time
				emailsThen int
			)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// The channel is only in the body, which the service has to read too.
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				isSMS := bytes.Contains(body, []byte(`"channel":"sms"`))
				now := time.Now()
				mu.Lock()
				if isSMS {
					texts = append(texts, now)
					if until.IsZero() {
						until = now.Add(pause)
					}
				} else if now.Before(until) {
					emailsThen++
				}
				refuse := isSMS && now.Before(until)
				mu.Unlock()
				if refuse {
					after := "3"
					if format == "date" {
						after = until.Add(time.Second - 1).UTC().Format(http.TimeFormat)
					}
					w.Header().Set("Retry-After", after)
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				service.ServeHTTP(w, r)
			}))
			defer server.Close()

			stop := start(t, 2, store.New(pool), provider.New(server.URL, 4*dispatch.Parallel))
			eventually(t, "all messages", func() bool { return statuses(t, pool)["sent"] == sms+emails })
			stop()

			// What was already on its way when the pause began can't be stopped.
			begin := texts[0]
			var late, after []time.Time
			for _, at := range texts {
				switch since := at.Sub(begin); {
				case since >= pause:
					after = append(after, at)
				case since > time.Second:
					late = append(late, at)
				}
			}
			if len(late) > 0 {
				t.Errorf("%d SMS during the pause, the last one after %s", len(late), late[len(late)-1].Sub(begin))
			}
			if len(after) != sms {
				t.Errorf("%d SMS after the pause, want %d", len(after), sms)
			}
			if took, fastest := after[len(after)-1].Sub(after[0]), (sms-1)*time.Second/dispatch.Limit; took < fastest {
				t.Errorf("%d SMS left within %s after the pause, which is a burst", len(after), took)
			}
			if emailsThen < emails/2 {
				t.Errorf("only %d emails during the pause", emailsThen)
			}
			var counted int
			if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM messages WHERE attempts <> 1").Scan(&counted); err != nil {
				t.Fatal(err)
			}
			if counted != 0 {
				t.Errorf("%d messages counted a refused attempt", counted)
			}
		})
	}
}
