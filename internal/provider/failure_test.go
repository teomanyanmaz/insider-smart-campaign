package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	date := func(after time.Duration) string { return now.Add(after).Format(http.TimeFormat) }
	tests := []struct {
		name, value, date string // date is the Date header, which is the provider's clock.
		want              time.Duration
	}{
		{"seconds", "120", "", 2 * time.Minute},
		{"spaces", " 7 ", "", 7 * time.Second},
		{"date", date(90 * time.Second), date(0), 90 * time.Second},
		{"date without the provider's clock", date(90 * time.Second), "", 90 * time.Second},
		{"the provider's clock is an hour ahead", date(time.Hour + 30*time.Second), date(time.Hour), 30 * time.Second},
		{"the provider's clock is an hour behind", date(-time.Hour + 30*time.Second), date(-time.Hour), 30 * time.Second},
		{"old date format", now.Add(time.Minute).Format("Monday, 02-Jan-06 15:04:05 GMT"), date(0), time.Minute},
		{"a day", "86400", "", 24 * time.Hour},

		// 0 means that nothing usable was said.
		{"missing", "", "", 0},
		{"now", "0", "", 0},
		{"negative", "-5", "", 0},
		{"fraction", "1.5", "", 0},
		{"words", "soon", "", 0},
		{"date in the past", date(-time.Minute), date(0), 0},
		{"more than a day", "86401", "", 0},
		{"date in a year", date(365 * 24 * time.Hour), date(0), 0},
		{"too large for a duration", "9999999999999999", "", 0},
		{"too large for a number", "99999999999999999999999", "", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			header := http.Header{}
			header.Set("Retry-After", test.value)
			header.Set("Date", test.date)
			if got := retryAfter(header, now); got != test.want {
				t.Errorf("%q = %s, want %s", test.value, got, test.want)
			}
		})
	}
	if got := retryAfter(http.Header{}, now); got != 0 {
		t.Errorf("no header = %s", got)
	}
}

func TestFailuresSayWhy(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(code)
		}
	}
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    Reason
		wait    time.Duration
	}{
		{"limited", status(429), ReasonLimited, 7 * time.Second},
		{"unavailable", status(503), ReasonServerError, 7 * time.Second},
		{"refused", status(422), ReasonRefused, 0},
		{"redirect", status(302), ReasonUnexpected, 0},
		{"dropped", func(w http.ResponseWriter, _ *http.Request) { drop(w) }, ReasonDropped, 0},
		{"timeout", func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		}, ReasonTimeout, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := serve(t, test.handler)
			client.timeout = 200 * time.Millisecond
			_, err := client.Send(context.Background(), message)
			failure, ok := errors.AsType[*Failure](err)
			if !ok || failure.Reason != test.want || failure.RetryAfter != test.wait || failure.Error() == "" {
				t.Errorf("got %+v, want %s after %s", failure, test.want, test.wait)
			}
		})
	}

	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	_, err := New(server.URL, 1).Send(t.Context(), message)
	if failure, ok := errors.AsType[*Failure](err); !ok || failure.Reason != ReasonNoConnection {
		t.Errorf("no connection: got %+v", failure)
	}
}
