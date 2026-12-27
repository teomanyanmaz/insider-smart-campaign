package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/llm"
	"insider-campaign/internal/segment"
	"insider-campaign/internal/store"
	"insider-campaign/internal/testdb"
)

type fakeCampaigns struct {
	draft    campaign.Draft
	audience store.Audience
	err      error
	calls    []string
}

func (f *fakeCampaigns) Create(_ context.Context, brief string) (campaign.Draft, error) {
	f.calls = append(f.calls, "create "+brief)
	return f.draft, f.err
}

func (f *fakeCampaigns) OpenCampaign(_ context.Context, id int64) (campaign.Draft, store.Audience, error) {
	f.calls = append(f.calls, fmt.Sprintf("open %d", id))
	return f.draft, f.audience, f.err
}

func (f *fakeCampaigns) SetIgnored(_ context.Context, id int64, index int32, ignored bool) (campaign.Draft, error) {
	f.calls = append(f.calls, fmt.Sprintf("set %d/%d %v", id, index, ignored))
	return f.draft, f.err
}

func sendTo(campaigns Campaigns, method, target, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	New(fakeDB{}, nil, campaigns, fstest.MapFS{}).ServeHTTP(rec, httptest.NewRequest(method, target, strings.NewReader(body)))
	return rec
}

func TestCampaignResponses(t *testing.T) {
	rule, err := segment.Parse([]byte(`{"conditions": [{"field": "purchased", "op": "during", "value": {"period": "last_month"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	draft := campaign.Draft{
		NewDraft: campaign.NewDraft{
			Brief: "kadın",
			// Already 1 December in Turkey, so last month is November.
			AsOf:     time.Date(2026, 11, 30, 21, 30, 0, 0, time.UTC),
			Rule:     rule,
			Channels: []campaign.Channel{campaign.ChannelEmail},
			Unsupported: []campaign.Item{
				{Unsupported: campaign.Unsupported{Text: "kadın", Reason: campaign.ReasonUnknownField}, Ignored: true},
			},
			Source: campaign.SourceMock,
		},
		ID: 7, Status: campaign.StatusDraft, Version: 2, CreatedAt: time.Date(2026, 11, 30, 21, 31, 0, 0, time.UTC),
	}
	fields := func(unsupported string) string {
		return `{"id":7,"brief":"kadın","as_of":"2026-11-30T21:30:00Z","description":["Ordered last month (1–30 November 2026)"],` +
			`"channels":["email"],"channels_from_brief":false,"unsupported":[` + unsupported + `],` +
			`"ai_source":"mock","status":"draft","version":2,"created_at":"2026-11-30T21:31:00Z"`
	}
	item := `{"text":"kadın","reason":"unknown_field",` +
		`"explanation":"We have no data about this, so the audience can't be filtered by it.","ignored":true}`
	withoutItems := draft
	withoutItems.Unsupported = nil

	tests := []struct {
		method, target, body string
		draft                campaign.Draft
		status               int
		want, call           string
	}{
		{"POST", "/api/campaigns", `{"brief": "kadın"}`, draft, 201, fields(item) + `}`, "create kadın"},
		{"POST", "/api/campaigns", `{"brief": "kadın"}`, withoutItems, 201, fields(``) + `}`, "create kadın"},
		{"GET", "/api/campaigns/7", ``, draft, 200,
			fields(item) + `,"audience":{"total_users":50,"matched_users":9,"recipients":{"sms":4,"email":5}}}`, "open 7"},
		{"PUT", "/api/campaigns/7/unsupported/0", `{"ignored": true}`, draft, 200, fields(item) + `}`, "set 7/0 true"},
		{"PUT", "/api/campaigns/7/unsupported/3", `{"ignored": false}`, draft, 200, fields(item) + `}`, "set 7/3 false"},
	}
	for _, tt := range tests {
		fake := &fakeCampaigns{draft: tt.draft, audience: store.Audience{TotalUsers: 50, MatchedUsers: 9, SMS: 4, Email: 5}}
		rec := sendTo(Campaigns{fake, fake}, tt.method, tt.target, tt.body)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != tt.status || got != tt.want {
			t.Errorf("%s %s: got %d %s\nwant %d %s", tt.method, tt.target, rec.Code, got, tt.status, tt.want)
		}
		if !reflect.DeepEqual(fake.calls, []string{tt.call}) {
			t.Errorf("%s %s called %q, want %q", tt.method, tt.target, fake.calls, tt.call)
		}
	}
}

func TestCampaignErrors(t *testing.T) {
	const create, open, item = "POST /api/campaigns", "GET /api/campaigns/7", "PUT /api/campaigns/7/unsupported/0"
	secret := errors.New("secret-host refused")
	aiFailed := func(err error) error { return fmt.Errorf("%w: %w", campaign.ErrAIFailed, err) }
	tests := []struct {
		name, route string
		err         error
		status      int
		want        string
		retryAfter  string
	}{
		{"empty brief", create, campaign.ErrEmptyBrief, 422, `"error":"the brief is empty"`, ""},
		{"long brief", create, campaign.ErrBriefTooLong, 422, `"error":"the brief is too long"`, ""},
		{"no audience", create, &campaign.NoAudienceError{}, 422,
			`{"error":"the brief doesn't say who to reach","unsupported":[]}`, ""},
		{"audience can't be used", create, &campaign.NoAudienceError{Unsupported: []campaign.Unsupported{{Text: "Sadık", Reason: campaign.ReasonNoExactValue}}}, 422,
			`{"error":"the brief has no audience that can be used","unsupported":[{"text":"Sadık","reason":"no_exact_value","explanation":"This needs`, ""},
		{"over the cap", create, &campaign.LimitError{RetryAfter: 41*time.Second + time.Millisecond}, 429, `try again`, "42"},
		{"AI down", create, aiFailed(secret), 502, `the AI could not read the brief`, ""},
		{"AI too slow", create, aiFailed(context.DeadlineExceeded), 502, `the AI could not read the brief`, ""},
		{"AI invalid", create, aiFailed(campaign.ErrInvalidOutput), 502, `the AI could not read the brief`, ""},
		{"not saved", create, secret, 500, `something went wrong`, ""},
		{"database too slow", create, context.DeadlineExceeded, 503, `try again`, ""},
		{"unknown campaign", open, fmt.Errorf("open: %w", campaign.ErrNotFound), 404, `not found`, ""},
		{"slow count", open, store.ErrTooSlow, 503, `try again`, ""},
		{"rule no longer valid", open, fmt.Errorf("%w: %w", campaign.ErrUnusable, secret), 500, `create a new one from the brief`, ""},
		{"unknown item", item, campaign.ErrNotFound, 404, `not found`, ""},
		{"choice not saved", item, secret, 500, `something went wrong`, ""},
	}
	for _, tt := range tests {
		fake := &fakeCampaigns{err: tt.err}
		method, target, _ := strings.Cut(tt.route, " ")
		body := map[string]string{create: `{"brief": "hi"}`, item: `{"ignored": true}`}[tt.route]
		rec := sendTo(Campaigns{fake, fake}, method, target, body)
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.want) || rec.Header().Get("Retry-After") != tt.retryAfter {
			t.Errorf("%s: got %d %s, Retry-After %q, want %d with %s, %q",
				tt.name, rec.Code, rec.Body, rec.Header().Get("Retry-After"), tt.status, tt.want, tt.retryAfter)
		}
		if strings.Contains(rec.Body.String(), "secret-host") {
			t.Errorf("%s: the response leaks internal details", tt.name)
		}
	}
}

