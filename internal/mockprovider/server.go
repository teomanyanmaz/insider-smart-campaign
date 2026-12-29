// Package mockprovider is a fake SMS and email service. It stands in for another
// company's service, so it shares no types with the rest of the app.
package mockprovider

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
	"uuid"
)

// maxBodyBytes has room for the longest email, also when it is all emoji.
const maxBodyBytes = 64 << 10

// Deliveries remembers what was delivered. Tests replace the database with it.
type Deliveries interface {
	// SaveDelivery does nothing when the key is already saved.
	SaveDelivery(ctx context.Context, key, channel string) error
}

// Delay is how long an answer takes, picked at random between the two.
type Delay struct {
	Min, Max time.Duration
}

type message struct {
	Channel string `json:"channel"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// New returns the handler of a service without faults.
func New(deliveries Deliveries, delay Delay) http.Handler {
	return NewFaulty(deliveries, delay, Faults{})
}

// NewFaulty returns the handler of the service.
func NewFaulty(deliveries Deliveries, delay Delay, faults Faults) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		write(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /messages", handleMessage(deliveries, delay, faults))
	return mux
}

func handleMessage(deliveries Deliveries, delay Delay, faults Faults) http.HandlerFunc {
	limits := map[string]*limiter{"sms": {}, "email": {}}
	periods := map[string]*limitPeriod{"sms": {}, "email": {}}
	return func(w http.ResponseWriter, r *http.Request) {
		var m message
		if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, maxBodyBytes), &m); err != nil {
			writeError(w, http.StatusBadRequest, "the body is not a message")
			return
		}
		limit, ok := limits[m.Channel]
		if !ok || m.To == "" || m.Body == "" || (m.Channel == "email") != (m.Subject != "") {
			writeError(w, http.StatusBadRequest, "the message is not complete")
			return
		}
		key, err := uuid.Parse(r.Header.Get("Idempotency-Key"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "the Idempotency-Key must be a UUID")
			return
		}
		if retryAfter, refused := periods[m.Channel].refuses(time.Now(), faults); refused {
			w.Header().Set("Retry-After", retryAfter)
			writeError(w, http.StatusTooManyRequests, "this channel is busy")
			return
		}
		// A repeated key counts too, because it is a request like any other.
		if wait := limit.allow(time.Now()); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(roundUp(wait)))
			writeError(w, http.StatusTooManyRequests, "too many messages on this channel")
			return
		}
		if !delay.wait(r.Context()) {
			return // The sender gave up, and nothing was delivered.
		}
		if happens(faults.ServerError) {
			writeError(w, http.StatusInternalServerError, "something went wrong")
			return
		}
		if err := deliveries.SaveDelivery(r.Context(), key.String(), m.Channel); err != nil {
			slog.Error("mock provider", "error", err)
			// It may be saved, and an error status would say that it surely isn't.
			panic(http.ErrAbortHandler) // Drops the connection.
		}
		if happens(faults.Drop) {
			panic(http.ErrAbortHandler)
		}
		write(w, http.StatusOK, map[string]string{"status": "accepted"})
	}
}

// roundUp gives whole seconds. Rounding down would let the sender come back too early.
func roundUp(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}

// wait reports false when ctx ended first.
func (d Delay) wait(ctx context.Context) bool {
	pause := d.Min
	if d.Max > d.Min {
		pause += rand.N(d.Max - d.Min)
	}
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	write(w, status, map[string]string{"error": message})
}

func write(w http.ResponseWriter, status int, body map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.MarshalWrite(w, body); err != nil {
		slog.Warn("write response", "error", err)
	}
}
