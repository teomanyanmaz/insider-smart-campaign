package store

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/seed"
)

const lease = 30 * time.Second

// queue approves a campaign for this many people, with an SMS and an email each.
func queue(t *testing.T, people int) (*Store, *pgxpool.Pool) {
	t.Helper()
	db, pool := shoppers(t, make([]func(*seed.User), people)...)
	approve(t, db)
	return db, pool
}

func approve(t *testing.T, db *Store) {
	t.Helper()
	draft := readyFor(t, db, inVan)
	if _, _, err := db.Approve(t.Context(), draft.ID, seen(t, db, draft.ID)); err != nil {
		t.Fatal(err)
	}
}

func claim(t *testing.T, db *Store, channel campaign.Channel, limit int) []dispatch.Message {
	t.Helper()
	messages, err := db.Claim(t.Context(), channel, limit, lease)
	if err != nil {
		t.Fatal(err)
	}
	return messages
}

func change(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

type state struct {
	Status         dispatch.Status
	Attempts       int
	MaybeDelivered bool
	Leased         bool
	Finished       bool
	Attempted      bool // Both times of the attempts are there.
}

func stateOf(t *testing.T, pool *pgxpool.Pool, id string) (s state) {
	t.Helper()
	err := pool.QueryRow(t.Context(), `
SELECT status, attempts, maybe_delivered, lease IS NOT NULL, finished_at IS NOT NULL, num_nonnulls(first_attempt_at, last_attempt_at) = 2
FROM messages WHERE id = $1`, id).Scan(&s.Status, &s.Attempts, &s.MaybeDelivered, &s.Leased, &s.Finished, &s.Attempted)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestClaimTakesTheOldestOfOneChannel(t *testing.T) {
	db, pool := queue(t, 3)
	approve(t, db) // A second campaign for the same people.
	var want []string
	rows, err := pool.Query(t.Context(), "SELECT id::text FROM messages WHERE channel = 'sms' ORDER BY campaign_id, id")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		want = append(want, id)
	}

	var got []string
	for _, limit := range []int{2, 10, 10} {
		messages := claim(t, db, campaign.ChannelSMS, limit)
		if len(messages) > limit {
			t.Errorf("claimed %d of at most %d", len(messages), limit)
		}
		for _, m := range messages {
			got = append(got, m.ID)
			if m.Channel != campaign.ChannelSMS || m.Address == "" || m.Subject != "" || m.Body == "" || m.Lease == "" {
				t.Errorf("claimed %+v", m)
			}
		}
	}
	if len(want) != 6 || !slices.Equal(got, want) {
		t.Errorf("claimed %q, want %q", got, want)
	}
	if emails := claim(t, db, campaign.ChannelEmail, 10); len(emails) != 6 || emails[0].Subject == "" {
		t.Errorf("claimed %d emails", len(emails))
	}
}

func TestClaimOnlyWhatIsDue(t *testing.T) {
	db, pool := queue(t, 1)
	id := claim(t, db, campaign.ChannelSMS, 1)[0].ID
	tests := []struct {
		name, set string
		claimed   int
	}{
		{"leased", "lease_until = now() + interval '1 second'", 0},
		{"lease ran out", "lease_until = now() - interval '1 millisecond'", 1},
		{"free", "lease = NULL, lease_until = NULL", 1},
		{"later", "lease = NULL, lease_until = NULL, next_attempt_at = now() + interval '1 second'", 0},
		{"finished", "lease = NULL, lease_until = NULL, status = 'sent', finished_at = now(), next_attempt_at = now()", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			change(t, pool, "UPDATE messages SET "+test.set+" WHERE id = $1", id)
			if got := len(claim(t, db, campaign.ChannelSMS, 1)); got != test.claimed {
				t.Errorf("claimed %d, want %d", got, test.claimed)
			}
		})
	}
}

