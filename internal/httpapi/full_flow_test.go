package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/llm"
	"insider-campaign/internal/mockprovider"
	"insider-campaign/internal/provider"
	"insider-campaign/internal/store"
	"insider-campaign/internal/testdb"
)

// The whole way of a campaign, from the example brief to the delivered emails.
func TestFromBriefToSent(t *testing.T) {
	pool := testdb.Pool(t)
	if _, err := store.SeedUsers(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	db := store.New(pool)
	limit, stop := context.WithTimeout(t.Context(), time.Minute) // Ends the stream when sending never does.
	defer stop()
	campaigns := Campaigns{
		Drafter: campaign.NewDrafter(llm.Mock{}, campaign.SourceMock, db),
		Writer:  campaign.NewWriter(llm.Mock{}, campaign.SourceMock, db),
		Store:   db,
		Live:    Live{Store: db, Stopping: limit.Done()},
	}
	call := func(method, target, body string, status int, answer any) string {
		t.Helper()
		rec := sendTo(campaigns, method, target, body)
		if rec.Code != status {
			t.Fatalf("%s %s = %d %s", method, target, rec.Code, rec.Body)
		}
		if answer != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), answer); err != nil {
				t.Fatal(err)
			}
		}
		return rec.Body.String()
	}

	var draft campaignResponse
	call("POST", "/api/campaigns", `{"brief": "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."}`, 201, &draft)
	target := fmt.Sprintf("/api/campaigns/%d", draft.ID)
	if written := call("POST", target+"/content", `{"channels": ["sms", "email"]}`, 200, nil); !strings.Contains(written, "event: done") {
		t.Fatalf("writing the texts: %s", written)
	}
	var opened openedCampaign
	call("GET", target, "", 200, &opened)
	call("GET", target+"/progress", "", 409, nil) // Nothing is sent before the approval.
	people := opened.Audience.Recipients.Email
	if opened.Review == nil || people == 0 || len(opened.Review.Blockers) > 0 {
		t.Fatalf("not ready to approve: %+v", opened)
	}
	approval := fmt.Sprintf(`{"version": %d, "fingerprint": %q}`, opened.Version, opened.Review.Fingerprint)
	call("POST", target+"/approval", approval, 200, nil)
	call("POST", target+"/approval", approval, 200, nil) // Twice, like a double click.

	service := httptest.NewServer(mockprovider.New(db, mockprovider.Delay{Min: 10 * time.Millisecond, Max: 50 * time.Millisecond}))
	defer service.Close()
	ctx, cancel := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel()
	for range 2 {
		workers.Go(func() { dispatch.New(db, provider.New(service.URL, 2*dispatch.Parallel)).Run(ctx) })
	}

	// The stream ends when everything is sent.
	events := strings.Split(strings.TrimSpace(call("GET", target+"/progress", "", 200, nil)), "\n\n")
	var last progressResponse
	if err := json.Unmarshal([]byte(strings.TrimPrefix(events[len(events)-1], "event: update\ndata: ")), &last); err != nil {
		t.Fatal(err)
	}
	if !last.Finished || last.Email.Sent != people || last.Email.TookMS == nil || last.SMS != (countsResponse{}) {
		t.Errorf("last event: %+v, want %d emails", last, people)
	}

	var delivered, wrong int
	err := pool.QueryRow(t.Context(), `
SELECT count(d.key), count(*) FILTER (WHERE d.key IS NULL OR m.channel <> 'email' OR m.status <> 'sent' OR u.city <> 'İstanbul' OR NOT u.email_consent)
FROM messages m JOIN users u ON u.id = m.user_id LEFT JOIN mock_provider.deliveries d ON d.key = m.id
WHERE m.campaign_id = $1`, draft.ID).Scan(&delivered, &wrong)
	if err != nil {
		t.Fatal(err)
	}
	if delivered != people || wrong != 0 {
		t.Errorf("%d delivered and %d wrong, want %d and 0", delivered, wrong, people)
	}

	var list campaignList
	call("GET", "/api/dashboard", "", 200, &list)
	if first := list.Campaigns[0]; first.ID != draft.ID || first.Progress == nil || !first.Progress.Finished {
		t.Errorf("first in the list: %+v", first)
	}
}
