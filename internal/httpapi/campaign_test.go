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
	"insider-campaign/internal/content"
	"insider-campaign/internal/llm"
	"insider-campaign/internal/segment"
	"insider-campaign/internal/store"
	"insider-campaign/internal/testdb"
)

type fakeCampaigns struct {
	draft    campaign.Draft
	audience store.MeasuredAudience
	messages []store.SavedMessage
	more     bool
	err      error
	calls    []string
}

func (f *fakeCampaigns) Create(_ context.Context, brief string) (campaign.Draft, error) {
	f.calls = append(f.calls, "create "+brief)
	return f.draft, f.err
}

func (f *fakeCampaigns) OpenCampaign(_ context.Context, id int64) (campaign.Draft, store.MeasuredAudience, error) {
	f.calls = append(f.calls, fmt.Sprintf("open %d", id))
	return f.draft, f.audience, f.err
}

func (f *fakeCampaigns) SetIgnored(_ context.Context, id int64, index int32, ignored bool) (campaign.Draft, error) {
	f.calls = append(f.calls, fmt.Sprintf("set %d/%d %v", id, index, ignored))
	return f.draft, f.err
}

func (f *fakeCampaigns) Write(_ context.Context, id int64, channels []campaign.Channel, _ campaign.Progress) (campaign.Draft, error) {
	f.calls = append(f.calls, fmt.Sprintf("write %d %q", id, channels))
	return f.draft, f.err
}

func (f *fakeCampaigns) SaveTexts(_ context.Context, id int64, version int32, texts content.Texts) (campaign.Draft, error) {
	f.calls = append(f.calls, fmt.Sprintf("save %d v%d %q", id, version, texts))
	return f.draft, f.err
}

func (f *fakeCampaigns) SetChannels(_ context.Context, id int64, version int32, channels []campaign.Channel) (campaign.Draft, error) {
	f.calls = append(f.calls, fmt.Sprintf("channels %d v%d %q", id, version, channels))
	return f.draft, f.err
}

func (f *fakeCampaigns) SetRule(_ context.Context, id int64, version int32, rule segment.Rule) (campaign.Draft, error) {
	f.calls = append(f.calls, fmt.Sprintf("rule %d v%d %q", id, version, rule.Describe(f.draft.AsOf)))
	return f.draft, f.err
}

func (f *fakeCampaigns) PreviewRule(_ context.Context, id int64, rule segment.Rule) (store.Audience, error) {
	f.calls = append(f.calls, fmt.Sprintf("preview %d %q", id, rule.Describe(f.draft.AsOf)))
	audience := f.audience.Audience
	audience.AsOf = f.draft.AsOf
	return audience, f.err
}

func (f *fakeCampaigns) Approve(_ context.Context, id int64, a campaign.Approval) (campaign.Draft, store.MeasuredAudience, error) {
	confirmed := "nothing"
	if a.Confirmed != nil {
		confirmed = fmt.Sprint(*a.Confirmed)
	}
	f.calls = append(f.calls, fmt.Sprintf("approve %d v%d %s, typed %s", id, a.Version, a.Fingerprint, confirmed))
	return f.draft, f.audience, f.err
}

