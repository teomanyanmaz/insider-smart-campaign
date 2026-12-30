package store

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/seed"
)

// shoppers adds the first users to Van, and as many to another city so that a
// rule about Van isn't broad. They all existed before the draft.
func shoppers(t *testing.T, inVan ...func(*seed.User)) (*Store, *pgxpool.Pool) {
	t.Helper()
	var users []seed.User
	for i := range 2 * len(inVan) {
		users = append(users, customer(int64(i+1), func(u *seed.User) {
			u.CreatedAt = draftDate.Add(-day)
			if i >= len(inVan) {
				u.City = "Ankara"
			} else if inVan[i] != nil {
				inVan[i](u)
			}
		}))
	}
	pool := addUsers(t, users)
	return New(pool), pool
}

// readyFor saves a draft that nothing blocks, for both channels.
func readyFor(t *testing.T, db *Store, rule string) campaign.Draft {
	t.Helper()
	draft := newDraft(t, rule)
	// Each test has its own brief, because approving it is a warning for others.
	draft.Brief, draft.Unsupported = fmt.Sprintf("%s %s", t.Name(), time.Now()), nil
	draft.Channels = []campaign.Channel{campaign.ChannelSMS, campaign.ChannelEmail}
	saved, err := db.SaveTexts(t.Context(), save(t, db, draft).ID, 1, content.Texts{
		SMS: "Merhaba {{first_name}}", Email: content.Email{Subject: "{{first_name}}, sepetin", Body: "a\n\nb"}, Fallback: "dostum",
	})
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

var inVan = rule("city", "in", `["Van"]`)

// seen is what the page sends after showing the campaign as it is now.
func seen(t *testing.T, db *Store, id int64) campaign.Approval {
	t.Helper()
	draft, audience := mustOpen(t, db, id)
	approval := campaign.Approval{Version: int32(draft.Version), Fingerprint: audience.Review.Fingerprint}
	if audience.Review.Broad {
		messages := audience.Review.Messages()
		approval.Confirmed = &messages
	}
	return approval
}

func savedMessages(t *testing.T, db *Store, id int64) []campaign.Message {
	t.Helper()
	saved, more, err := db.Messages(t.Context(), id, "")
	if err != nil || more {
		t.Fatalf("messages: more %v, %v", more, err)
	}
	var messages []campaign.Message
	for _, m := range saved {
		if m.Status != "queued" {
			t.Errorf("status %q", m.Status)
		}
		messages = append(messages, m.Message)
	}
	return messages
}

// stillDraft checks that a refused approval left nothing behind.
func stillDraft(t *testing.T, name string, db *Store, before campaign.Draft) {
	t.Helper()
	after, _ := mustOpen(t, db, before.ID)
	if messages := savedMessages(t, db, before.ID); !reflect.DeepEqual(after, before) || len(messages) > 0 {
		t.Errorf("%s: %d messages, and the campaign is %+v", name, len(messages), after)
	}
}

func TestApprovalSavesTheMessagesAndFixesTheNumbers(t *testing.T) {
	db, pool := shoppers(t,
		nil,
		func(u *seed.User) { u.FirstName, u.SMSConsent = "Muhammed", false },
		func(u *seed.User) { u.FirstName, u.Email = "", "" },
		func(u *seed.User) { u.SMSConsent, u.EmailConsent = false, false },
	)
	draft := readyFor(t, db, inVan)
	approval := seen(t, db, draft.ID)
	approved, audience, err := db.Approve(t.Context(), draft.ID, approval)
	if err != nil {
		t.Fatal(err)
	}
	want := []campaign.Message{
		{UserID: 1, Channel: campaign.ChannelSMS, Address: "+905000000001", Body: "Merhaba Ada"},
		{UserID: 1, Channel: campaign.ChannelEmail, Address: "1@example.com", Subject: "Ada, sepetin", Body: "a\n\nb"},
		{UserID: 2, Channel: campaign.ChannelEmail, Address: "2@example.com", Subject: "Muhammed, sepetin", Body: "a\n\nb"},
		{UserID: 3, Channel: campaign.ChannelSMS, Address: "+905000000003", Body: "Merhaba dostum"},
	}
	if got := savedMessages(t, db, draft.ID); !reflect.DeepEqual(got, want) {
		t.Errorf("messages %+v\nwant %+v", got, want)
	}
	final := draft
	final.Status, final.Version = campaign.StatusApproved, draft.Version+1
	if !reflect.DeepEqual(approved, final) {
		t.Errorf("got %+v\nwant %+v", approved, final)
	}
	numbers := MeasuredAudience{
		Audience:      Audience{AsOf: draft.AsOf, TotalUsers: 8, MatchedUsers: 4, SMS: 2, Email: 2},
		SMSLength:     content.Length{Limit: 160, Recipients: 2, Longest: "Merhaba dostum"},
		SubjectLength: content.Length{Limit: 80, Recipients: 2, Longest: "Muhammed, sepetin"},
		SMSParts:      1,
		ApprovedAt:    audience.ApprovedAt,
	}
	if time.Since(audience.ApprovedAt).Abs() > time.Minute {
		t.Errorf("approved at %v, want now", audience.ApprovedAt)
	}
	if !reflect.DeepEqual(audience, numbers) {
		t.Errorf("got %+v\nwant %+v", audience, numbers)
	}

	// Nothing that happens later may change the numbers or the messages.
	if _, err := pool.Exec(t.Context(), `UPDATE users SET sms_consent = false, city = 'Rize', first_name = 'Alexandra',
		email = 'new' || id || '@example.com'`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // The answer to an approval can get lost, so it can be repeated.
		again, audience, err := db.Approve(t.Context(), draft.ID, approval)
		if err != nil || !reflect.DeepEqual(again, final) || !reflect.DeepEqual(audience, numbers) {
			t.Errorf("repeated: got %+v, %+v, %v", again, audience, err)
		}
	}
	if got := savedMessages(t, db, draft.ID); !reflect.DeepEqual(got, want) {
		t.Errorf("afterwards the messages are %+v", got)
	}
	for _, version := range []int32{approval.Version - 1, approval.Version + 1, approval.Version + 2} {
		other := approval
		other.Version = version
		if _, _, err := db.Approve(t.Context(), draft.ID, other); !errors.Is(err, campaign.ErrApproved) {
			t.Errorf("version %d: err = %v, want ErrApproved", version, err)
		}
	}
}

func TestParallelApprovalsMakeOneSetOfMessages(t *testing.T) {
	db, _ := shoppers(t, nil, nil, nil)
	draft := readyFor(t, db, inVan)
	approval := seen(t, db, draft.ID)
	errs := make([]error, 20)
	var all sync.WaitGroup
	for i := range errs {
		all.Go(func() { _, _, errs[i] = db.Approve(t.Context(), draft.ID, approval) })
	}
	all.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Error(err)
	}
	if got := savedMessages(t, db, draft.ID); len(got) != 6 {
		t.Errorf("%d messages, want 6", len(got))
	}
}

