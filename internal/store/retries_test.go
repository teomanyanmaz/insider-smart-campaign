package store

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/provider"
)

const minLease = 10 * time.Second

// pausable is queue for tests that pause a channel, which the other tests share.
func pausable(t *testing.T, people int) (*Store, *pgxpool.Pool) {
	t.Helper()
	db, pool := queue(t, people)
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "UPDATE channel_limits SET paused_until = NULL"); err != nil {
			t.Error(err)
		}
	})
	return db, pool
}

func pausedFor(t *testing.T, pool *pgxpool.Pool, channel string) (left time.Duration) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), "SELECT coalesce(paused_until - now(), interval '0') FROM channel_limits WHERE channel = $1", channel).Scan(&left); err != nil {
		t.Fatal(err)
	}
	return left
}

func about(got, want time.Duration) bool { return got <= want && got > want-10*time.Second }

func started(t *testing.T, db *Store, m dispatch.Message) {
	t.Helper()
	if start, err := db.Start(t.Context(), m, minLease); err != nil || start != dispatch.StartSend {
		t.Fatalf("start = %d, %v", start, err)
	}
}

func limited(wait time.Duration) dispatch.Outcome {
	return dispatch.Outcome{Status: dispatch.StatusQueued, RetryIn: wait, Limited: true, Result: "limited"}
}