func (f *fakeCampaigns) Messages(_ context.Context, id int64, after string) ([]store.SavedMessage, bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("messages %d after %q", id, after))
	return f.messages, f.more, f.err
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
			ChannelsSource: campaign.ChannelsDefault,
			Source:         campaign.SourceMock,
		},
		ID: 7, Status: campaign.StatusDraft, Version: 2, CreatedAt: time.Date(2026, 11, 30, 21, 31, 0, 0, time.UTC), RuleEdited: true,
	}
	common := func(unsupported string) string {
		return `{"id":7,"brief":"kadın","as_of":"2026-11-30T21:30:00Z","description":["Ordered last month (1–30 November 2026)"],` +
			`"rule":{"conditions":[{"field":"purchased","op":"during","value":{"period":"last_month"}}]},"rule_edited":true,` +
			`"channels":["email"],"channels_source":"default","unsupported":[` + unsupported + `],` +
			`"ai_source":"mock","status":"draft","version":2,"created_at":"2026-11-30T21:31:00Z"`
	}
	fields := func(unsupported string) string {
		return common(unsupported) + `,"texts":{"sms":"","email":{"subject":"","body":""},"first_name_fallback":""},` +
			`"problems":[{"field":"body","message":"There is no email text yet.","warning":false}]`
	}
	item := `{"text":"kadın","reason":"unknown_field",` +
		`"explanation":"We have no data about this, so the audience can't be filtered by it.","ignored":true}`
	withoutItems := draft
	withoutItems.Unsupported = nil
	withTexts := draft
	withTexts.Texts = content.Texts{SMS: "s", Email: content.Email{Subject: "k", Body: "%5"}, Fallback: "f"}
	const texts = `"texts":{"sms":"s","email":{"subject":"k","body":"%5"},"first_name_fallback":"f"}`
	written := common(item) + `,` + texts + `,"problems":[{"field":"body","message":"5% is not in the brief. Check that it is right.","warning":true}]`
	withoutProblems := withTexts
	withoutProblems.Texts.Email.Body = "b"
	audience := store.MeasuredAudience{
		Audience:      store.Audience{TotalUsers: 50, MatchedUsers: 9, SMS: 4, Email: 5},
		SMSLength:     content.Length{Limit: 160, Recipients: 4, TooLong: 1, Longest: "l"},
		SubjectLength: content.Length{Limit: 80, Recipients: 5, TooLong: 2, Longest: "m"},
		SMSParts:      3,
	}

	tests := []struct {
		method, target, body string
		draft                campaign.Draft
		status               int
		want, call           string
	}{
		{"POST", "/api/campaigns", `{"brief": "kadın"}`, draft, 201, fields(item) + `}`, "create kadın"},
		{"POST", "/api/campaigns", `{"brief": "kadın"}`, withoutItems, 201, fields(``) + `}`, "create kadın"},
		{"GET", "/api/campaigns/7", ``, draft, 200,
			fields(item) + `,"audience":{"total_users":50,"matched_users":9,"recipients":{"sms":4,"email":5}},` +
				`"lengths":{"sms":{"limit":160,"recipients":4,"too_long":1,"longest":"l"},"sms_parts":3,` +
				`"subject":{"limit":80,"recipients":5,"too_long":2,"longest":"m"}}}`, "open 7"},
		{"PUT", "/api/campaigns/7/content", `{"version": 2, ` + texts + `}`, withTexts, 200, written + `}`, `save 7 v2 {"s" {"k" "%5"} "f"}`},
		{"PUT", "/api/campaigns/7/content", `{"version": 1, "texts": {"sms": "", "email": {"subject": "", "body": ""}, "first_name_fallback": ""}}`,
			withoutProblems, 200, common(item) + `,"texts":{"sms":"s","email":{"subject":"k","body":"b"},"first_name_fallback":"f"},"problems":[]}`,
			`save 7 v1 {"" {"" ""} ""}`},
		{"PUT", "/api/campaigns/7/channels", `{"version": 2, "channels": ["sms", "email"]}`, draft, 200, fields(item) + `}`,
			`channels 7 v2 ["sms" "email"]`},
		{"PUT", "/api/campaigns/7/rule", `{"version": 2, "rule": ` + istanbul + `}`, draft, 200, fields(item) + `}`,
			`rule 7 v2 ["Lives in İstanbul"]`},
		// The dates in the description are the draft's, not today's.
		{"POST", "/api/campaigns/7/audience", `{"conditions": [{"field": "purchased", "op": "during", "value": {"period": "this_month"}}]}`, draft, 200,
			`{"description":["Ordered this month (1 December 2026, so far)"],"as_of":"2026-11-30T21:30:00Z",` +
				`"total_users":50,"matched_users":9,"recipients":{"sms":4,"email":5}}`,
			`preview 7 ["Ordered this month (1 December 2026, so far)"]`},
		{"PUT", "/api/campaigns/7/unsupported/0", `{"ignored": true}`, draft, 200, fields(item) + `}`, "set 7/0 true"},
		{"PUT", "/api/campaigns/7/unsupported/3", `{"ignored": false}`, draft, 200, fields(item) + `}`, "set 7/3 false"},
	}
	for _, tt := range tests {
		fake := &fakeCampaigns{draft: tt.draft, audience: audience}
		rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, tt.method, tt.target, tt.body)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != tt.status || got != tt.want {
			t.Errorf("%s %s: got %d %s\nwant %d %s", tt.method, tt.target, rec.Code, got, tt.status, tt.want)
		}
		if !reflect.DeepEqual(fake.calls, []string{tt.call}) {
			t.Errorf("%s %s called %q, want %q", tt.method, tt.target, fake.calls, tt.call)
		}
	}
}