// Both are sent in the end, but the second marketer must see the warning first.
func TestParallelApprovalsOfTheSameBriefSeeEachOther(t *testing.T) {
	db, _ := shoppers(t, nil, nil, nil)
	for range 10 {
		first := readyFor(t, db, inVan)
		second, err := db.SaveTexts(t.Context(), save(t, db, first.NewDraft).ID, 1, first.Texts)
		if err != nil {
			t.Fatal(err)
		}
		ids := []int64{first.ID, second.ID}
		approvals := []campaign.Approval{seen(t, db, ids[0]), seen(t, db, ids[1])}
		errs := make([]error, 2)
		var all sync.WaitGroup
		for i := range errs {
			all.Go(func() { _, _, errs[i] = db.Approve(t.Context(), ids[i], approvals[i]) })
		}
		all.Wait()
		late := slices.IndexFunc(errs, func(err error) bool { return err != nil })
		if late < 0 || errs[1-late] != nil || !errors.Is(errs[late], campaign.ErrReviewChanged) {
			t.Fatalf("got %v, want one approval and ErrReviewChanged", errs)
		}
		if _, _, err := db.Approve(t.Context(), ids[late], seen(t, db, ids[late])); err != nil {
			t.Errorf("after seeing the warning: %v", err)
		}
	}
}