func TestWorkersNeverClaimTheSameMessage(t *testing.T) {
	db, _ := queue(t, 40)
	var (
		workers sync.WaitGroup
		mu      sync.Mutex
		times   = map[string]int{}
	)
	for range 8 {
		workers.Go(func() {
			for range 10 {
				messages, err := db.Claim(t.Context(), campaign.ChannelSMS, 3, lease)
				if err != nil {
					t.Error(err)
				}
				mu.Lock()
				for _, m := range messages {
					times[m.ID]++
				}
				mu.Unlock()
			}
		})
	}
	workers.Wait()
	if len(times) != 40 {
		t.Errorf("claimed %d of 40", len(times))
	}
	for id, count := range times {
		if count != 1 {
			t.Errorf("%s was claimed %d times", id, count)
		}
	}
}

func TestSlotsNeverOverlap(t *testing.T) {
	db, pool := queue(t, 1)
	const spacing = 10 * time.Millisecond
	nextSlot := func() (at time.Time) {
		if err := pool.QueryRow(t.Context(), "SELECT next_slot FROM channel_limits WHERE channel = 'sms'").Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	change(t, pool, "UPDATE channel_limits SET next_slot = now() + interval '1 minute'") // So far away that no slot is lost.
	begin := nextSlot()

	var (
		workers sync.WaitGroup
		mu      sync.Mutex
		waits   []time.Duration
	)
	for range 20 {
		workers.Go(func() {
			wait, err := db.ReserveSlots(t.Context(), campaign.ChannelSMS, 5, spacing)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			waits = append(waits, wait)
			mu.Unlock()
		})
	}
	workers.Wait()
	if got, want := nextSlot().Sub(begin), 100*spacing; got != want {
		t.Errorf("100 slots took %s, want %s", got, want)
	}
	for _, wait := range waits {
		if wait < 50*time.Second || wait > time.Minute+100*spacing {
			t.Errorf("wait = %s", wait)
		}
	}

	// Unused time doesn't add up to a burst.
	change(t, pool, "UPDATE channel_limits SET next_slot = now() - interval '1 hour'")
	for i := range 2 {
		wait, err := db.ReserveSlots(t.Context(), campaign.ChannelSMS, 100, spacing)
		if err != nil {
			t.Fatal(err)
		}
		// The clock goes on during the query, so the first wait can be a bit below 0.
		if least := time.Duration(i) * 500 * time.Millisecond; wait < least-100*time.Millisecond || wait > time.Duration(i)*time.Second {
			t.Errorf("reservation %d: wait = %s", i+1, wait)
		}
	}
}

func TestStart(t *testing.T) {
	const (
		noConsent  = "UPDATE users SET sms_consent = false"
		newNumber  = "UPDATE users SET phone = '+90500' || id"
		noNumber   = "UPDATE users SET phone = NULL"
		otherThing = "UPDATE users SET email_consent = false, email = NULL, first_name = 'Can'"
		uncertain  = "UPDATE messages SET maybe_delivered = true"
	)
	finished := func(status dispatch.Status, maybe bool) state {
		return state{Status: status, MaybeDelivered: maybe, Finished: true}
	}
	sending := state{Status: dispatch.StatusQueued, Attempts: 1, MaybeDelivered: true, Leased: true, Attempted: true}
	leased := state{Status: dispatch.StatusQueued, Leased: true}
	tests := []struct {
		name    string
		changes []string
		start   dispatch.Start
		want    state
	}{
		{"nothing changed", nil, dispatch.StartSend, sending},
		{"other channel and name changed", []string{otherThing}, dispatch.StartSend, sending},
		{"tried before", []string{uncertain}, dispatch.StartSend, sending},
		{"consent withdrawn", []string{noConsent}, dispatch.StartSkipped, finished("skipped_consent", false)},
		{"address changed", []string{newNumber}, dispatch.StartSkipped, finished("skipped_address", false)},
		{"address removed", []string{noNumber}, dispatch.StartSkipped, finished("skipped_address", false)},
		{"both", []string{noConsent, newNumber}, dispatch.StartSkipped, finished("skipped_consent", false)},
		{"consent withdrawn, may have arrived", []string{noConsent, uncertain}, dispatch.StartSkipped, finished("unknown", true)},
		{"address changed, may have arrived", []string{newNumber, uncertain}, dispatch.StartSkipped, finished("unknown", true)},
		{"address removed, may have arrived", []string{noNumber, uncertain}, dispatch.StartSkipped, finished("unknown", true)},
		{"lease almost over", []string{"UPDATE messages SET lease_until = now() + interval '9 seconds' WHERE lease IS NOT NULL"}, dispatch.StartLost, leased},
		{"lease of another worker", []string{"UPDATE messages SET lease = gen_random_uuid() WHERE lease IS NOT NULL", noConsent}, dispatch.StartLost, leased},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, pool := queue(t, 1)
			m := claim(t, db, campaign.ChannelSMS, 1)[0]
			for _, sql := range test.changes {
				change(t, pool, sql)
			}
			start, err := db.Start(t.Context(), m, 10*time.Second)
			if err != nil || start != test.start {
				t.Errorf("start = %d, %v, want %d", start, err, test.start)
			}
			if got := stateOf(t, pool, m.ID); got != test.want {
				t.Errorf("got  %+v\nwant %+v", got, test.want)
			}
		})
	}
}