func TestTheResponseSaysWhichAIWasUsed(t *testing.T) {
	rejected := campaign.FallbackKeyRejected.Explain()
	for _, tt := range []struct {
		name     string
		read, by campaign.Author
		want     string
	}{
		{"Claude", campaign.Author{Source: campaign.SourceClaude}, campaign.Author{Source: campaign.SourceClaude},
			`"ai_source":"claude","texts_source":"claude","status"`},
		{"no text yet", campaign.Author{Source: campaign.SourceMock, Fallback: campaign.FallbackKeyRejected}, campaign.Author{},
			`"ai_source":"mock","ai_fallback":"` + rejected + `","status"`},
		{"the mock wrote", campaign.Author{Source: campaign.SourceClaude}, campaign.Author{Source: campaign.SourceMock, Fallback: campaign.FallbackKeyRejected},
			`"ai_source":"claude","texts_source":"mock","texts_fallback":"` + rejected + `","status"`},
	} {
		fake := &fakeCampaigns{draft: campaign.Draft{NewDraft: campaign.NewDraft{Source: tt.read.Source, Fallback: tt.read.Fallback}, TextsBy: tt.by}}
		rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, "GET", "/api/campaigns/7", "")
		if !strings.Contains(rec.Body.String(), tt.want) {
			t.Errorf("%s: got %s\nwant %s", tt.name, rec.Body, tt.want)
		}
	}
}

