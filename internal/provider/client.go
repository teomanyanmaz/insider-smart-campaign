// Package provider sends messages to the SMS and email service.
package provider

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"
)

// Timeout is the longest that one request takes.
const Timeout = 5 * time.Second

// connectTimeout is short, because messages that wait for a connection miss their
// send slot, and would then leave together and break the rate limit. It is enough
// for the mock provider. One that is far away needs more, and a lower rate.
const connectTimeout = 50 * time.Millisecond

// Result says what is known about a message after a request.
type Result int

const (
	// Uncertain means that the message may have arrived. It is the zero value,
	// because it is the careful one.
	Uncertain Result = iota
	Accepted
	// NotAccepted means that the message surely didn't arrive, but could later.
	NotAccepted
	// Limited means that the provider wants no messages on this channel for a while.
	// This one surely didn't arrive.
	Limited
	// Refused means that the same message will never be accepted.
	Refused
)

// Message is one SMS or email.
type Message struct {
	ID      string // The idempotency key, so it is the same on every attempt.
	Channel string
	Address string
	Subject string // Empty for an SMS.
	Body    string
}

type request struct {
	Channel string `json:"channel"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// Client sends every message with exactly one request.
type Client struct {
	url     string
	timeout time.Duration // A field so that a test does not have to wait for it.
	http    *http.Client
}

// New returns a client for the service at baseURL that keeps up to connections
// open. It should be the number of messages that are sent at the same time.
func New(baseURL string, connections int) *Client {
	return &Client{
		url:     baseURL + "/messages",
		timeout: Timeout,
		http: &http.Client{
			Transport: &http.Transport{
				DialContext:         (&net.Dialer{Timeout: connectTimeout}).DialContext,
				MaxIdleConnsPerHost: connections,
				// Shorter than the provider's. Using a connection while the other
				// side closes it would make the message uncertain.
				IdleConnTimeout: 30 * time.Second,
			},
			// Following a redirect is a second request that no rate limit knows about.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Send sends a message once. Every result except Accepted comes with a *Failure.
func (c *Client) Send(ctx context.Context, m Message) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	// Without a connection nothing can have arrived, whatever the error is.
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})

	body, err := json.Marshal(request{m.Channel, m.Address, m.Subject, m.Body})
	if err != nil {
		return NotAccepted, &Failure{Reason: ReasonUnexpected, Err: fmt.Errorf("send message: %w", err)}
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return NotAccepted, &Failure{Reason: ReasonUnexpected, Err: fmt.Errorf("send message: %w", err)}
	}
	// Go repeats a request with an idempotency key by itself when a connection
	// breaks, and the rate limit would not know. It can't without GetBody.
	r.GetBody = nil
	r.Header.Set("Idempotency-Key", m.ID)
	r.Header.Set("Content-Type", "application/json")

	response, err := c.http.Do(r)
	if err != nil {
		if !connected.Load() {
			return NotAccepted, &Failure{Reason: ReasonNoConnection, Err: fmt.Errorf("reach the provider: %w", err)}
		}
		reason := ReasonDropped
		if errors.Is(err, context.DeadlineExceeded) {
			reason = ReasonTimeout
		}
		return Uncertain, &Failure{Reason: reason, Err: fmt.Errorf("send message: %w", err)}
	}
	defer response.Body.Close()
	// The connection can only be used again when the answer was read.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))

	switch status := response.StatusCode; {
	case status >= 200 && status < 300:
		return Accepted, nil
	case status == http.StatusTooManyRequests:
		wait := retryAfter(response.Header, time.Now())
		return Limited, &Failure{ReasonLimited, wait, fmt.Errorf("the provider wants a pause of %s", wait)}
	case status >= 400 && status < 500:
		return Refused, &Failure{Reason: ReasonRefused, Err: fmt.Errorf("the provider refused the message with status %d", status)}
	case status >= 500:
		wait := retryAfter(response.Header, time.Now())
		return NotAccepted, &Failure{ReasonServerError, wait, fmt.Errorf("the provider answered with status %d", status)}
	default:
		return NotAccepted, &Failure{Reason: ReasonUnexpected, Err: fmt.Errorf("the provider answered with status %d", status)}
	}
}