func TestInvalidCampaignRequestsStopEarly(t *testing.T) {
	const item = "/api/campaigns/7/unsupported/0"
	tests := []struct {
		name, method, target, body string
		status                     int
	}{
		{"not JSON", "POST", "/api/campaigns", `hello`, 400},
		{"as_of from the browser", "POST", "/api/campaigns", `{"brief": "hi", "as_of": "2020-01-01T00:00:00Z"}`, 400},
		{"brief twice", "POST", "/api/campaigns", `{"brief": "a", "brief": "b"}`, 400},
		{"brief as a number", "POST", "/api/campaigns", `{"brief": 1}`, 400},
		{"broken text", "POST", "/api/campaigns", "{\"brief\": \"\xff\"}", 400},
		{"too large", "POST", "/api/campaigns", `{"brief": "` + strings.Repeat("a", maxCampaignBody) + `"}`, 413},
		{"no choice", "PUT", item, `{}`, 400},
		{"null choice", "PUT", item, `{"ignored": null}`, 400},
		{"choice as text", "PUT", item, `{"ignored": "true"}`, 400},
		{"extra key", "PUT", item, `{"ignored": true, "status": "approved"}`, 400},
		{"campaign is not a number", "GET", "/api/campaigns/new", ``, 404},
		{"campaign number too big", "GET", "/api/campaigns/99999999999999999999", ``, 404},
		{"item is not a number", "PUT", "/api/campaigns/7/unsupported/x", `{"ignored": true}`, 404},
		{"item number too big", "PUT", "/api/campaigns/7/unsupported/4294967296", `{"ignored": true}`, 404},
		{"wrong method", "GET", "/api/campaigns", ``, 405},
		{"delete", "DELETE", "/api/campaigns/7", ``, 405},
		{"wrong method on an item", "POST", item, `{"ignored": true}`, 405},
	}
	for _, tt := range tests {
		fake := &fakeCampaigns{}
		rec := sendTo(Campaigns{fake, fake}, tt.method, tt.target, tt.body)
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), `"error"`) || len(fake.calls) > 0 {
			t.Errorf("%s: got %d %s after %q, want %d and no calls", tt.name, rec.Code, rec.Body, fake.calls, tt.status)
		}
	}
}

