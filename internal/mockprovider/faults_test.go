package mockprovider

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadFaults(t *testing.T) {
	tests := []struct {
		name                         string
		errors, drops, limits, limit string
		want                         Faults
		ok                           bool
	}{
		{"nothing set", "", "", "", "", Faults{}, true},
		{"all", "3", "1.5", "0.5", "4", Faults{ServerError: 0.03, Drop: 0.015, Limit: 0.005, LimitFor: 4 * time.Second}, true},
		{"off", "0", "0", "0", "3", Faults{LimitFor: 3 * time.Second}, true},
		{"always", "100", "", "", "", Faults{ServerError: 1}, true},
		{"too much", "101", "", "", "", Faults{}, false},
		{"negative", "", "-1", "", "", Faults{}, false},
		{"not a number", "", "NaN", "", "", Faults{}, false},
		{"words", "a lot", "", "", "", Faults{}, false},
		{"period without a length", "", "", "1", "", Faults{}, false},
		{"empty period", "", "", "1", "0", Faults{}, false},
		{"part of a second", "", "", "1", "1.5", Faults{}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ReadFaults(func(name string) string {
				return map[string]string{
					"PROVIDER_ERROR_PERCENT": test.errors, "PROVIDER_DROP_PERCENT": test.drops,
					"PROVIDER_LIMIT_PERCENT": test.limits, "PROVIDER_LIMIT_SECONDS": test.limit,
				}[name]
			})
			if got != test.want || (err == nil) != test.ok {
				t.Errorf("got %+v, %v, want %+v", got, err, test.want)
			}
		})
	}
}

func TestServerErrorDeliversNothing(t *testing.T) {
	deliveries := &memory{}
	if w := post(NewFaulty(deliveries, Delay{}, Faults{ServerError: 1}), key, sms); w.Code != 500 || deliveries.saved != 0 {
		t.Errorf("status = %d, saved %d", w.Code, deliveries.saved)
	}
}

// This is the case that makes a message uncertain: it arrived, but nobody says so.
func TestDropDeliversWithoutAnAnswer(t *testing.T) {
	deliveries := &memory{}
	server := httptest.NewServer(NewFaulty(deliveries, Delay{}, Faults{Drop: 1}))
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
	server.Close() // Waits for the handler.
	if deliveries.saved != 1 {
		t.Errorf("saved %d, want 1", deliveries.saved)
	}
}

func TestLimitPeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deliveries := &memory{}
		faults := Faults{Limit: 1, LimitFor: 90 * time.Second}
		handler := NewFaulty(deliveries, Delay{}, faults)
		time.Sleep(300 * time.Millisecond) // So that the end is not a whole second.
		end := time.Now().Add(90 * time.Second)

		var date time.Time
		for i := range 4 {
			w := post(handler, key, sms)
			header := w.Header().Get("Retry-After")
			if w.Code != 429 {
				t.Fatalf("status = %d", w.Code)
			}
			if at, err := http.ParseTime(header); err == nil {
				date = at
			} else if header != "90" {
				t.Errorf("answer %d: Retry-After = %q", i+1, header)
			}
		}
		if early := end.Sub(date); early > 0 || early <= -time.Second {
			t.Errorf("the date is %s before the end", early)
		}
		if deliveries.saved != 0 {
			t.Errorf("saved %d", deliveries.saved)
		}
	})
}

// Once a period runs, its channel is refused until the end, whatever the chance is.
func TestLimitPeriodIsPerChannelAndEnds(t *testing.T) {
	start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	begins, never := Faults{Limit: 1, LimitFor: 3 * time.Second}, Faults{}
	var texts, emails limitPeriod
	if _, refused := texts.refuses(start, begins); !refused {
		t.Fatal("no period began")
	}
	for after, want := range map[time.Duration]bool{0: true, 2999 * time.Millisecond: true, 3 * time.Second: false} {
		if _, refused := texts.refuses(start.Add(after), never); refused != want {
			t.Errorf("after %s: refused = %v", after, refused)
		}
	}
	if _, refused := emails.refuses(start, never); refused {
		t.Error("the other channel is refused too")
	}
}