// Both texts exist, but only one channel is sent.
func TestApprovedNumbersOfAChannelWithoutMessages(t *testing.T) {
	noSMS := func(u *seed.User) { u.SMSConsent = false }
	db, _ := shoppers(t, noSMS, noSMS)
	for name, channels := range map[string][]campaign.Channel{
		"not selected":  {campaign.ChannelEmail},
		"no recipients": {campaign.ChannelSMS, campaign.ChannelEmail},
	} {
		draft := readyFor(t, db, inVan)
		draft, err := db.SetChannels(t.Context(), draft.ID, int32(draft.Version), channels)
		if err != nil {
			t.Fatal(err)
		}
		_, got, err := db.Approve(t.Context(), draft.ID, seen(t, db, draft.ID))
		if err != nil {
			t.Fatal(err)
		}
		want := MeasuredAudience{
			Audience:      Audience{AsOf: draft.AsOf, TotalUsers: 4, MatchedUsers: 2, Email: 2},
			SMSLength:     content.Length{Limit: 160, Longest: "Merhaba dostum"},
			SubjectLength: content.Length{Limit: 80, Recipients: 2, Longest: "Ada, sepetin"},
			ApprovedAt:    got.ApprovedAt,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v\nwant %+v", name, got, want)
		}
		for _, m := range savedMessages(t, db, draft.ID) {
			if m.Channel != campaign.ChannelEmail {
				t.Errorf("%s: an SMS for user %d", name, m.UserID)
			}
		}
	}
}

func TestAChangeAfterLookingStopsTheApproval(t *testing.T) {
	db, pool := shoppers(t, nil, nil, func(u *seed.User) { u.SMSConsent, u.EmailConsent = false, false })
	run := func(sql string) func(campaign.Draft) error {
		return func(campaign.Draft) error {
			_, err := pool.Exec(t.Context(), sql)
			return err
		}
	}
	for _, tt := range []struct {
		name   string
		change func(campaign.Draft) error
		want   error
	}{
		{"consent", run("UPDATE users SET sms_consent = false WHERE id = 1"), campaign.ErrReviewChanged},
		{"one leaves and one joins", run("UPDATE users SET email_consent = NOT email_consent WHERE id IN (2, 3)"), campaign.ErrReviewChanged},
		{"address", run("UPDATE users SET email = 'other@example.com' WHERE id = 3"), campaign.ErrReviewChanged},
		{"name", run("UPDATE users SET first_name = 'Ece' WHERE id = 3"), campaign.ErrReviewChanged},
		{"city", run("UPDATE users SET city = 'Rize' WHERE id = 3"), campaign.ErrReviewChanged},
		{"the same brief was approved", func(d campaign.Draft) error {
			other := d.NewDraft
			_, err := pool.Exec(t.Context(), markApproved, save(t, db, other).ID)
			return err
		}, campaign.ErrReviewChanged},
		{"texts", func(d campaign.Draft) error {
			_, err := db.SaveTexts(t.Context(), d.ID, int32(d.Version), content.Texts{SMS: "new", Email: d.Texts.Email, Fallback: "x"})
			return err
		}, campaign.ErrChanged},
		{"channels", func(d campaign.Draft) error {
			_, err := db.SetChannels(t.Context(), d.ID, int32(d.Version), []campaign.Channel{campaign.ChannelSMS})
			return err
		}, campaign.ErrChanged},
		{"rule", func(d campaign.Draft) error {
			_, err := db.SetRule(t.Context(), d.ID, int32(d.Version), parse(t, rule("city", "in", `["Ankara"]`)))
			return err
		}, campaign.ErrChanged},
	} {
		draft := readyFor(t, db, inVan)
		approval := seen(t, db, draft.ID)
		if err := tt.change(draft); err != nil {
			t.Fatal(err)
		}
		changed, _ := mustOpen(t, db, draft.ID)
		if _, _, err := db.Approve(t.Context(), draft.ID, approval); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
		stillDraft(t, tt.name, db, changed)
		if _, _, err := db.Approve(t.Context(), draft.ID, seen(t, db, draft.ID)); err != nil {
			t.Errorf("%s, after looking again: %v", tt.name, err)
		}
	}
}