func TestStartChecksTheEmailChannel(t *testing.T) {
	db, pool := queue(t, 2)
	emails := claim(t, db, campaign.ChannelEmail, 2)
	change(t, pool, "UPDATE users SET sms_consent = false, phone = NULL")
	change(t, pool, "UPDATE users SET email = 'new@example.com' WHERE id = $1", emails[1].UserID)
	for i, want := range []dispatch.Start{dispatch.StartSend, dispatch.StartSkipped} {
		if start, err := db.Start(t.Context(), emails[i], 10*time.Second); err != nil || start != want {
			t.Errorf("email %d: start = %d, %v, want %d", i+1, start, err, want)
		}
	}
}

func TestFinishAndRelease(t *testing.T) {
	db, pool := queue(t, 1)
	begin := func() dispatch.Message {
		t.Helper()
		change(t, pool, "UPDATE messages SET next_attempt_at = now()")
		m := claim(t, db, campaign.ChannelSMS, 1)[0]
		if start, err := db.Start(t.Context(), m, 0); err != nil || start != dispatch.StartSend {
			t.Fatalf("start = %d, %v", start, err)
		}
		return m
	}

	m := begin()
	if err := db.Release(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if got, want := stateOf(t, pool, m.ID), (state{Status: "queued"}); got != want {
		t.Errorf("released: got %+v, want %+v", got, want)
	}

	m = begin()
	if err := db.Finish(t.Context(), m, dispatch.Outcome{Status: "queued", MaybeDelivered: true, RetryIn: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if got, want := stateOf(t, pool, m.ID), (state{Status: "queued", Attempts: 1, MaybeDelivered: true, Attempted: true}); got != want {
		t.Errorf("try again: got %+v, want %+v", got, want)
	}
	if early := claim(t, db, campaign.ChannelSMS, 1); len(early) != 0 {
		t.Error("claimed before the retry is due")
	}

	// A released second attempt keeps what is known about the first.
	m = begin()
	if err := db.Release(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if got, want := stateOf(t, pool, m.ID), (state{Status: "queued", Attempts: 1, MaybeDelivered: true, Attempted: true}); got != want {
		t.Errorf("released again: got %+v, want %+v", got, want)
	}

	old := begin()
	change(t, pool, "UPDATE messages SET lease_until = now() WHERE lease IS NOT NULL")
	m = begin() // Another worker took over.
	if err := db.Finish(t.Context(), old, dispatch.Outcome{Status: "failed"}); err == nil {
		t.Error("the old worker saved a result")
	}
	if err := db.Release(t.Context(), old); err != nil {
		t.Error(err)
	}
	if got := stateOf(t, pool, m.ID); got.Status != "queued" || !got.Leased {
		t.Errorf("the old worker changed it to %+v", got)
	}
	if err := db.Finish(t.Context(), m, dispatch.Outcome{Status: "sent", MaybeDelivered: true}); err != nil {
		t.Fatal(err)
	}
	if got, want := stateOf(t, pool, m.ID), (state{Status: "sent", Attempts: 3, MaybeDelivered: true, Finished: true, Attempted: true}); got != want {
		t.Errorf("sent: got %+v, want %+v", got, want)
	}
}
