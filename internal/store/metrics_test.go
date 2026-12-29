package store

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
)

func TestMetrics(t *testing.T) {
	db, pool := pausable(t, 8)
	first := newest(t, db).ID
	approve(t, db) // The metrics are for all campaigns together.
	change(t, pool, "DELETE FROM messages WHERE campaign_id NOT IN ($1, $2)", first, newest(t, db).ID)
	change(t, pool, "TRUNCATE send_attempts")
	finish(t, pool, first, "sms", "sent", "sent", "failed", "unknown", "skipped_consent")
	// The other three were tried before. One is being sent, the worker of the second one
	// crashed, and the last one waits.
	change(t, pool, `
UPDATE messages m SET first_attempt_at = now(), lease = CASE WHEN n < 3 THEN gen_random_uuid() END,
    lease_until = CASE n WHEN 1 THEN now() + interval '1 minute' WHEN 2 THEN now() - interval '1 minute' END
FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM messages WHERE campaign_id = $1 AND channel = 'sms' AND status = 'queued') o
WHERE m.id = o.id`, first)
	change(t, pool, `
INSERT INTO send_attempts (message_id, channel, started_at, result)
SELECT gen_random_uuid(), channel, now(), result
FROM (VALUES ('sms', 'accepted'), ('sms', 'accepted'), ('sms', 'dropped'), ('email', 'limited')) a(channel, result)`)
	change(t, pool, "UPDATE channel_limits SET paused_until = now() + CASE channel WHEN 'email' THEN interval '1 minute' ELSE interval '-1 minute' END")

	metrics, err := db.Metrics(t.Context())
	if err != nil || len(metrics) != 2 {
		t.Fatalf("got %+v, %v", metrics, err)
	}
	sms, email := metrics[0], metrics[1]
	if sms.Channel != campaign.ChannelSMS || email.Channel != campaign.ChannelEmail {
		t.Errorf("channels %s and %s", sms.Channel, email.Channel)
	}
	for status, want := range map[dispatch.Status]int{"queued": 11, "sent": 2, "failed": 1, "unknown": 1, "skipped_consent": 1, "skipped_address": 0} {
		if got, listed := sms.Messages[status]; got != want || !listed {
			t.Errorf("%d SMS are %s, want %d", got, status, want)
		}
	}
	if email.Messages["queued"] != 16 {
		t.Errorf("%d emails are queued, want 16", email.Messages["queued"])
	}
	if sms.Retrying != 2 || email.Retrying != 0 {
		t.Errorf("%d SMS and %d emails wait for a retry, want 2 and 0", sms.Retrying, email.Retrying)
	}
	if sms.Requests["accepted"] != 2 || sms.Requests["dropped"] != 1 || sms.Requests["limited"] != 0 || email.Requests["limited"] != 1 {
		t.Errorf("requests: %v and %v", sms.Requests, email.Requests)
	}
	if sms.Paused != 0 || !about(email.Paused, time.Minute) {
		t.Errorf("paused for %s and %s", sms.Paused, email.Paused)
	}
}

// The database has its own lists. One that the metrics don't name would only appear
// after it happened once.
func TestMetricsNameEverything(t *testing.T) {
	_, pool := queue(t, 1)
	allowed := func(constraint string) (names []string) {
		t.Helper()
		rows, err := pool.Query(t.Context(), `
SELECT m[1] FROM pg_constraint, regexp_matches(pg_get_constraintdef(oid), '''(\w+)''', 'g') m WHERE conname = $1 ORDER BY 1`, constraint)
		if err != nil {
			t.Fatal(err)
		}
		if names, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || len(names) == 0 {
			t.Fatalf("%s: got %q, %v", constraint, names, err)
		}
		return names
	}
	metrics := dispatch.NewMetrics(campaign.ChannelSMS)
	var statuses []string
	for status := range metrics.Messages {
		statuses = append(statuses, string(status))
	}
	slices.Sort(statuses)
	if want := allowed("messages_status"); !slices.Equal(statuses, want) {
		t.Errorf("statuses %q, want %q", statuses, want)
	}
	if got, want := slices.Sorted(maps.Keys(metrics.Requests)), allowed("send_attempts_result_check"); !slices.Equal(got, want) {
		t.Errorf("results %q, want %q", got, want)
	}
}