func TestTheReviewOfADraft(t *testing.T) {
	rule, err := segment.Parse([]byte(`{"conditions": [{"field": "all_users", "op": "is", "value": true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	draft := campaign.Draft{NewDraft: campaign.NewDraft{Brief: "a", Rule: rule, Channels: []campaign.Channel{campaign.ChannelSMS}}}
	for _, tt := range []struct {
		name           string
		review         campaign.Review
		want, problems string
	}{
		{"nothing to say", campaign.Review{Fingerprint: "f", SMS: 1},
			`{"fingerprint":"f","messages":{"sms":1,"email":0},"confirm":null,"blockers":[],"infos":[]}`, `[]`},
		{"broad", campaign.Review{
			SMS: 3, Email: 4, Broad: true, Blockers: []string{"b"}, Infos: []campaign.Info{{Message: "i"}, {Message: "j", CampaignID: 12}},
			Problems: []content.Problem{{Field: content.FieldSMS, Message: "p"}},
		}, `{"fingerprint":"","messages":{"sms":3,"email":4},"confirm":7,"blockers":["b"],` +
			`"infos":[{"message":"i","campaign_id":null},{"message":"j","campaign_id":12}]}`, `[{"field":"sms","message":"p","warning":false}]`},
		{"broad, but nobody can be reached", campaign.Review{Broad: true},
			`{"fingerprint":"","messages":{"sms":0,"email":0},"confirm":null,"blockers":[],"infos":[]}`, `[]`},
	} {
		fake := &fakeCampaigns{draft: draft, audience: store.MeasuredAudience{Review: &tt.review}}
		rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, "GET", "/api/campaigns/7", "")
		var got struct{ Review, Problems json.RawMessage }
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if string(got.Review) != tt.want || string(got.Problems) != tt.problems {
			t.Errorf("%s: got %s with problems %s\nwant %s with %s", tt.name, got.Review, got.Problems, tt.want, tt.problems)
		}
	}
}

func TestCampaignErrors(t *testing.T) {
	const create, open, item = "POST /api/campaigns", "GET /api/campaigns/7", "PUT /api/campaigns/7/unsupported/0"
	const texts, channels = "PUT /api/campaigns/7/content", "PUT /api/campaigns/7/channels"
	const write = "POST /api/campaigns/7/content"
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
		{"AI refused", create, aiFailed(campaign.ErrRefused), 502,
			`{"error":"the AI refused this brief, change it and try again","code":"refused"}`, ""},
		{"no audience for the mock AI", create, &campaign.NoAudienceError{Fallback: campaign.FallbackBusy}, 422,
			`"unsupported":[],"ai_fallback":"` + campaign.FallbackBusy.Explain() + `"}`, ""},
		{"not saved", create, secret, 500, `something went wrong`, ""},
		{"database too slow", create, context.DeadlineExceeded, 503, `try again`, ""},
		{"unknown campaign", open, fmt.Errorf("open: %w", campaign.ErrNotFound), 404, `not found`, ""},
		{"slow count", open, store.ErrTooSlow, 503, `try again`, ""},
		{"rule no longer valid", open, fmt.Errorf("%w: %w", campaign.ErrUnusable, secret), 500, `create a new one from the brief`, ""},
		{"unknown item", item, campaign.ErrNotFound, 404, `not found`, ""},
		{"choice not saved", item, secret, 500, `something went wrong`, ""},
		{"texts of an unknown campaign", texts, campaign.ErrNotFound, 404, `not found`, ""},
		{"texts of a changed campaign", texts, fmt.Errorf("%w: %w", secret, campaign.ErrChanged), 409, `"error":"the campaign was changed in the meantime"`, ""},
		{"a text too long", texts, fmt.Errorf("%w: %w", secret, content.ErrTextTooLong), 422, `"error":"a text is too long"`, ""},
		{"texts not saved", texts, secret, 500, `something went wrong`, ""},
		{"channels of a changed campaign", channels, campaign.ErrChanged, 409, `changed in the meantime`, ""},
		{"invalid channels", channels, campaign.ErrInvalidChannels, 422, `"error":"choose SMS, email or both"`, ""},
		{"writing for no channel", write, campaign.ErrInvalidChannels, 422, `choose SMS, email or both`, ""},
		{"writing for an unknown campaign", write, campaign.ErrNotFound, 404, `not found`, ""},
		{"already written", write, campaign.ErrWritten, 409, `"error":"this text is already written"`, ""},
		{"being written", write, campaign.ErrWriting, 409, `"error":"the texts of this campaign are being written"`, ""},
		{"too many texts", write, &campaign.LimitError{RetryAfter: 5 * time.Second}, 429, `try again`, "5"},
		{"writing without a database", write, secret, 500, `something went wrong`, ""},
	}
	for _, tt := range tests {
		fake := &fakeCampaigns{err: tt.err}
		method, target, _ := strings.Cut(tt.route, " ")
		body := map[string]string{create: `{"brief": "hi"}`, item: `{"ignored": true}`,
			texts:    `{"version": 1, "texts": {"sms": "", "email": {"subject": "", "body": ""}, "first_name_fallback": ""}}`,
			channels: `{"version": 1, "channels": ["sms"]}`, write: `{"channels": ["sms"]}`}[tt.route]
		rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, method, target, body)
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.want) || rec.Header().Get("Retry-After") != tt.retryAfter {
			t.Errorf("%s: got %d %s, Retry-After %q, want %d with %s, %q",
				tt.name, rec.Code, rec.Body, rec.Header().Get("Retry-After"), tt.status, tt.want, tt.retryAfter)
		}
		if strings.Contains(rec.Body.String(), "secret-host") {
			t.Errorf("%s: the response leaks internal details", tt.name)
		}
	}
}

// The page does something else for each of these, and the status is the same.
func TestConflictsHaveACode(t *testing.T) {
	routes := []struct{ method, target, body string }{
		{"PUT", "/api/campaigns/7/content", `{"version": 1, "texts": {"sms": "", "email": {"subject": "", "body": ""}, "first_name_fallback": ""}}`},
		{"PUT", "/api/campaigns/7/channels", `{"version": 1, "channels": ["sms"]}`},
		{"PUT", "/api/campaigns/7/unsupported/0", `{"ignored": true}`},
		{"PUT", "/api/campaigns/7/rule", `{"version": 1, "rule": ` + istanbul + `}`},
		{"POST", "/api/campaigns/7/audience", istanbul},
		{"POST", "/api/campaigns/7/content", `{"channels": ["sms"]}`},
	}
	for err, want := range map[error]string{
		campaign.ErrChanged:  `{"error":"the campaign was changed in the meantime","code":"changed"}`,
		campaign.ErrApproved: `{"error":"this campaign is already approved","code":"approved"}`,
		campaign.ErrWritten:  `{"error":"this text is already written","code":"written"}`,
		campaign.ErrWriting:  `{"error":"the texts of this campaign are being written","code":"writing"}`,
	} {
		for _, route := range routes {
			fake := &fakeCampaigns{err: fmt.Errorf("change campaign 7: %w", err)}
			rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, route.method, route.target, route.body)
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != 409 || got != want {
				t.Errorf("%s %s: got %d %s, want 409 %s", route.method, route.target, rec.Code, got, want)
			}
		}
	}
}

func TestInvalidCampaignRequestsStopEarly(t *testing.T) {
	const item, texts, channels = "/api/campaigns/7/unsupported/0", "/api/campaigns/7/content", "/api/campaigns/7/channels"
	const setRule, audience = "/api/campaigns/7/rule", "/api/campaigns/7/audience"
	const allTexts = `{"sms": "", "email": {"subject": "", "body": ""}, "first_name_fallback": ""}`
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

		{"texts without a version", "PUT", texts, `{"texts": ` + allTexts + `}`, 400},
		{"version 0", "PUT", texts, `{"version": 0, "texts": ` + allTexts + `}`, 400},
		{"version too big", "PUT", texts, `{"version": 4294967297, "texts": ` + allTexts + `}`, 400},
		{"no texts", "PUT", texts, `{"version": 1}`, 400},
		{"no SMS", "PUT", texts, `{"version": 1, "texts": {"email": {"subject": "", "body": ""}, "first_name_fallback": ""}}`, 400},
		{"null SMS", "PUT", texts, `{"version": 1, "texts": {"sms": null, "email": {"subject": "", "body": ""}, "first_name_fallback": ""}}`, 400},
		{"no email", "PUT", texts, `{"version": 1, "texts": {"sms": "", "first_name_fallback": ""}}`, 400},
		{"no subject", "PUT", texts, `{"version": 1, "texts": {"sms": "", "email": {"body": ""}, "first_name_fallback": ""}}`, 400},
		{"no body", "PUT", texts, `{"version": 1, "texts": {"sms": "", "email": {"subject": ""}, "first_name_fallback": ""}}`, 400},
		{"no replacement", "PUT", texts, `{"version": 1, "texts": {"sms": "", "email": {"subject": "", "body": ""}}}`, 400},
		{"status with the texts", "PUT", texts, `{"version": 1, "status": "approved", "texts": ` + allTexts + `}`, 400},
		{"texts of no campaign", "PUT", "/api/campaigns/new/content", `{"version": 1, "texts": ` + allTexts + `}`, 404},
		{"reading the texts alone", "GET", texts, ``, 405},

		{"writing without channels", "POST", texts, `{}`, 400},
		{"writing with null channels", "POST", texts, `{"channels": null}`, 400},
		{"writing with own instructions", "POST", texts, `{"channels": ["sms"], "brief": "other"}`, 400},
		{"writing for no campaign", "POST", "/api/campaigns/new/content", `{"channels": ["sms"]}`, 404},

		{"channels without a version", "PUT", channels, `{"channels": ["sms"]}`, 400},
		{"no channels", "PUT", channels, `{"version": 1}`, 400},
		{"null channels", "PUT", channels, `{"version": 1, "channels": null}`, 400},
		{"channel as text", "PUT", channels, `{"version": 1, "channels": "sms"}`, 400},
		{"channel source from the browser", "PUT", channels, `{"version": 1, "channels": ["sms"], "channels_source": "brief"}`, 400},
		{"channels of no campaign", "PUT", "/api/campaigns/new/channels", `{"version": 1, "channels": ["sms"]}`, 404},
		{"wrong method on channels", "POST", channels, `{"version": 1, "channels": ["sms"]}`, 405},

		{"rule without a version", "PUT", setRule, `{"rule": ` + istanbul + `}`, 400},
		{"no rule", "PUT", setRule, `{"version": 1}`, 400},
		{"null rule", "PUT", setRule, `{"version": 1, "rule": null}`, 422},
		{"rule as text", "PUT", setRule, `{"version": 1, "rule": "all"}`, 400},
		{"rule with SQL", "PUT", setRule, `{"version": 1, "rule": {"conditions": [], "sql": "1=1"}}`, 400},
		{"rule without conditions", "PUT", setRule, `{"version": 1, "rule": {"conditions": []}}`, 422},
		{"as_of with the rule", "PUT", setRule, `{"version": 1, "as_of": "2020-01-01T00:00:00Z", "rule": ` + istanbul + `}`, 400},
		{"rule_edited from the browser", "PUT", setRule, `{"version": 1, "rule_edited": false, "rule": ` + istanbul + `}`, 400},
		{"rule of no campaign", "PUT", "/api/campaigns/new/rule", `{"version": 1, "rule": ` + istanbul + `}`, 404},
		{"wrong method on the rule", "POST", setRule, `{"version": 1, "rule": ` + istanbul + `}`, 405},

		{"preview without conditions", "POST", audience, `{"conditions": []}`, 422},
		{"preview from another date", "POST", audience, `{"conditions": [], "as_of": "2020-01-01T00:00:00Z"}`, 400},
		{"preview too large", "POST", audience, strings.Repeat(" ", segment.MaxRuleBytes+1), 413},
		{"preview for no campaign", "POST", "/api/campaigns/new/audience", istanbul, 404},
		{"wrong method on the preview", "GET", audience, ``, 405},
	}
	for _, tt := range tests {
		fake := &fakeCampaigns{}
		rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, tt.method, tt.target, tt.body)
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), `"error"`) || len(fake.calls) > 0 {
			t.Errorf("%s: got %d %s after %q, want %d and no calls", tt.name, rec.Code, rec.Body, fake.calls, tt.status)
		}
	}
}

func TestRuleErrors(t *testing.T) {
	const consent = `{"conditions": [` +
		`{"field": "city", "op": "in", "value": ["İstanbul"]}, {"field": "sms_consent", "op": "is", "value": false}]}`
	invalid := `{"error":"the rule is not valid","problems":[{"condition":1,"message":"Unknown field \"sms_consent\"."}]}`
	// Something stored is broken, and not the rule in the request. The error is of
	// the same type as for an invalid rule, but this one isn't the marketer's mistake.
	_, stored := segment.Parse([]byte(consent))
	unusable := fmt.Errorf("read campaign 7: %w: %w", campaign.ErrUnusable, stored)
	for _, tt := range []struct {
		name, rule string
		err        error
		status     int
		want       string
	}{
		{"invalid condition", consent, nil, 422, invalid},
		{"the stored campaign is broken", istanbul, unusable, 500, `create a new one from the brief`},
		{"unknown campaign", istanbul, campaign.ErrNotFound, 404, `not found`},
		{"slow count", istanbul, store.ErrTooSlow, 503, `try again`},
		{"database error", istanbul, errors.New("secret-host refused"), 500, `something went wrong`},
	} {
		for _, route := range []struct{ method, target, body string }{
			{"PUT", "/api/campaigns/7/rule", `{"version": 1, "rule": ` + tt.rule + `}`},
			{"POST", "/api/campaigns/7/audience", tt.rule},
		} {
			fake := &fakeCampaigns{err: tt.err}
			rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, route.method, route.target, route.body)
			if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.want) || strings.Contains(rec.Body.String(), "secret-host") {
				t.Errorf("%s, %s: got %d %s, want %d with %s", tt.name, route.target, rec.Code, rec.Body, tt.status, tt.want)
			}
			if (len(fake.calls) > 0) != (tt.err != nil) {
				t.Errorf("%s, %s: called %q", tt.name, route.target, fake.calls)
			}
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
		created.ChannelsSource != campaign.ChannelsDefault || len(created.Unsupported) > 0 {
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

	// An SMS that is too long for everyone, saved and then opened again.
	long := strings.Repeat("a", 161)
	rec = sendTo(campaigns, "PUT", fmt.Sprintf("/api/campaigns/%d/channels", created.ID), `{"version": 1, "channels": ["sms"]}`)
	if got := decode(rec); rec.Code != 200 || got.ChannelsSource != campaign.ChannelsMarketer || got.Version != 2 ||
		len(got.Problems) != 1 || got.Problems[0].Field != content.FieldSMS {
		t.Errorf("channels: got %d %s", rec.Code, rec.Body)
	}
	save := func() *httptest.ResponseRecorder {
		return sendTo(campaigns, "PUT", fmt.Sprintf("/api/campaigns/%d/content", created.ID),
			`{"version": 2, "texts": {"sms": "`+long+`", "email": {"subject": "", "body": ""}, "first_name_fallback": ""}}`)
	}
	if rec = save(); rec.Code != 200 || len(decode(rec).Problems) != 0 {
		t.Errorf("texts: got %d %s", rec.Code, rec.Body)
	}
	opened = open(created.ID)
	if opened.Texts.SMS != long || opened.Lengths.SMS != (lengthResponse{160, want.SMS, want.SMS, long}) || opened.Lengths.SMSParts != 2 {
		t.Errorf("opened %+v with lengths %+v", opened.Texts, opened.Lengths)
	}
	rec = sendTo(campaigns, "PUT", fmt.Sprintf("/api/campaigns/%d/channels", created.ID), `{"version": 2, "channels": ["email"]}`)
	if rec.Code != 409 {
		t.Errorf("a stale tab: got %d %s", rec.Code, rec.Body)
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
