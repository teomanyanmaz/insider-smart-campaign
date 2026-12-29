package httpapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/store"
)

// fakeLive answers the streams with these steps, in order. The last one stays.
type fakeLive struct {
	campaigns []store.CampaignSummary
	more      bool
	err       error
	before    int64
	steps     []func() (dispatch.Progress, error)
	overview  dispatch.Overview
	metrics   []dispatch.Metrics
	reads     int
}

func (f *fakeLive) Campaigns(_ context.Context, before int64) ([]store.CampaignSummary, bool, error) {
	f.before = before
	return f.campaigns, f.more, f.err
}

func (f *fakeLive) Progress(_ context.Context, id int64) (dispatch.Progress, error) {
	if id != 7 {
		return dispatch.Progress{}, campaign.ErrNotFound
	}
	step := f.steps[min(f.reads, len(f.steps)-1)]
	f.reads++
	return step()
}

func (f *fakeLive) Overview(context.Context) (dispatch.Overview, error) { return f.overview, f.err }

func (f *fakeLive) Metrics(context.Context) ([]dispatch.Metrics, error) { return f.metrics, f.err }

func queued(n int) func() (dispatch.Progress, error) {
	return func() (dispatch.Progress, error) {
		return dispatch.Progress{SMS: dispatch.Counts{Queued: n, Sent: 2 - n, Took: 1500 * time.Millisecond}}, nil
	}
}

func broken(err error) func() (dispatch.Progress, error) {
	return func() (dispatch.Progress, error) { return dispatch.Progress{}, err }
}

func fast(t *testing.T) {
	before := liveInterval
	liveInterval = 5 * time.Millisecond
	t.Cleanup(func() { liveInterval = before })
}

const (
	none    = `{"queued":0,"sent":0,"failed":0,"unknown":0,"skipped_consent":0,"skipped_address":0,"took_ms":null,"average":null}`
	twoLeft = `{"finished":false,"sms":{"queued":2,"sent":0,"failed":0,"unknown":0,"skipped_consent":0,"skipped_address":0,"took_ms":null,"average":null},"email":` + none + `}`
	oneLeft = `{"finished":false,"sms":{"queued":1,"sent":1,"failed":0,"unknown":0,"skipped_consent":0,"skipped_address":0,"took_ms":null,"average":null},"email":` + none + `}`
	allSent = `{"finished":true,"sms":{"queued":0,"sent":2,"failed":0,"unknown":0,"skipped_consent":0,"skipped_address":0,"took_ms":1500,"average":1},"email":` + none + `}`
)

func TestCampaignListResponse(t *testing.T) {
	created := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	approved := created.Add(time.Hour)
	live := &fakeLive{more: true, campaigns: []store.CampaignSummary{
		{ID: 9, Brief: "<b>yaz</b>", Channels: []campaign.Channel{"sms", "email"}, CreatedAt: created, ApprovedAt: &approved,
			Progress: &dispatch.Progress{SMS: dispatch.Counts{Sent: 2, Took: 1500 * time.Millisecond}}},
		{ID: 8, Brief: "b", Channels: []campaign.Channel{"email"}, CreatedAt: created},
	}}
	rec := sendTo(Campaigns{Live: Live{Store: live}}, "GET", "/api/dashboard?before=12", "")
	want := `{"campaigns":[{"id":9,"brief":"\u003cb\u003eyaz\u003c/b\u003e","channels":["sms","email"],"created_at":"2026-12-29T09:00:00Z",` +
		`"approved_at":"2026-12-29T10:00:00Z","progress":` + allSent + `},` +
		`{"id":8,"brief":"b","channels":["email"],"created_at":"2026-12-29T09:00:00Z","approved_at":null,"progress":null}],"next":8}`
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != want || live.before != 12 {
		t.Errorf("got %d before %d: %s\nwant %s", rec.Code, live.before, rec.Body, want)
	}

	rec = sendTo(Campaigns{Live: Live{Store: &fakeLive{}}}, "GET", "/api/dashboard", "")
	if got := strings.TrimSpace(rec.Body.String()); got != `{"campaigns":[],"next":null}` {
		t.Errorf("empty list: %s", got)
	}
}

