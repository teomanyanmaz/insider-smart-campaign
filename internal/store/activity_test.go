package store

import (
	"testing"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
)

func TestOverviewCountsRequestsPerSecond(t *testing.T) {
	db, pool := queue(t, 1)
	change(t, pool, "TRUNCATE send_attempts")
	// Half seconds are far from the change to the next one.
	change(t, pool, `
INSERT INTO send_attempts (message_id, channel, started_at, result)
SELECT gen_random_uuid(), channel, date_trunc('second', now()) - ago * interval '1 second' + interval '500 milliseconds', result
FROM (VALUES ('sms', 1, 'accepted'),
    ('sms', 10, 'accepted'), ('sms', 10, 'accepted'), ('sms', 10, 'limited'), ('sms', 10, 'dropped'),
    ('email', 10, 'accepted'), ('email', 40, 'server_error'), ('email', 90, 'accepted')) a(channel, ago, result)`)
	overview, err := db.Overview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for channel, want := range map[campaign.Channel][]dispatch.Second{
		campaign.ChannelSMS: {{Requests: 4, Failed: 2}}, campaign.ChannelEmail: {{Requests: 1, Failed: 1}, {Requests: 1}},
	} {
		var got []dispatch.Second
		for i, second := range overview.Channels[channel].Seconds {
			if second == (dispatch.Second{}) {
				continue
			}
			got = append(got, second)
			// The clock can move on while the test runs, which moves everything to the left.
			if ago := dispatch.GraphSeconds + 1 - i; second.Requests == 4 && (ago < 10 || ago > 13) {
				t.Errorf("4 requests from 10 seconds ago are shown %d seconds ago", ago)
			}
		}
		// The newest second is not complete, unless the clock moved on.
		if len(got) == len(want)+1 && got[len(got)-1] == (dispatch.Second{Requests: 1}) && channel == campaign.ChannelSMS {
			got = got[:len(want)]
		}
		if len(got) != len(want) || got[0] != want[0] || got[len(got)-1] != want[len(want)-1] {
			t.Errorf("%s: got %+v, want %+v", channel, got, want)
		}
	}
	if got := overview.Channels[campaign.ChannelSMS].Requests["accepted"]; got != 3 {
		t.Errorf("%d accepted SMS in total, want 3", got)
	}
}

// The clock moves on during the test above, so it can't check the exact place.
func TestPlaceInGraph(t *testing.T) {
	for ago, want := range map[int]int{2: 59, 3: 58, 61: 0} {
		if got := placeInGraph(ago); got != want {
			t.Errorf("%d seconds ago is at %d, want %d", ago, got, want)
		}
	}
}

func TestOverviewListsTheLastFailures(t *testing.T) {
	db, pool := queue(t, 2)
	change(t, pool, "TRUNCATE send_attempts")
	id := newest(t, db).ID
	finish(t, pool, id, "sms", "failed")
	change(t, pool, `
INSERT INTO send_attempts (message_id, channel, started_at, result)
SELECT m.id, m.channel, now() - ago * interval '1 minute', result
FROM (VALUES (1, 'sms', 1, 'refused'), (2, 'sms', 3, 'timeout'), (1, 'email', 2, 'accepted'), (1, 'email', 0, 'limited')) a(n, channel, ago, result)
JOIN (SELECT *, row_number() OVER (PARTITION BY channel ORDER BY id) AS n FROM messages WHERE campaign_id = $1) m USING (n, channel)`, id)
	overview, err := db.Overview(t.Context())
	if err != nil || len(overview.Failures) != 2 {
		t.Fatalf("got %+v, %v, want 2", overview.Failures, err)
	}
	want := []dispatch.Failure{
		{CampaignID: id, Channel: campaign.ChannelSMS, Address: "+905000000001", Reason: "refused", Status: dispatch.StatusFailed},
		{CampaignID: id, Channel: campaign.ChannelSMS, Address: "+905000000002", Reason: "timeout", Status: dispatch.StatusQueued},
	}
	for i, got := range overview.Failures {
		if got.ID == 0 || time.Since(got.At) > 5*time.Minute {
			t.Errorf("failure %+v", got)
		}
		got.ID, got.At = 0, time.Time{}
		if got != want[i] {
			t.Errorf("got  %+v\nwant %+v", got, want[i])
		}
	}

	change(t, pool, "INSERT INTO send_attempts (message_id, channel, started_at, result) SELECT id, channel, now(), 'dropped' FROM messages, generate_series(1, 20) WHERE campaign_id = $1", id)
	if overview, err = db.Overview(t.Context()); err != nil || len(overview.Failures) != recentFailures || overview.Failures[0].Reason != "dropped" {
		t.Errorf("got %d failures, %v", len(overview.Failures), err)
	}
}