// waitingAI answers only when it is told to stop.
type waitingAI struct{ called, stopped chan struct{} }

func (a waitingAI) SuggestSegment(ctx context.Context, _ string, _ []string) ([]byte, error) {
	close(a.called)
	<-ctx.Done()
	close(a.stopped)
	return nil, ctx.Err()
}

func countCampaigns(t *testing.T, db *pgxpool.Pool) (n int) {
	t.Helper()
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM campaigns").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestClosingTheBrowserStopsTheAI(t *testing.T) {
	pool := testdb.Pool(t)
	ai := waitingAI{make(chan struct{}), make(chan struct{})}
	before := countCampaigns(t, pool)
	server := httptest.NewServer(New(fakeDB{}, nil,
		Campaigns{Drafter: campaign.NewDrafter(ai, campaign.SourceMock, store.New(pool))}, fstest.MapFS{}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/campaigns", strings.NewReader(`{"brief": "hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	wait := func(event chan struct{}, name string) {
		t.Helper()
		select {
		case <-event:
		case <-time.After(10 * time.Second): // Far below the AI's own time limit.
			t.Fatalf("waited too long until %s", name)
		}
	}
	wait(ai.called, "the AI was called")
	cancel()
	wait(ai.stopped, "the AI was stopped")
	wait(done, "the request ended")
	server.Close() // Waits for the handler.
	if after := countCampaigns(t, pool); after != before {
		t.Errorf("%d drafts were saved", after-before)
	}
}

// Goes through the whole backend, from the brief to the reopened draft.
func TestBriefToDraftWithRealDatabase(t *testing.T) {
	pool := testdb.Pool(t)
	if _, err := store.SeedUsers(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	db := store.New(pool)
	campaigns := Campaigns{Drafter: campaign.NewDrafter(llm.Mock{}, campaign.SourceMock, db), Store: db}
	create := func(brief string) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]string{"brief": brief})
		if err != nil {
			t.Fatal(err)
		}
		return sendTo(campaigns, "POST", "/api/campaigns", string(body))
	}
	open := func(id int64) (got openedCampaign) {
		t.Helper()
		rec := sendTo(campaigns, "GET", fmt.Sprintf("/api/campaigns/%d", id), "")
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
			t.Fatalf("got %d %s, %v", rec.Code, rec.Body, err)
		}
		return got
	}
	decode := func(rec *httptest.ResponseRecorder) (got campaignResponse) {
		t.Helper()
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	rec := create("Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.")
	created := decode(rec)
	if rec.Code != 201 || !reflect.DeepEqual(created.Channels, []campaign.Channel{campaign.ChannelEmail}) ||
		created.ChannelsFromBrief || len(created.Unsupported) > 0 {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	opened := open(created.ID)
	if !reflect.DeepEqual(opened.campaignResponse, created) {
		t.Errorf("opened %+v\ncreated %+v", opened.campaignResponse, created)
	}
	byHand, err := segment.Parse([]byte(`{"conditions": [
		{"field": "city", "op": "in", "value": ["İstanbul"]},
		{"field": "abandoned_cart", "op": "since", "value": {"days_ago": 30}}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	want, err := db.CountAudience(t.Context(), byHand, created.AsOf)
	if err != nil {
		t.Fatal(err)
	}
	if got := opened.Audience; got.MatchedUsers == 0 || got.TotalUsers != want.TotalUsers || got.MatchedUsers != want.MatchedUsers ||
		got.Recipients.SMS != want.SMS || got.Recipients.Email != want.Email {
		t.Errorf("audience = %+v, want %+v", got, want)
	}

	created = decode(create("İzmir'deki kadın kullanıcılara indirim gönder"))
	if len(created.Unsupported) != 1 || created.Unsupported[0].Text != "kadın" || created.Unsupported[0].Ignored {
		t.Fatalf("unsupported = %+v", created.Unsupported)
	}
	rec = sendTo(campaigns, "PUT", fmt.Sprintf("/api/campaigns/%d/unsupported/0", created.ID), `{"ignored": true}`)
	if rec.Code != 200 || !open(created.ID).Unsupported[0].Ignored {
		t.Errorf("the choice was not saved: %d %s", rec.Code, rec.Body)
	}

	before := countCampaigns(t, pool)
	if rec := create("Sadık müşterilere %10 indirim gönder"); rec.Code != 422 || !strings.Contains(rec.Body.String(), `"text":"Sadık"`) {
		t.Errorf("no usable rule: got %d %s", rec.Code, rec.Body)
	}
	if after := countCampaigns(t, pool); after != before {
		t.Errorf("a brief without a usable rule was saved")
	}
}
