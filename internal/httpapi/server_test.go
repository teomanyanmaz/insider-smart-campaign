package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"insider-campaign/internal/testdb"
)

type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

func get(t *testing.T, db Pinger, target string) *httptest.ResponseRecorder {
	t.Helper()
	return send(t, db, httptest.NewRequest(http.MethodGet, target, nil))
}

func send(t *testing.T, db Pinger, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	web := fstest.MapFS{
		"index.html":    {Data: []byte("<title>app</title>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	rec := httptest.NewRecorder()
	New(db, nil, Campaigns{}, web).ServeHTTP(rec, req)
	return rec
}

func TestRoutes(t *testing.T) {
	down := fakeDB{err: errors.New("dial tcp: secret-host refused")}
	tests := []struct {
		name   string
		db     Pinger
		target string
		status int
		body   string
	}{
		{"healthy", fakeDB{}, "/healthz", 200, `"status":"ok"`},
		{"healthy without database", down, "/healthz", 200, `"status":"ok"`},
		{"ready", fakeDB{}, "/readyz", 200, `"database":"ok"`},
		{"not ready without database", down, "/readyz", 503, `"database":"unavailable"`},
		{"app", fakeDB{}, "/", 200, "<title>app</title>"},
		{"app route survives reload", fakeDB{}, "/campaigns/1", 200, "<title>app</title>"},
		{"asset", fakeDB{}, "/assets/app.js", 200, "console.log"},
		{"missing asset", fakeDB{}, "/assets/old.js", 404, ""},
		{"unknown api route is not the app", fakeDB{}, "/api/nope", 404, `"error":"not found"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := get(t, tt.db, tt.target)
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if !strings.Contains(rec.Body.String(), tt.body) {
				t.Errorf("body = %q, want it to contain %q", rec.Body, tt.body)
			}
			if strings.Contains(rec.Body.String(), "secret-host") {
				t.Error("response leaks the database error")
			}
			if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
				t.Errorf("Content-Security-Policy = %q", csp)
			}
		})
	}
}

func TestReadyWithRealDatabase(t *testing.T) {
	if rec := get(t, testdb.Pool(t), "/readyz"); rec.Code != http.StatusOK {
		t.Errorf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestWrongMethods(t *testing.T) {
	tests := []struct {
		method, target string
		status         int
	}{
		{http.MethodPost, "/healthz", 405},
		{http.MethodPost, "/readyz", 405},
		{http.MethodPost, "/", 405},
		{http.MethodDelete, "/campaigns/1", 405},
		{http.MethodPut, "/assets/app.js", 405},
		{http.MethodPost, "/api/nope", 404},
		{http.MethodHead, "/healthz", 200},
		{http.MethodHead, "/", 200},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.target, func(t *testing.T) {
			rec := send(t, fakeDB{}, httptest.NewRequest(tt.method, tt.target, nil))
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if tt.status != 405 {
				return
			}
			if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
				t.Errorf("Allow = %q", allow)
			}
			if !strings.Contains(rec.Body.String(), `"error":"method not allowed"`) {
				t.Errorf("body = %q", rec.Body)
			}
		})
	}
}

// Accepted requests reach the router, which answers 404 for this path.
func TestCrossOriginRequests(t *testing.T) {
	const host = "127.0.0.1:8080"
	tests := []struct {
		name    string
		method  string
		headers map[string]string
		status  int
	}{
		{"other website", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"other port on this machine", http.MethodPost, map[string]string{"Sec-Fetch-Site": "same-site"}, 403},
		{"delete from other website", http.MethodDelete, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"old browser, other website", http.MethodPost, map[string]string{"Origin": "https://evil.example"}, 403},
		{"old browser, hidden origin", http.MethodPost, map[string]string{"Origin": "null"}, 403},
		{"our app", http.MethodPost, map[string]string{"Sec-Fetch-Site": "same-origin"}, 404},
		{"old browser, our app", http.MethodPost, map[string]string{"Origin": "http://" + host}, 404},
		{"command line", http.MethodPost, nil, 404},
		{"reading from other website", http.MethodGet, map[string]string{"Sec-Fetch-Site": "cross-site"}, 404},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, "http://"+host+"/api/nope", nil)
			for name, value := range tt.headers {
				req.Header.Set(name, value)
			}
			rec := send(t, fakeDB{}, req)
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if tt.status == 403 && !strings.Contains(rec.Body.String(), `"error":"cross-origin request rejected"`) {
				t.Errorf("body = %q", rec.Body)
			}
		})
	}
}