func TestLiveErrors(t *testing.T) {
	const progress, dashboard, list = "/api/campaigns/7/progress", "/api/dashboard/events", "/api/dashboard"
	tests := []struct {
		name, method, target string
		err                  error
		status               int
		want                 string
	}{
		{"draft", "GET", progress, campaign.ErrNotApproved, 409, `"code":"not_approved"`},
		{"unknown campaign", "GET", "/api/campaigns/8/progress", nil, 404, `"error"`},
		{"not a number", "GET", "/api/campaigns/x/progress", nil, 404, `"error"`},
		{"slow database", "GET", progress, context.DeadlineExceeded, 503, `try again`},
		{"slow database on the dashboard", "GET", dashboard, context.DeadlineExceeded, 503, `try again`},
		{"slow database for the list", "GET", list, context.DeadlineExceeded, 503, `try again`},
		{"database error", "GET", dashboard, errors.New("secret-host refused"), 500, `something went wrong`},
		{"wrong page", "GET", list + "?before=x", nil, 400, `"error"`},
		{"negative page", "GET", list + "?before=-1", nil, 400, `"error"`},
		{"wrong method on the progress", "POST", progress, nil, 405, `"error"`},
		{"wrong method on the dashboard", "POST", dashboard, nil, 405, `"error"`},
		{"wrong method on the list", "DELETE", list, nil, 405, `"error"`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			live := &fakeLive{err: test.err, steps: []func() (dispatch.Progress, error){broken(test.err)}}
			rec := sendTo(Campaigns{Live: Live{Store: live}}, test.method, test.target, "")
			if rec.Code != test.status || !strings.Contains(rec.Body.String(), test.want) || strings.Contains(rec.Body.String(), "secret") {
				t.Errorf("got %d %s", rec.Code, rec.Body)
			}
		})
	}
}

// The end of the stream is the end of the response.
func TestProgressStream(t *testing.T) {
	fast(t)
	tests := []struct {
		name  string
		steps []func() (dispatch.Progress, error)
		want  []string
	}{
		{"until everything is sent", []func() (dispatch.Progress, error){queued(2), queued(1), queued(0)}, []string{twoLeft, oneLeft, allSent}},
		{"already finished", []func() (dispatch.Progress, error){queued(0)}, []string{allSent}},
		{"until the database fails", []func() (dispatch.Progress, error){queued(2), broken(errors.New("no connection"))}, []string{twoLeft}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			New(fakeDB{}, nil, Campaigns{Live: Live{Store: &fakeLive{steps: test.steps}}}, fstest.MapFS{}).ServeHTTP(rec,
				httptest.NewRequest("GET", "/api/campaigns/7/progress", nil))
			want := ""
			for _, data := range test.want {
				want += "event: update\ndata: " + data + "\n\n"
			}
			if rec.Body.String() != want || rec.Header().Get("Content-Type") != "text/event-stream" {
				t.Errorf("got %s\nwant %s", rec.Body, want)
			}
			// The next request on this connection must not inherit the deadline.
			if last := rec.deadlines[len(rec.deadlines)-1]; !last.IsZero() {
				t.Errorf("the last deadline is %s", last)
			}
		})
	}
}

// activity is a channel in the stream of the dashboard. Only its last second can have
// requests.
func activity(paused, retrying int, messages, requests, last string) string {
	return fmt.Sprintf(`{"paused_ms":%d,"retrying":%d,"messages":%s,"requests":%s,"seconds":[%s%s]}`, paused, retrying, messages, requests,
		strings.Repeat(`{"requests":0,"failed":0},`, dispatch.GraphSeconds-1), last)
}

var idle = activity(0, 0, `{"queued":0,"sent":0,"failed":0,"unknown":0,"skipped_consent":0,"skipped_address":0}`,
	`{"accepted":0,"limited":0,"server_error":0,"timeout":0,"dropped":0,"no_connection":0,"refused":0,"unexpected":0}`, `{"requests":0,"failed":0}`)

