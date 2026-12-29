package httpapi

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/segment"
	"insider-campaign/internal/store"
)

const approvalPath, messagesPath = "/api/campaigns/7/approval", "/api/campaigns/7/messages"

func TestApprove(t *testing.T) {
	rule, err := segment.Parse([]byte(`{"conditions": [{"field": "all_users", "op": "is", "value": true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	draft := campaign.Draft{NewDraft: campaign.NewDraft{Rule: rule}, ID: 7, Status: campaign.StatusApproved, Version: 3}
	audience := store.MeasuredAudience{Audience: store.Audience{TotalUsers: 9, MatchedUsers: 5, SMS: 1, Email: 4}}
	for body, call := range map[string]string{
		`{"version": 2, "fingerprint": "f"}`:                    "approve 7 v2 f, typed nothing",
		`{"version": 2, "fingerprint": "f", "confirmed": null}`: "approve 7 v2 f, typed nothing",
		`{"version": 2, "fingerprint": "f", "confirmed": 5}`:    "approve 7 v2 f, typed 5",
	} {
		fake := &fakeCampaigns{draft: draft, audience: audience}
		campaigns := Campaigns{Drafter: fake, Writer: fake, Store: fake}
		rec := sendTo(campaigns, "POST", approvalPath, body)
		if rec.Code != 200 || !slices.Equal(fake.calls, []string{call}) {
			t.Errorf("%s: got %d after %q, want 200 after %q", body, rec.Code, fake.calls, call)
		}
		// The page can show it right away, so it is the same as opening the campaign.
		if opened := sendTo(campaigns, "GET", "/api/campaigns/7", ""); rec.Body.String() != opened.Body.String() ||
			!strings.Contains(rec.Body.String(), `"status":"approved"`) || strings.Contains(rec.Body.String(), `"review"`) {
			t.Errorf("approving gives %s\nbut opening gives %s", rec.Body, opened.Body)
		}
	}
}

func TestOnlyAnApprovedCampaignHasAnApprovalTime(t *testing.T) {
	rule, err := segment.Parse([]byte(`{"conditions": [{"field": "all_users", "op": "is", "value": true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeCampaigns{draft: campaign.Draft{NewDraft: campaign.NewDraft{Rule: rule}}}
	if rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, "GET", "/api/campaigns/7", ""); strings.Contains(rec.Body.String(), "approved_at") {
		t.Errorf("a draft has an approval time: %s", rec.Body)
	}
	fake.audience.ApprovedAt = time.Date(2026, 12, 28, 13, 55, 0, 0, time.UTC)
	if rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, "GET", "/api/campaigns/7", ""); !strings.Contains(rec.Body.String(), `"approved_at":"2026-12-28T13:55:00Z"`) {
		t.Errorf("no approval time in %s", rec.Body)
	}
}

func TestRefusedApprovals(t *testing.T) {
	for _, tt := range []struct {
		err    error
		status int
		want   string
	}{
		{campaign.ErrChanged, 409, `{"error":"the campaign was changed in the meantime","code":"changed"}`},
		{campaign.ErrReviewChanged, 409,
			`{"error":"the audience or a warning changed in the meantime, check the campaign again","code":"review_changed"}`},
		{campaign.ErrApproved, 409, `{"error":"this campaign is already approved","code":"approved"}`},
		{campaign.ErrNotConfirmed, 422,
			`{"error":"this reaches more than half of all users, type the number of messages to approve it","code":"confirm"}`},
		{&campaign.BlockedError{Blockers: []string{"a", "b"}}, 422,
			`{"error":"this campaign can't be approved yet","code":"blocked","blockers":["a","b"]}`},
		{campaign.ErrNotFound, 404, `{"error":"campaign or item not found"}`},
		{store.ErrTooSlow, 503, `{"error":"the database took too long, try again"}`},
		{errors.New("secret-host refused"), 500, `{"error":"something went wrong, try again"}`},
	} {
		fake := &fakeCampaigns{err: fmt.Errorf("approve campaign 7: %w", tt.err)}
		rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, "POST", approvalPath, `{"version": 1, "fingerprint": "f"}`)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != tt.status || got != tt.want {
			t.Errorf("%v: got %d %s\nwant %d %s", tt.err, rec.Code, got, tt.status, tt.want)
		}
	}
}

func TestMessageList(t *testing.T) {
	const first, last = "0198c0de-0000-7000-8000-000000000001", "0198c0de-0000-7000-8000-000000000002"
	messages := []store.SavedMessage{
		{ID: first, Message: campaign.Message{UserID: 5, Channel: campaign.ChannelSMS, Address: "+905001234567", Body: "<b>Merhaba</b>"}, Status: "queued"},
		{ID: last, Message: campaign.Message{UserID: 5, Channel: campaign.ChannelEmail, Address: "ada@example.com", Subject: "s", Body: "b"}, Status: "queued"},
	}
	want := `{"messages":[{"id":"` + first + `","channel":"sms","address":"••• 4567","subject":"","body":"\u003cb\u003eMerhaba\u003c/b\u003e","status":"queued"},` +
		`{"id":"` + last + `","channel":"email","address":"a•••@example.com","subject":"s","body":"b","status":"queued"}],"next":`
	for _, tt := range []struct {
		query, call string
		fake        fakeCampaigns
		want        string
	}{
		{"", `messages 7 after ""`, fakeCampaigns{messages: messages, more: true}, want + `"` + last + `"}`},
		{"?after=" + strings.ToUpper(first), `messages 7 after "` + first + `"`, fakeCampaigns{messages: messages}, want + `null}`},
		{"", `messages 7 after ""`, fakeCampaigns{}, `{"messages":[],"next":null}`},
	} {
		rec := sendTo(Campaigns{Drafter: &tt.fake, Writer: &tt.fake, Store: &tt.fake}, "GET", messagesPath+tt.query, "")
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != tt.want || !slices.Equal(tt.fake.calls, []string{tt.call}) {
			t.Errorf("%q: got %d %s after %q\nwant %s after %q", tt.query, rec.Code, got, tt.fake.calls, tt.want, tt.call)
		}
	}
}

func TestInvalidApprovalRequestsStopEarly(t *testing.T) {
	for _, tt := range []struct {
		name, method, target, body string
		status                     int
	}{
		{"no version", "POST", approvalPath, `{"fingerprint": "f"}`, 400},
		{"version 0", "POST", approvalPath, `{"version": 0, "fingerprint": "f"}`, 400},
		{"no fingerprint", "POST", approvalPath, `{"version": 1}`, 400},
		{"empty fingerprint", "POST", approvalPath, `{"version": 1, "fingerprint": ""}`, 400},
		{"number as text", "POST", approvalPath, `{"version": 1, "fingerprint": "f", "confirmed": "5"}`, 400},
		{"half a message", "POST", approvalPath, `{"version": 1, "fingerprint": "f", "confirmed": 5.5}`, 400},
		{"broad from the browser", "POST", approvalPath, `{"version": 1, "fingerprint": "f", "broad": false}`, 400},
		{"no body", "POST", approvalPath, ``, 400},
		{"no campaign", "POST", "/api/campaigns/new/approval", `{"version": 1, "fingerprint": "f"}`, 404},
		{"wrong method", "GET", approvalPath, ``, 405},
		{"an unknown place in the list", "GET", messagesPath + "?after=1", ``, 400},
		{"SQL as a place in the list", "GET", messagesPath + "?after='%20OR%201=1", ``, 400},
		{"messages of no campaign", "GET", "/api/campaigns/new/messages", ``, 404},
		{"adding a message", "POST", messagesPath, `{}`, 405},
	} {
		fake := &fakeCampaigns{}
		rec := sendTo(Campaigns{Drafter: fake, Writer: fake, Store: fake}, tt.method, tt.target, tt.body)
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), `"error"`) || len(fake.calls) > 0 {
			t.Errorf("%s: got %d %s after %q, want %d and no calls", tt.name, rec.Code, rec.Body, fake.calls, tt.status)
		}
	}
}
