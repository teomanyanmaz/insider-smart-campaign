package store

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
)

// finish gives the messages of a channel these statuses, in their order. The rest
// stays queued.
func finish(t *testing.T, pool *pgxpool.Pool, campaignID int64, channel string, statuses ...string) {
	t.Helper()
	change(t, pool, `
UPDATE messages m SET status = s.status, attempts = 1, finished_at = '2026-12-29 10:00:00Z'::timestamptz + n * interval '1 second',
    first_attempt_at = '2026-12-29 09:59:59Z'::timestamptz + n * interval '1 second', last_attempt_at = '2026-12-29 10:00:00Z'
FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM messages WHERE campaign_id = $1 AND channel = $2) o
JOIN unnest($3::text[]) WITH ORDINALITY s(status, n) USING (n)
WHERE m.id = o.id`, campaignID, channel, statuses)
}

func newest(t *testing.T, db *Store) CampaignSummary {
	t.Helper()
	campaigns, _, err := db.Campaigns(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return campaigns[0]
}

func TestProgressCountsOneCampaign(t *testing.T) {
	db, pool := queue(t, 8)
	first := newest(t, db).ID
	approve(t, db) // Another campaign for the same people.
	finish(t, pool, first, "sms", "sent", "sent", "sent", "failed", "unknown", "skipped_consent", "skipped_address")
	finish(t, pool, first, "email", slices.Repeat([]string{"sent"}, 8)...)
	// A skipped message was never tried, so it doesn't make the sending longer.
	change(t, pool, "UPDATE messages SET attempts = 0, first_attempt_at = NULL, last_attempt_at = NULL WHERE status LIKE 'skipped%'")

	got, err := db.Progress(t.Context(), first)
	want := dispatch.Progress{
		SMS:   dispatch.Counts{Queued: 1, Sent: 3, Failed: 1, Unknown: 1, SkippedConsent: 1, SkippedAddress: 1, Took: 5 * time.Second},
		Email: dispatch.Counts{Sent: 8, Took: 8 * time.Second},
	}
	if err != nil || got != want {
		t.Errorf("got  %+v, %v\nwant %+v", got, err, want)
	}
	if got, err := db.Progress(t.Context(), newest(t, db).ID); err != nil || got != (dispatch.Progress{SMS: dispatch.Counts{Queued: 8}, Email: dispatch.Counts{Queued: 8}}) {
		t.Errorf("the other campaign: %+v, %v", got, err)
	}
}

func TestProgressNeedsAnApprovedCampaign(t *testing.T) {
	db, _ := shoppers(t, nil)
	draft := readyFor(t, db, inVan)
	if _, err := db.Progress(t.Context(), draft.ID); !errors.Is(err, campaign.ErrNotApproved) {
		t.Errorf("draft: %v", err)
	}
	if _, err := db.Progress(t.Context(), draft.ID+1000); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("unknown campaign: %v", err)
	}
}

func TestCampaignList(t *testing.T) {
	db, pool := queue(t, 2)
	change(t, pool, "TRUNCATE campaigns CASCADE") // Other tests leave theirs.
	if campaigns, more, err := db.Campaigns(t.Context(), 0); err != nil || more || len(campaigns) != 0 {
		t.Errorf("empty: %+v, %v, %v", campaigns, more, err)
	}

	approve(t, db)
	var ids []int64
	for range campaignsPerPage {
		ids = append(ids, readyFor(t, db, inVan).ID)
	}
	// A rule that is no longer valid must not hide the whole list.
	change(t, pool, "UPDATE campaigns SET rule = '{}' WHERE id = $1", ids[3])

	page, more, err := db.Campaigns(t.Context(), 0)
	if err != nil || !more || len(page) != campaignsPerPage {
		t.Fatalf("got %d, %v, %v", len(page), more, err)
	}
	slices.Reverse(ids)
	for i, c := range page {
		if c.ID != ids[i] || c.ApprovedAt != nil || c.Progress != nil || c.Brief == "" || len(c.Channels) != 2 || c.CreatedAt.IsZero() {
			t.Errorf("campaign %d: %+v", i, c)
		}
	}
	if far, _, err := db.Campaigns(t.Context(), math.MaxInt64); err != nil || len(far) != campaignsPerPage {
		t.Errorf("before the highest number: got %d, %v", len(far), err)
	}
	page, more, err = db.Campaigns(t.Context(), page[len(page)-1].ID)
	if err != nil || more || len(page) != 1 {
		t.Fatalf("second page: got %d, %v, %v", len(page), more, err)
	}
	want := dispatch.Progress{SMS: dispatch.Counts{Queued: 2}, Email: dispatch.Counts{Queued: 2}}
	if c := page[0]; c.ApprovedAt == nil || c.Progress == nil || *c.Progress != want {
		t.Errorf("approved campaign: %+v", c)
	}
}

