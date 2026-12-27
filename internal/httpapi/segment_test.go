package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"insider-campaign/internal/segment"
	"insider-campaign/internal/store"
	"insider-campaign/internal/testdb"
)

const istanbul = `{"conditions": [{"field": "city", "op": "in", "value": ["İstanbul"]}]}`

type fakeAudiences struct {
	audience store.Audience
	err      error
	calls    int
}

func (f *fakeAudiences) PreviewAudience(context.Context, segment.Rule) (store.Audience, error) {
	f.calls++
	return f.audience, f.err
}

func preview(audiences AudienceCounter, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	New(fakeDB{}, audiences, Campaigns{}, fstest.MapFS{}).ServeHTTP(rec,
		httptest.NewRequest(http.MethodPost, "/api/segment/preview", strings.NewReader(body)))
	return rec
}

func TestSegmentPreview(t *testing.T) {
	audiences := &fakeAudiences{audience: store.Audience{
		AsOf:       time.Date(2026, 12, 26, 9, 30, 0, 0, time.UTC),
		TotalUsers: 5000, MatchedUsers: 223, SMS: 145, Email: 175,
	}}
	rec := preview(audiences, istanbul)
	want := `{"description":["Lives in İstanbul"],"as_of":"2026-12-26T09:30:00Z",` +
		`"total_users":5000,"matched_users":223,"recipients":{"sms":145,"email":175}}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != want {
		t.Errorf("got %d %s\nwant 200 %s", rec.Code, got, want)
	}
}

func TestSegmentPreviewErrors(t *testing.T) {
	tests := []struct {
		name, body string
		err        error
		status     int
		want       string
	}{
		{"not JSON", `hello`, nil, 400, `"error":"the request is not a segment rule"`},
		{"as_of from the browser", `{"conditions": [], "as_of": "2020-01-01T00:00:00Z"}`, nil, 400, `not a segment rule`},
		{"too large", strings.Repeat(" ", segment.MaxRuleBytes+1), nil, 413, `"error":"the rule is too large"`},
		{"empty rule", `{"conditions": []}`, nil, 422, `"problems":[{"condition":null,"message":"Add at least one condition."}]`},
		{"consent as a field", `{"conditions": [{"field": "sms_consent", "op": "is", "value": false}]}`, nil, 422,
			`"problems":[{"condition":0,"message":"Unknown field \"sms_consent\"."}]`},
		{"slow query", istanbul, store.ErrTooSlow, 503, `try again`},
		{"no database connection in time", istanbul, context.DeadlineExceeded, 503, `try again`},
		{"database error", istanbul, errors.New("secret-host refused"), 500, `"error":"could not count the audience"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			audiences := &fakeAudiences{err: tt.err}
			rec := preview(audiences, tt.body)
			if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.want) {
				t.Errorf("got %d %s, want %d with %s", rec.Code, rec.Body, tt.status, tt.want)
			}
			if tt.err == nil && audiences.calls > 0 {
				t.Error("a rejected rule reached the database")
			}
			if strings.Contains(rec.Body.String(), "secret-host") {
				t.Error("response leaks the database error")
			}
		})
	}
}

func TestSegmentPreviewStopsWaitingForABody(t *testing.T) {
	normal := bodyTimeout
	bodyTimeout = 50 * time.Millisecond
	t.Cleanup(func() { bodyTimeout = normal })
	server := httptest.NewServer(New(fakeDB{}, &fakeAudiences{}, Campaigns{}, fstest.MapFS{}))
	t.Cleanup(server.Close)

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// Announces 100 bytes, sends one and stops.
	if _, err := io.WriteString(conn, "POST /api/segment/preview HTTP/1.1\r\nHost: test\r\nContent-Length: 100\r\n\r\n{"); err != nil {
		t.Fatal(err)
	}
	answer, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(answer, "400") {
		t.Errorf("got %q, %v, want status 400", answer, err)
	}
}

func TestSegmentFields(t *testing.T) {
	rec := get(t, fakeDB{}, "/api/segment/fields")
	var got segmentFields
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || len(got.Fields) != len(segment.Fields) || len(got.Cities) != 81 || got.MaxConditions != segment.MaxConditions {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	// The rule editor builds its period list and value inputs from these.
	for _, want := range []string{
		`{"name":"since","label":"in the last","kind":"days_ago"},{"name":"during","label":"during","kind":"period"}`,
		`{"name":"last_month","label":"Last month","group":"Days to years"}`,
		`{"name":"last_november","label":"Last November","group":"Months"}`,
		`{"name":"winter","label":"Winter","group":"Seasons"}`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("the response does not contain %s", want)
		}
	}
}

func TestSegmentPreviewShowsTheDatesItCounted(t *testing.T) {
	// 00:30 on 1 December in Turkey, but still November in UTC.
	audiences := &fakeAudiences{audience: store.Audience{AsOf: time.Date(2026, 11, 30, 21, 30, 0, 0, time.UTC)}}
	rec := preview(audiences, `{"conditions": [{"field": "purchased", "op": "during", "value": {"period": "last_month"}}]}`)
	if want := `"Ordered last month (1–30 November 2026)"`; rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("got %d %s, want %s", rec.Code, rec.Body, want)
	}
}

func TestSegmentMethods(t *testing.T) {
	for target, allow := range map[string]string{"/api/segment/fields": "GET, HEAD", "/api/segment/preview": "POST"} {
		rec := send(t, fakeDB{}, httptest.NewRequest(http.MethodDelete, target, nil))
		if rec.Code != 405 || rec.Header().Get("Allow") != allow {
			t.Errorf("DELETE %s = %d, Allow %q, want 405, %q", target, rec.Code, rec.Header().Get("Allow"), allow)
		}
	}
}

// Goes through the whole backend, from the request to the seeded database.
func TestSegmentPreviewWithRealDatabase(t *testing.T) {
	pool := testdb.Pool(t)
	if _, err := store.SeedUsers(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	rec := preview(store.New(pool), `{"conditions": [
		{"field": "city", "op": "in", "value": ["İstanbul"]},
		{"field": "abandoned_cart", "op": "since", "value": {"days_ago": 30}}
	]}`)
	var got audiencePreview
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || got.TotalUsers != 5000 || got.MatchedUsers == 0 ||
		got.Recipients.SMS == 0 || got.Recipients.SMS >= got.MatchedUsers ||
		got.Recipients.Email == 0 || got.Recipients.Email >= got.MatchedUsers {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}
