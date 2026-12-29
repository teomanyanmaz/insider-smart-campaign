package provider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

var message = Message{
	ID: "01980000-0000-7000-8000-000000000001", Channel: "email",
	Address: "ayse@example.com", Subject: "Merhaba", Body: "Sepetin <b> seni bekliyor",
}

func serve(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return New(server.URL, 1)
}

func drop(w http.ResponseWriter) {
	connection, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		panic(err)
	}
	connection.Close()
}

func TestRequest(t *testing.T) {
	var method, path, key, body string
	client := serve(t, func(_ http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		method, path, key, body = r.Method, r.URL.Path, r.Header.Get("Idempotency-Key"), string(data)
	})
	if result, err := client.Send(t.Context(), message); result != Accepted || err != nil {
		t.Fatalf("result = %d, %v", result, err)
	}
	if method != "POST" || path != "/messages" || key != message.ID {
		t.Errorf("got %s %s with key %q", method, path, key)
	}
	want := `{"channel":"email","to":"ayse@example.com","subject":"Merhaba","body":"Sepetin <b> seni bekliyor"}`
	if body != want {
		t.Errorf("body = %s, want %s", body, want)
	}
}

func TestResults(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/elsewhere") // Only means something for a redirect.
			w.WriteHeader(code)
		}
	}
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    Result
	}{
		{"accepted", status(200), Accepted},
		{"accepted for later", status(202), Accepted},
		{"redirect as GET", status(302), NotAccepted},
		{"redirect as POST", status(307), NotAccepted},
		{"bad request", status(400), Refused},
		{"too many requests", status(429), NotAccepted},
		{"server error", status(500), NotAccepted},
		{"unavailable", status(503), NotAccepted},
		{"dropped connection", func(w http.ResponseWriter, _ *http.Request) { drop(w) }, Uncertain},
		{"no answer in time", func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body) // The end of the request is only noticed after its body.
			<-r.Context().Done()
		}, Uncertain},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var mu sync.Mutex
			requests := 0
			client := serve(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests++
				mu.Unlock()
				test.handler(w, r)
			})
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			result, err := client.Send(ctx, message)
			if result != test.want || (err == nil) != (test.want == Accepted) {
				t.Errorf("result = %d, %v, want %d", result, err, test.want)
			}
			mu.Lock()
			defer mu.Unlock()
			if requests != 1 {
				t.Errorf("%d requests", requests)
			}
		})
	}
}

// The caller has no time limit here, so only the client's own one can end it.
func TestOwnTimeout(t *testing.T) {
	client := serve(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second): // Without a limit the test fails instead of hanging.
		}
	})
	if client.timeout != Timeout {
		t.Errorf("timeout = %s, want %s", client.timeout, Timeout)
	}
	client.timeout = 100 * time.Millisecond
	if result, err := client.Send(t.Context(), message); result != Uncertain || err == nil {
		t.Errorf("result = %d, %v", result, err)
	}
}

func TestNeverConnected(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	if result, err := New(server.URL, 1).Send(t.Context(), message); result != NotAccepted || err == nil {
		t.Errorf("result = %d, %v", result, err)
	}
}

// Messages that wait for a connection would later leave together.
func TestConnectingTakesNotLong(t *testing.T) {
	begin := time.Now()
	// This address is reserved for documentation, so nothing ever answers.
	result, err := New("http://192.0.2.1", 1).Send(t.Context(), message)
	if result != NotAccepted || err == nil {
		t.Errorf("result = %d, %v", result, err)
	}
	if took := time.Since(begin); took > time.Second {
		t.Errorf("took %s", took)
	}
}

// Go only repeats a request by itself on a connection that worked before.
func TestBrokenConnectionIsNotRepeated(t *testing.T) {
	var mu sync.Mutex
	var senders []string
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		senders = append(senders, r.RemoteAddr)
		first := len(senders) == 1
		mu.Unlock()
		if !first {
			drop(w)
		}
	})
	if result, err := client.Send(t.Context(), message); result != Accepted {
		t.Fatalf("result = %d, %v", result, err)
	}
	if result, err := client.Send(t.Context(), message); result != Uncertain {
		t.Errorf("result = %d, %v", result, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(senders) != 2 || senders[0] != senders[1] {
		t.Errorf("requests came from %q, want 2 on the same connection", senders)
	}
}