func TestOverview(t *testing.T) {
	db, pool := queue(t, 6)
	first := newest(t, db)
	overview := func() dispatch.Overview {
		t.Helper()
		o, err := db.Overview(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	sending := func(o dispatch.Overview) (ids []int64) {
		for _, c := range o.Sending {
			ids = append(ids, c.CampaignID)
		}
		return ids
	}
	if o := overview(); o.PerSecond["sms"] != 0 || o.PerSecond["email"] != 0 || !o.LastApprovedAt.Equal(*first.ApprovedAt) {
		t.Errorf("before sending: %+v", o)
	}
	approve(t, db)
	second := newest(t, db)
	if o := overview(); !slices.Equal(sending(o), []int64{second.ID, first.ID}) || !o.LastApprovedAt.Equal(*second.ApprovedAt) ||
		o.Sending[1].SMS.Queued != 6 {
		t.Errorf("two campaigns: %+v", o)
	}

	finish(t, pool, first.ID, "sms", "sent", "sent", "sent", "sent", "sent", "failed")
	finish(t, pool, second.ID, "sms", "sent", "sent")
	if o := overview(); !slices.Equal(sending(o), []int64{second.ID, first.ID}) {
		t.Errorf("emails are still queued: %+v", o)
	}
	finish(t, pool, first.ID, "email", slices.Repeat([]string{"sent"}, 6)...)
	// All campaigns count, but only what was sent in the second before the last one.
	// They count for almost another second, so a slow computer doesn't matter.
	change(t, pool, `UPDATE messages m SET last_attempt_at = now() + CASE
    WHEN m.channel = 'sms' OR n = 1 THEN interval '-1.05 seconds'
    WHEN n = 2 THEN interval '1 minute'
    ELSE interval '-1 hour' END
FROM (SELECT id, row_number() OVER (PARTITION BY campaign_id, channel ORDER BY id) AS n FROM messages) o
WHERE m.id = o.id AND m.attempts > 0`)
	o := overview()
	if o.PerSecond["sms"] != 7 || o.PerSecond["email"] != 1 {
		t.Errorf("per second: %v", o.PerSecond)
	}
	if !slices.Equal(sending(o), []int64{second.ID}) {
		t.Errorf("sending: %v, want only %d", sending(o), second.ID)
	}
}

func TestFinishSavesWhenTheRequestStarted(t *testing.T) {
	db, pool := queue(t, 1)
	times := func() (first, last time.Time) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), "SELECT first_attempt_at, last_attempt_at FROM messages WHERE channel = 'sms'").Scan(&first, &last); err != nil {
			t.Fatal(err)
		}
		return first, last
	}
	attempt := func(outcome dispatch.Outcome) (firstLater, lastLater time.Duration) {
		t.Helper()
		m := claim(t, db, campaign.ChannelSMS, 1)[0]
		if start, err := db.Start(t.Context(), m, 0); err != nil || start != dispatch.StartSend {
			t.Fatalf("start = %d, %v", start, err)
		}
		first, last := times()
		if err := db.Finish(t.Context(), m, outcome); err != nil {
			t.Fatal(err)
		}
		newFirst, newLast := times()
		return newFirst.Sub(first), newLast.Sub(last)
	}

	if first, last := attempt(dispatch.Outcome{Status: dispatch.StatusQueued, SentAfter: 200 * time.Millisecond}); first != 200*time.Millisecond || last != first {
		t.Errorf("first attempt: %s and %s later", first, last)
	}
	// The first attempt is over, so only the last one moves.
	if first, last := attempt(dispatch.Outcome{Status: dispatch.StatusSent, SentAfter: 50 * time.Millisecond}); first != 0 || last != 50*time.Millisecond {
		t.Errorf("second attempt: %s and %s later", first, last)
	}
}
