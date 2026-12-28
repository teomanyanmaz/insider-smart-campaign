package store

import (
	"slices"
	"testing"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/seed"
	"insider-campaign/internal/testdb"
)

func reviewOf(t *testing.T, db *Store, id int64) campaign.Review {
	t.Helper()
	_, audience := mustOpen(t, db, id)
	if audience.Review == nil {
		t.Fatal("a draft has no review")
	}
	return *audience.Review
}

func TestReadReach(t *testing.T) {
	db := New(addUsers(t, []seed.User{
		customer(3, func(u *seed.User) { u.SMSConsent = false }),
		customer(1, nil),
		customer(2, func(u *seed.User) { u.FirstName, u.Email = "", "" }),
		customer(4, func(u *seed.User) { u.City = "Bursa" }),
		customer(5, func(u *seed.User) { u.CreatedAt = asOf.Add(time.Second) }), // Not a user yet.
	}))
	for _, city := range []string{"Bursa", "Rize"} {
		reach, err := db.ReadReach(t.Context(), parse(t, rule("city", "not_in", `["`+city+`"]`)), asOf)
		if err != nil {
			t.Fatal(err)
		}
		want := []int64{1, 2, 3}
		if city == "Rize" {
			want = append(want, 4)
		}
		var ids []int64
		for _, p := range reach.People {
			ids = append(ids, p.UserID)
			// An address without consent must not leave the database.
			if (p.Phone == "") != (p.UserID == 3) || (p.Email == "") != (p.UserID == 2) || (p.FirstName == "") != (p.UserID == 2) {
				t.Errorf("not in %s: %+v", city, p)
			}
		}
		if !slices.Equal(ids, want) || reach.TotalUsers != 4 || time.Since(reach.CountedAt).Abs() > time.Minute {
			t.Errorf("not in %s: users %v of %d at %v, want %v of 4 now", city, ids, reach.TotalUsers, reach.CountedAt, want)
		}
	}

	nobody, err := db.ReadReach(t.Context(), parse(t, rule("city", "in", `["Rize"]`)), asOf)
	if err != nil || len(nobody.People) != 0 || nobody.TotalUsers != 4 || nobody.CountedAt.IsZero() {
		t.Errorf("nobody matches: got %+v, %v", nobody, err)
	}
}

// The counts can stay the same while other people get the campaign.
func TestTheReviewSeesWhoIsInTheAudience(t *testing.T) {
	member := func(id int64, change func(*seed.User)) seed.User {
		return customer(id, func(u *seed.User) {
			u.CreatedAt = draftDate.Add(-day)
			u.CartAdds = []time.Time{draftDate.Add(-day)}
			if change != nil {
				change(u)
			}
		})
	}
	pool := addUsers(t, []seed.User{
		member(1, nil), member(2, nil), member(3, nil),
		member(4, func(u *seed.User) { u.EmailConsent = false }),
	})
	db := New(pool)
	saved := save(t, db, newDraft(t, rule("abandoned_cart", "since", `{"days_ago": 30}`))) // Email only.

	last := reviewOf(t, db, saved.ID)
	for _, step := range []struct {
		name, sql string
		emails    int
		changes   bool
	}{
		{"nothing", "SELECT 1", 3, false},
		{"one leaves and one joins", "UPDATE users SET email_consent = NOT email_consent WHERE id IN (1, 4)", 3, true},
		{"another address", "UPDATE users SET email = 'new@example.com' WHERE id = 2", 3, true},
		{"another name", "UPDATE users SET first_name = 'Ece' WHERE id = 2", 3, true},
		{"SMS consent, which isn't selected", "UPDATE users SET sms_consent = false WHERE id = 2", 3, false},
		{"an order", "INSERT INTO orders (user_id, total_price, ordered_at) VALUES (2, 50, now())", 2, true},
	} {
		if _, err := pool.Exec(t.Context(), step.sql); err != nil {
			t.Fatal(err)
		}
		got := reviewOf(t, db, saved.ID)
		if got.Email != step.emails || got.SMS != 0 || (got.Fingerprint != last.Fingerprint) != step.changes {
			t.Errorf("%s: %d emails, %d SMS, changed %v", step.name, got.Email, got.SMS, got.Fingerprint != last.Fingerprint)
		}
		last = got
	}
}

func TestTheSameBriefApprovedRecently(t *testing.T) {
	pool := testdb.Pool(t)
	db := New(pool)
	unique := func(brief string) campaign.Draft {
		draft := newDraft(t, rule("all_users", "is", "true"))
		draft.Brief = brief
		return save(t, db, draft)
	}
	approve := func(id int64, ago string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), markApproved, id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), "UPDATE campaigns SET approved_at = now() - $2::text::interval WHERE id = $1", id, ago); err != nil {
			t.Fatal(err)
		}
	}
	draft := unique("same brief")
	check := func(when string, want int64) {
		t.Helper()
		var found int64
		for _, info := range reviewOf(t, db, draft.ID).Infos {
			found = max(found, info.CampaignID)
		}
		if found != want {
			t.Errorf("%s: mentions campaign %d, want %d", when, found, want)
		}
	}

	approve(unique("another brief").ID, "1 hour")
	check("another brief", 0)
	older, newer := unique("same brief"), unique("same brief")
	check("only drafts", 0)
	approve(older.ID, "7 days 1 minute")
	check("over 7 days ago", 0)
	approve(newer.ID, "6 days 23 hours 59 minutes")
	check("just under 7 days ago", newer.ID)
	if _, err := pool.Exec(t.Context(), "UPDATE campaigns SET approved_at = now() WHERE id = $1", older.ID); err != nil {
		t.Fatal(err)
	}
	check("the newest approval", older.ID)

	if _, audience := mustOpen(t, db, older.ID); audience.Review != nil {
		t.Errorf("an approved campaign has a review: %+v", audience.Review)
	}
}