// Somebody who bought after the page was opened must not get a cart reminder.
func TestAPurchaseAfterLookingStopsTheApproval(t *testing.T) {
	cart := func(u *seed.User) { u.CartAdds = []time.Time{draftDate.Add(-day)} }
	db, pool := shoppers(t, cart, cart)
	draft := readyFor(t, db, rule("abandoned_cart", "since", `{"days_ago": 30}`))
	approval := seen(t, db, draft.ID)
	if _, err := pool.Exec(t.Context(), "INSERT INTO orders (user_id, total_price, ordered_at) VALUES (1, 50, now())"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Approve(t.Context(), draft.ID, approval); !errors.Is(err, campaign.ErrReviewChanged) {
		t.Errorf("err = %v, want ErrReviewChanged", err)
	}
	stillDraft(t, "a purchase", db, draft)
	if _, _, err := db.Approve(t.Context(), draft.ID, seen(t, db, draft.ID)); err != nil {
		t.Fatal(err)
	}
	for _, m := range savedMessages(t, db, draft.ID) {
		if m.UserID != 2 {
			t.Errorf("user %d gets a message", m.UserID)
		}
	}
}

func TestBlockedAndBroadApprovalsSaveNothing(t *testing.T) {
	db, _ := shoppers(t, nil, nil)
	tooLong := readyFor(t, db, inVan)
	tooLong.Texts.SMS = "{{first_name}}" + strings.Repeat("ş", 158) // "Ada" makes it 161.
	tooLong, err := db.SaveTexts(t.Context(), tooLong.ID, int32(tooLong.Version), tooLong.Texts)
	if err != nil {
		t.Fatal(err)
	}
	var blocked *campaign.BlockedError
	_, _, err = db.Approve(t.Context(), tooLong.ID, seen(t, db, tooLong.ID))
	if !errors.As(err, &blocked) || !slices.Equal(blocked.Blockers, []string{"2 of 2 recipients would get an SMS over 160 characters. The longest has 161."}) {
		t.Errorf("err = %v with %+v", err, blocked)
	}
	stillDraft(t, "too long", db, tooLong)

	broad := readyFor(t, db, rule("all_users", "is", "true"))
	approval := seen(t, db, broad.ID)
	if approval.Confirmed == nil || *approval.Confirmed != 8 {
		t.Fatalf("the number to type is %v, want 8", approval.Confirmed)
	}
	people := 4
	for name, confirmed := range map[string]*int{"no number": nil, "the number of people": &people} {
		wrong := approval
		wrong.Confirmed = confirmed
		if _, _, err := db.Approve(t.Context(), broad.ID, wrong); !errors.Is(err, campaign.ErrNotConfirmed) {
			t.Errorf("%s: err = %v, want ErrNotConfirmed", name, err)
		}
		stillDraft(t, name, db, broad)
	}
	if _, _, err := db.Approve(t.Context(), broad.ID, approval); err != nil {
		t.Error(err)
	}
	if got := savedMessages(t, db, broad.ID); len(got) != 8 {
		t.Errorf("%d messages, want 8", len(got))
	}
}

// Messages without an approval, or the other way round, must be impossible.
func TestAFailureHalfwaySavesNothing(t *testing.T) {
	db, pool := shoppers(t, nil, nil)
	draft := readyFor(t, db, inVan)
	// The last message can't be saved.
	if _, err := pool.Exec(t.Context(), `INSERT INTO messages (campaign_id, user_id, channel, address, subject, body)
		VALUES ($1, 2, 'email', 'a', 'b', 'c')`, draft.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Approve(t.Context(), draft.ID, seen(t, db, draft.ID)); err == nil {
		t.Fatal("the approval worked")
	}
	if _, err := pool.Exec(t.Context(), "DELETE FROM messages WHERE campaign_id = $1 AND address = 'a'", draft.ID); err != nil {
		t.Fatal(err)
	}
	stillDraft(t, "after a failure", db, draft)
	if _, _, err := db.Approve(t.Context(), draft.ID, seen(t, db, draft.ID)); err != nil {
		t.Errorf("trying again: %v", err)
	}
}

// A save that is already running wins, and the approval sees its result.
func TestAnApprovalWaitsForARunningSave(t *testing.T) {
	db, pool := shoppers(t, nil)
	draft := readyFor(t, db, inVan)
	approval := seen(t, db, draft.ID)
	result := make(chan error, 1)
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), "UPDATE campaigns SET sms_text = 'new', version = version + 1 WHERE id = $1", draft.ID); err != nil {
			return err
		}
		go func() {
			_, _, err := db.Approve(t.Context(), draft.ID, approval)
			result <- err
		}()
		waitForLock(t, pool)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, campaign.ErrChanged) {
		t.Errorf("err = %v, want ErrChanged", err)
	}
	if got := savedMessages(t, db, draft.ID); len(got) > 0 {
		t.Errorf("%d messages were saved", len(got))
	}
}