func TestPauseStopsTheChannelForEveryWorker(t *testing.T) {
	db, pool := pausable(t, 4)
	mine, others := claim(t, db, campaign.ChannelSMS, 1)[0], claim(t, db, campaign.ChannelSMS, 1)[0]
	started(t, db, mine)
	if err := db.Finish(t.Context(), mine, limited(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if left := pausedFor(t, pool, "sms"); !about(left, 5*time.Minute) {
		t.Errorf("paused for %s", left)
	}

	// The other worker claimed its message before the pause.
	if start, err := db.Start(t.Context(), others, minLease); err != nil || start != dispatch.StartLost {
		t.Errorf("start = %d, %v", start, err)
	}
	if err := db.Release(t.Context(), others); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{mine.ID, others.ID} {
		if s := stateOf(t, pool, id); s.Status != dispatch.StatusQueued || s.Leased || s.Attempts != 0 || s.MaybeDelivered {
			t.Errorf("during the pause: %+v", s)
		}
	}
	if messages := claim(t, db, campaign.ChannelSMS, 10); len(messages) != 0 {
		t.Errorf("claimed %d during the pause", len(messages))
	}
	if messages := claim(t, db, campaign.ChannelEmail, 10); len(messages) != 4 {
		t.Errorf("claimed %d of 4 emails", len(messages))
	}

	change(t, pool, "UPDATE channel_limits SET paused_until = now() - interval '1 millisecond' WHERE channel = 'sms'")
	if messages := claim(t, db, campaign.ChannelSMS, 10); len(messages) != 3 {
		t.Errorf("claimed %d after the pause, want the 3 that wait for nothing else", len(messages))
	}
}

func TestPauseOnlyGetsLonger(t *testing.T) {
	db, pool := pausable(t, 3)
	messages := claim(t, db, campaign.ChannelSMS, 3)
	for _, m := range messages { // All of them leave before the first answer.
		started(t, db, m)
	}
	for i, step := range []struct{ asked, want time.Duration }{
		{time.Minute, time.Minute},
		{2 * time.Second, time.Minute},
		{5 * time.Minute, 5 * time.Minute},
	} {
		if err := db.Finish(t.Context(), messages[i], limited(step.asked)); err != nil {
			t.Fatal(err)
		}
		if left := pausedFor(t, pool, "sms"); !about(left, step.want) {
			t.Errorf("asked for %s: paused for %s, want %s", step.asked, left, step.want)
		}
	}
}

// Its message belongs to another worker by now, but the provider still wants a pause.
func TestPauseCountsWithoutTheLease(t *testing.T) {
	db, pool := pausable(t, 1)
	m := claim(t, db, campaign.ChannelSMS, 1)[0]
	started(t, db, m)
	change(t, pool, "UPDATE messages SET lease = gen_random_uuid() WHERE id = $1", m.ID)
	if err := db.Finish(t.Context(), m, limited(time.Minute)); err == nil {
		t.Error("saved a result without the lease")
	}
	if left := pausedFor(t, pool, "sms"); !about(left, time.Minute) {
		t.Errorf("paused for %s", left)
	}
	if s := stateOf(t, pool, m.ID); !s.Leased || s.Attempts != 1 {
		t.Errorf("the message changed: %+v", s)
	}
}

// Otherwise the 15 minutes would start again with every limited attempt.
func TestLimitedAttemptsKeepTheFirstTime(t *testing.T) {
	db, pool := pausable(t, 1)
	var first time.Time
	for i := range 7 { // More often than a message may be sent.
		change(t, pool, "UPDATE messages SET next_attempt_at = now()")
		change(t, pool, "UPDATE channel_limits SET paused_until = NULL")
		m := claim(t, db, campaign.ChannelSMS, 1)[0]
		if m.Attempts != 0 {
			t.Fatalf("%d attempts were counted", m.Attempts)
		}
		started(t, db, m)
		result := limited(time.Second)
		result.SentAfter = time.Minute // Large, so that adding it again would show.
		if err := db.Finish(t.Context(), m, result); err != nil {
			t.Fatal(err)
		}
		var now time.Time
		if err := pool.QueryRow(t.Context(), "SELECT first_attempt_at FROM messages WHERE id = $1", m.ID).Scan(&now); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = now
		} else if !now.Equal(first) {
			t.Fatalf("limited attempt %d moved the first time by %s", i+1, now.Sub(first))
		}
	}
}

func TestRetryLimits(t *testing.T) {
	const old = "UPDATE messages SET first_attempt_at = now() - interval '14 minutes', last_attempt_at = now() WHERE lease IS NOT NULL"
	again := func(wait time.Duration, maybe bool) dispatch.Outcome {
		return dispatch.Outcome{Status: dispatch.StatusQueued, RetryIn: wait, MaybeDelivered: maybe, Result: "server_error"}
	}
	tests := []struct {
		name    string
		outcome dispatch.Outcome
		want    dispatch.Status
	}{
		{"still in time", again(30*time.Second, false), dispatch.StatusQueued},
		{"too late", again(2*time.Minute, false), dispatch.StatusFailed},
		{"too late, may have arrived", again(2*time.Minute, true), dispatch.StatusUnknown},
		{"pause ends too late", limited(2 * time.Minute), dispatch.StatusFailed},
		{"sent", dispatch.Outcome{Status: dispatch.StatusSent, MaybeDelivered: true, Result: "accepted"}, dispatch.StatusSent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, pool := pausable(t, 1)
			m := claim(t, db, campaign.ChannelSMS, 1)[0]
			started(t, db, m)
			change(t, pool, old)
			if err := db.Finish(t.Context(), m, test.outcome); err != nil {
				t.Fatal(err)
			}
			if s := stateOf(t, pool, m.ID); s.Status != test.want || s.Finished != (test.want != dispatch.StatusQueued) || s.Leased {
				t.Errorf("got %+v, want %s", s, test.want)
			}
			if paused := pausedFor(t, pool, "sms") > 0; paused != test.outcome.Limited {
				t.Errorf("paused = %v", paused)
			}
		})
	}
}

// A crash or stopped workers use up the limits without any result.
func TestStartChecksTheRetryLimits(t *testing.T) {
	const (
		fiveTimes = "UPDATE messages SET attempts = 5, first_attempt_at = now(), last_attempt_at = now()"
		fourTimes = "UPDATE messages SET attempts = 4, first_attempt_at = now(), last_attempt_at = now()"
		longAgo   = "UPDATE messages SET attempts = 1, first_attempt_at = now() - interval '15 minutes', last_attempt_at = now()"
		justNow   = "UPDATE messages SET attempts = 1, first_attempt_at = now() - interval '14 minutes', last_attempt_at = now()"
		uncertain = "UPDATE messages SET maybe_delivered = true"
		noConsent = "UPDATE users SET sms_consent = false"
	)
	tests := []struct {
		name    string
		changes []string
		start   dispatch.Start
		want    dispatch.Status
	}{
		{"one attempt left", []string{fourTimes}, dispatch.StartSend, "queued"},
		{"still in time", []string{justNow}, dispatch.StartSend, "queued"},
		{"crashed on the last attempt", []string{fiveTimes, uncertain}, dispatch.StartSkipped, "unknown"},
		{"too late", []string{longAgo}, dispatch.StartSkipped, "failed"},
		{"too late, may have arrived", []string{longAgo, uncertain}, dispatch.StartSkipped, "unknown"},
		{"too late and consent withdrawn", []string{longAgo, noConsent}, dispatch.StartSkipped, "skipped_consent"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, pool := queue(t, 1)
			for _, sql := range test.changes {
				change(t, pool, sql)
			}
			m := claim(t, db, campaign.ChannelSMS, 1)[0]
			if start, err := db.Start(t.Context(), m, minLease); err != nil || start != test.start {
				t.Errorf("start = %d, %v, want %d", start, err, test.start)
			}
			if s := stateOf(t, pool, m.ID); s.Status != test.want {
				t.Errorf("got %+v, want %s", s, test.want)
			}
		})
	}
}