func TestDashboardStream(t *testing.T) {
	fast(t)
	approved := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	sms := dispatch.Activity{Metrics: dispatch.Metrics{
		Messages: map[dispatch.Status]int{"queued": 1, "sent": 2, "failed": 3, "unknown": 4, "skipped_consent": 5, "skipped_address": 6},
		Requests: map[string]int{"accepted": 1, "limited": 2, "server_error": 3, "timeout": 4, "dropped": 5, "no_connection": 6, "refused": 7, "unexpected": 8},
		Retrying: 9, Paused: 2500 * time.Millisecond,
	}}
	sms.Seconds[dispatch.GraphSeconds-1] = dispatch.Second{Requests: 90, Failed: 4}
	busy := activity(2500, 9, `{"queued":1,"sent":2,"failed":3,"unknown":4,"skipped_consent":5,"skipped_address":6}`,
		`{"accepted":1,"limited":2,"server_error":3,"timeout":4,"dropped":5,"no_connection":6,"refused":7,"unexpected":8}`, `{"requests":90,"failed":4}`)
	live := &fakeLive{overview: dispatch.Overview{
		Channels:       map[campaign.Channel]dispatch.Activity{campaign.ChannelSMS: sms},
		Failures:       []dispatch.Failure{{ID: 5, At: approved, CampaignID: 7, Channel: campaign.ChannelEmail, Address: "ada@example.com", Reason: "timeout", Status: dispatch.StatusQueued}},
		PerSecond:      map[campaign.Channel]int{campaign.ChannelSMS: 88, campaign.ChannelEmail: 3},
		Sending:        []dispatch.CampaignProgress{{CampaignID: 7, Progress: dispatch.Progress{SMS: dispatch.Counts{Queued: 2}}}},
		LastApprovedAt: &approved,
	}}
	stopping := make(chan struct{})
	server := httptest.NewServer(New(fakeDB{}, nil, Campaigns{Live: Live{Store: live, Stopping: stopping}}, fstest.MapFS{}))
	defer server.Close()
	response, err := http.Get(server.URL + "/api/dashboard/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	want := event{"update", fmt.Sprintf(`{"per_second":{"sms":88,"email":3},"limit":100,"sending":[{"campaign_id":7,"progress":%s}],"last_approved_at":"2026-12-29T10:00:00Z",`+
		`"channels":{"sms":%s,"email":%s},"failures":[{"id":5,"at":"2026-12-29T10:00:00Z","campaign_id":7,"channel":"email","address":"a•••@example.com","reason":"timeout","status":"queued"}]}`,
		twoLeft, busy, idle)}
	lines := bufio.NewScanner(response.Body)
	for range 3 {
		if got, ok := readEvent(t, lines); !ok || got != want {
			t.Fatalf("got %v, %v\nwant %v", got, ok, want)
		}
	}

	// It never ends by itself, so a shutdown has to end it.
	close(stopping)
	ended := make(chan struct{})
	go func() {
		for lines.Scan() {
		}
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the stream goes on during a shutdown")
	}
}

func TestHeadEndsAfterTheFirstUpdate(t *testing.T) {
	fast(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	rec := httptest.NewRecorder()
	New(fakeDB{}, nil, Campaigns{Live: Live{Store: &fakeLive{}}}, fstest.MapFS{}).ServeHTTP(rec,
		httptest.NewRequestWithContext(ctx, "HEAD", "/api/dashboard/events", nil))
	if rec.Code != 200 || ctx.Err() != nil {
		t.Errorf("got %d, %v", rec.Code, ctx.Err())
	}
}

func TestIdleDashboard(t *testing.T) {
	stopping := make(chan struct{})
	close(stopping)
	rec := sendTo(Campaigns{Live: Live{Store: &fakeLive{}, Stopping: stopping}}, "GET", "/api/dashboard/events", "")
	want := `data: {"per_second":{"sms":0,"email":0},"limit":100,"sending":[],"last_approved_at":null,"channels":{"sms":` + idle + `,"email":` + idle + `},"failures":[]}`
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("got %s", rec.Body)
	}
}