// The approval writes, but the rule that came from the AI must still only read.
func TestTheAudienceQueryOfAnApprovalOnlyReads(t *testing.T) {
	db, pool := shoppers(t, nil)
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		err := db.readAudience(t.Context(), tx, func(inner pgx.Tx) error {
			_, err := inner.Exec(t.Context(), "DELETE FROM users")
			return err
		})
		if pgErr := (*pgconn.PgError)(nil); !errors.As(err, &pgErr) || pgErr.Code != "25006" { // read_only_sql_transaction
			t.Errorf("deleting users: err = %v", err)
		}
		err = db.readAudience(t.Context(), tx, func(inner pgx.Tx) error {
			_, err := inner.Exec(t.Context(), "SELECT pg_sleep(5)")
			return err
		})
		if !errors.Is(err, ErrTooSlow) {
			t.Errorf("a slow query: err = %v, want ErrTooSlow", err)
		}
		// Both limits end with it, so the approval can go on.
		var limit string
		if err := tx.QueryRow(t.Context(), "UPDATE users SET city = 'Rize' WHERE id = 1 RETURNING current_setting('statement_timeout')").Scan(&limit); err != nil {
			return err
		}
		if limit != "0" {
			t.Errorf("the time limit is still %s", limit)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

func TestTheDatabaseRefusesWrongMessages(t *testing.T) {
	db, pool := shoppers(t, nil, nil)
	id := readyFor(t, db, inVan).ID
	ş := func(n int) *string { return new(strings.Repeat("ş", n)) }
	for i, tt := range []struct {
		channel       string
		subject, body *string
		ok            bool
	}{
		{"sms", nil, ş(160), true}, {"sms", nil, ş(161), false}, {"sms", ş(1), ş(1), false}, {"sms", nil, ş(0), false},
		{"email", ş(80), ş(5000), true}, {"email", ş(81), ş(1), false}, {"email", nil, ş(1), false}, {"email", ş(0), ş(1), false},
		{"push", nil, ş(1), false},
	} {
		_, err := pool.Exec(t.Context(), `INSERT INTO messages (campaign_id, user_id, channel, address, subject, body)
			VALUES ($1, 1, $2, 'a', $3, $4)`, id, tt.channel, tt.subject, tt.body)
		if pgErr := (*pgconn.PgError)(nil); tt.ok != (err == nil) || !tt.ok && (!errors.As(err, &pgErr) || pgErr.Code != "23514") {
			t.Errorf("%d, %s: err = %v", i, tt.channel, err)
		}
	}
	_, err := pool.Exec(t.Context(), `INSERT INTO messages (campaign_id, user_id, channel, address, body) VALUES ($1, 1, 'sms', 'b', 'c')`, id)
	if pgErr := (*pgconn.PgError)(nil); !errors.As(err, &pgErr) || pgErr.Code != "23505" { // unique_violation
		t.Errorf("a second SMS for the same person: err = %v", err)
	}
}

func TestMessagesComeInPages(t *testing.T) {
	db, _ := shoppers(t, make([]func(*seed.User), 60)...)
	draft, other := readyFor(t, db, inVan), readyFor(t, db, inVan)
	if got := savedMessages(t, db, draft.ID); len(got) > 0 {
		t.Errorf("a draft has %d messages", len(got))
	}
	for _, id := range []int64{other.ID, draft.ID} {
		if _, _, err := db.Approve(t.Context(), id, seen(t, db, id)); err != nil {
			t.Fatal(err)
		}
	}
	var sizes []int
	var got []string
	after := ""
	for more := true; more && len(sizes) < 9; {
		page, next, err := db.Messages(t.Context(), draft.ID, after)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range page {
			got = append(got, fmt.Sprint(m.UserID, m.Channel))
		}
		sizes, more, after = append(sizes, len(page)), next, page[len(page)-1].ID
	}
	var want []string
	for user := range 60 {
		want = append(want, fmt.Sprint(user+1, campaign.ChannelSMS), fmt.Sprint(user+1, campaign.ChannelEmail))
	}
	if !slices.Equal(sizes, []int{50, 50, 20}) || !slices.Equal(got, want) {
		t.Errorf("pages of %v with %v", sizes, got)
	}
	if page, more, err := db.Messages(t.Context(), draft.ID, after); len(page) > 0 || more || err != nil {
		t.Errorf("after the last one: %d messages, more %v, %v", len(page), more, err)
	}

	if _, _, err := db.Messages(t.Context(), 1<<40, ""); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("messages of an unknown campaign: err = %v", err)
	}
	if _, _, err := db.Approve(t.Context(), 1<<40, campaign.Approval{Version: 1}); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("approving an unknown campaign: err = %v", err)
	}
}