// The database has its own list of results. One that is missing there would make
// saving fail, and the message would be sent again.
func TestEveryResultCanBeSaved(t *testing.T) {
	db, pool := pausable(t, 1)
	for _, result := range []string{
		"accepted", string(provider.ReasonRefused), string(provider.ReasonLimited), string(provider.ReasonServerError),
		string(provider.ReasonTimeout), string(provider.ReasonDropped), string(provider.ReasonNoConnection), string(provider.ReasonUnexpected),
	} {
		change(t, pool, "UPDATE messages SET attempts = 0")
		m := claim(t, db, campaign.ChannelSMS, 1)[0]
		started(t, db, m)
		if err := db.Finish(t.Context(), m, dispatch.Outcome{Status: dispatch.StatusQueued, Result: result}); err != nil {
			t.Errorf("%s: %v", result, err)
		}
		var saved string
		if err := pool.QueryRow(t.Context(), "SELECT result FROM send_attempts WHERE message_id = $1 ORDER BY id DESC LIMIT 1", m.ID).Scan(&saved); err != nil {
			t.Fatal(err)
		}
		if saved != result {
			t.Errorf("saved %q, want %q", saved, result)
		}
	}
}

// A limited attempt isn't counted, but its request was sent, so its time belongs to
// how long the sending took.
func TestLimitedMessagesCountForTheTime(t *testing.T) {
	db, pool := pausable(t, 1)
	m := claim(t, db, campaign.ChannelSMS, 1)[0]
	started(t, db, m)
	if err := db.Finish(t.Context(), m, limited(0)); err != nil {
		t.Fatal(err)
	}
	change(t, pool, "UPDATE messages SET first_attempt_at = now() - interval '1 minute' WHERE id = $1", m.ID)
	change(t, pool, "UPDATE users SET sms_consent = false")
	m = claim(t, db, campaign.ChannelSMS, 1)[0]
	if start, err := db.Start(t.Context(), m, minLease); err != nil || start != dispatch.StartSkipped {
		t.Fatalf("start = %d, %v", start, err)
	}
	progress, err := db.Progress(t.Context(), newest(t, db).ID)
	if err != nil || progress.SMS.SkippedConsent != 1 || progress.SMS.Took < time.Minute {
		t.Errorf("got %+v, %v, want at least a minute", progress.SMS, err)
	}
}

func TestEveryRequestIsListed(t *testing.T) {
	db, pool := pausable(t, 1)
	id := ""
	for _, result := range []dispatch.Outcome{
		{Status: dispatch.StatusQueued, MaybeDelivered: true, Result: "timeout", SentAfter: time.Minute},
		limited(0),
		{Status: dispatch.StatusSent, MaybeDelivered: true, Result: "accepted"},
	} {
		m := claim(t, db, campaign.ChannelSMS, 1)[0]
		id = m.ID
		started(t, db, m)
		if err := db.Finish(t.Context(), m, result); err != nil {
			t.Fatal(err)
		}
	}
	var results string
	var later time.Duration
	if err := pool.QueryRow(t.Context(), `
SELECT string_agg(a.channel || ' ' || a.result, ', ' ORDER BY a.id), min(a.started_at) FILTER (WHERE a.result = 'timeout') - min(m.first_attempt_at)
FROM send_attempts a JOIN messages m ON m.id = a.message_id WHERE m.id = $1`, id).Scan(&results, &later); err != nil {
		t.Fatal(err)
	}
	if results != "sms timeout, sms limited, sms accepted" || later != 0 {
		t.Errorf("listed %q, the first one %s after the first attempt", results, later)
	}
}
