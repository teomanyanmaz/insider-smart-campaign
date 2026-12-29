package mockprovider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"insider-campaign/internal/store"
	"insider-campaign/internal/testdb"
)

const (
	sms   = `{"channel": "sms", "to": "+905551112233", "subject": "", "body": "Merhaba Ayşe"}`
	email = `{"channel": "email", "to": "ayse@example.com", "subject": "Merhaba", "body": "Sepetin seni bekliyor"}`
	key   = "01980000-0000-7000-8000-000000000001"
)

// memory counts what was saved, or fails with err.
type memory struct {
	saved int
	err   error
}

func (m *memory) SaveDelivery(context.Context, string, string) error {
	if m.err == nil {
		m.saved++
	}
	return m.err
}

func post(handler http.Handler, key, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/messages", strings.NewReader(body))
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestAnswers(t *testing.T) {
	tests := []struct {
		name, key, body string
		status          int
	}{
		{"SMS", key, sms, 200},
		{"email", key, email, 200},
		{"no key", "", sms, 400},
		{"key is not a UUID", "1", sms, 400},
		{"not JSON", key, "hello", 400},
		{"unknown channel", key, strings.Replace(sms, "sms", "push", 1), 400},
		{"no address", key, strings.Replace(sms, "+905551112233", "", 1), 400},
		{"no text", key, strings.Replace(sms, "Merhaba Ayşe", "", 1), 400},
		{"SMS with a subject", key, strings.Replace(email, `"email"`, `"sms"`, 1), 400},
		{"email without a subject", key, strings.Replace(sms, `"sms"`, `"email"`, 1), 400},
		{"too large", key, strings.Replace(sms, "Merhaba", strings.Repeat("a", maxBodyBytes), 1), 400},
		{"longest email", key, strings.Replace(email, "Sepetin", strings.Repeat("🎁", 5000), 1), 200},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			deliveries := &memory{}
			w := post(New(deliveries, Delay{}), test.key, test.body)
			if w.Code != test.status {
				t.Errorf("status = %d, want %d: %s", w.Code, test.status, w.Body)
			}
			if delivered := deliveries.saved == 1; delivered != (test.status == 200) {
				t.Errorf("%d saved with status %d", deliveries.saved, w.Code)
			}
		})
	}
}

// The delivery may be saved when only the answer of the database got lost, so
// the sender must not be told that it failed.
func TestDatabaseErrorDropsTheConnection(t *testing.T) {
	server := httptest.NewServer(New(&memory{err: errors.New("no connection")}, Delay{}))
	defer server.Close()
	r, err := http.NewRequestWithContext(t.Context(), "POST", server.URL+"/messages", strings.NewReader(sms))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Idempotency-Key", key)
	response, err := server.Client().Do(r)
	if err == nil {
		response.Body.Close()
		t.Errorf("status = %d, want no answer", response.StatusCode)
	}
}

// Workers can repeat a message at the same moment, and after a restart.
func TestRepeatedKeyIsDeliveredOnce(t *testing.T) {
	pool := testdb.Pool(t)
	first := New(store.New(pool), Delay{})
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			if w := post(first, key, sms); w.Code != 200 {
				t.Errorf("status = %d: %s", w.Code, w.Body)
			}
		})
	}
	group.Wait()
	restarted := New(store.New(pool), Delay{})
	if w := post(restarted, strings.ToUpper(key), sms); w.Code != 200 {
		t.Errorf("status = %d after a restart: %s", w.Code, w.Body)
	}

	var delivered int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM mock_provider.deliveries WHERE key = $1", key).Scan(&delivered); err != nil {
		t.Fatal(err)
	}
	if delivered != 1 {
		t.Errorf("delivered %d times", delivered)
	}
}

func TestLimitPerChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deliveries := &memory{}
		handler := New(deliveries, Delay{})
		for i := range maxPerSecond { // The same key, because repeats count too.
			if w := post(handler, key, sms); w.Code != 200 {
				t.Fatalf("request %d: status = %d", i+1, w.Code)
			}
		}
		w := post(handler, key, sms)
		if w.Code != 429 || w.Header().Get("Retry-After") != "1" {
			t.Errorf("status = %d, Retry-After = %q", w.Code, w.Header().Get("Retry-After"))
		}
		if deliveries.saved != maxPerSecond {
			t.Errorf("saved %d", deliveries.saved)
		}
		if w := post(handler, key, email); w.Code != 200 {
			t.Errorf("the other channel got status %d", w.Code)
		}
		time.Sleep(time.Second)
		if w := post(handler, key, sms); w.Code != 200 {
			t.Errorf("status = %d after waiting", w.Code)
		}
	})
}

func TestLimiterLooksAtAnySecond(t *testing.T) {
	start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	var limit limiter
	allow := func(after time.Duration, count int) (allowed int, wait time.Duration) {
		for range count {
			if w := limit.allow(start.Add(after)); w == 0 {
				allowed++
			} else {
				wait = w
			}
		}
		return allowed, wait
	}
	steps := []struct {
		after   time.Duration
		tries   int
		allowed int
		wait    time.Duration
	}{
		{0, 40, 40, 0},
		{900 * time.Millisecond, 70, 60, 100 * time.Millisecond},
		// Still within a second of the first 40. Refused ones didn't count.
		{999 * time.Millisecond, 500, 0, time.Millisecond},
		{time.Second, 50, 40, 900 * time.Millisecond},
		{1900 * time.Millisecond, 100, 60, 100 * time.Millisecond},
	}
	for _, step := range steps {
		allowed, wait := allow(step.after, step.tries)
		if allowed != step.allowed || wait != step.wait {
			t.Errorf("after %s: allowed %d, wait %s, want %d and %s", step.after, allowed, wait, step.allowed, step.wait)
		}
	}
}

func TestDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deliveries := &memory{}
		handler := New(deliveries, Delay{Min: 50 * time.Millisecond, Max: 150 * time.Millisecond})
		for range 20 {
			begin := time.Now()
			post(handler, key, sms)
			if took := time.Since(begin); took < 50*time.Millisecond || took >= 150*time.Millisecond {
				t.Errorf("took %s", took)
			}
		}

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, "POST", "/messages", strings.NewReader(sms))
		r.Header.Set("Idempotency-Key", key)
		handler.ServeHTTP(httptest.NewRecorder(), r)
		if deliveries.saved != 20 {
			t.Errorf("saved %d, want only the 20 before the sender gave up", deliveries.saved)
		}
	})
}
