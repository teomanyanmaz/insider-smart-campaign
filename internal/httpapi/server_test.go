package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

func get(t *testing.T, db Pinger, target string) *httptest.ResponseRecorder {
	t.Helper()
	web := fstest.MapFS{
		"index.html":    {Data: []byte("<title>app</title>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	rec := httptest.NewRecorder()
	New(db, web).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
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
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set; make test sets it")
	}
	pool, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if rec := get(t, pool, "/readyz"); rec.Code != http.StatusOK {
		t.Errorf("status = %d, body = %s", rec.Code, rec.Body)
	}
}
