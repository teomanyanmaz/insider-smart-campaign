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

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/seed"
	"insider-campaign/internal/segment"
	"insider-campaign/internal/testdb"
)

func setRule(t *testing.T, db *Store, draft campaign.Draft, rule string) campaign.Draft {
	t.Helper()
	changed, err := db.SetRule(t.Context(), draft.ID, int32(draft.Version), parse(t, rule))
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func TestTheRuleIsSaved(t *testing.T) {
	db := New(testdb.Pool(t))
	first := rule("abandoned_cart", "since", `{"days_ago": 30}`)
	several := `{"conditions": [{"field": "city", "op": "in", "value": ["Van", "İstanbul"]},
		{"field": "purchased", "op": "during", "value": {"period": "last_month"}}, {"field": "order_count", "op": "gte", "value": 3}]}`
	draft := newDraft(t, first)
	draft.Unsupported[0].Ignored = true
	saved, other := save(t, db, draft), save(t, db, draft)

	for i, step := range []struct {
		rule    string
		version int
		edited  bool
	}{
		{first, 1, false}, // Nothing changes, so it is still the AI's.
		{several, 2, true},
		{several, 2, true}, // A double click.
		{first, 3, true},   // Going back by hand is an edit too.
	} {
		before, _ := mustOpen(t, db, saved.ID)
		got := setRule(t, db, before, step.rule)
		if !reflect.DeepEqual(got.Rule, parse(t, step.rule)) || got.Version != step.version || got.RuleEdited != step.edited {
			t.Errorf("step %d: got version %d, edited %v, %q", i, got.Version, got.RuleEdited, got.Rule.Describe(got.AsOf))
		}
		if opened, _ := mustOpen(t, db, saved.ID); !reflect.DeepEqual(opened, got) {
			t.Errorf("step %d returned %+v, but stored %+v", i, got, opened)
		}
		// Above all the date and the choices about unsupported parts.
		got.Rule, got.Version, got.RuleEdited = saved.Rule, saved.Version, false
		if !reflect.DeepEqual(got, saved) {
			t.Errorf("step %d changed more than the rule: %+v", i, got)
		}
	}
	if opened, _ := mustOpen(t, db, other.ID); !reflect.DeepEqual(opened, other) {
		t.Errorf("another campaign changed: %+v", opened)
	}
}

func TestAStaleRuleChangesNothing(t *testing.T) {
	db := New(testdb.Pool(t))
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	current := setRule(t, db, saved, inVan)
	mine := parse(t, rule("city", "in", `["Rize"]`))
	for name, try := range map[string]struct {
		id      int64
		version int32
		rule    segment.Rule
		want    error
	}{
		"the version before": {saved.ID, 1, mine, campaign.ErrChanged},
		"a version to come":  {saved.ID, 3, mine, campaign.ErrChanged},
		"unknown campaign":   {saved.ID + 1000, 1, mine, campaign.ErrNotFound},
	} {
		if _, err := db.SetRule(t.Context(), try.id, try.version, try.rule); !errors.Is(err, try.want) {
			t.Errorf("%s: err = %v, want %v", name, err, try.want)
		}
	}
	if _, err := db.SetRule(t.Context(), saved.ID, 2, segment.Rule{}); err == nil {
		t.Error("an unparsed rule was saved")
	}
	// The answer to the first save got lost, so the browser sends it again.
	if again, err := db.SetRule(t.Context(), saved.ID, 1, parse(t, inVan)); err != nil || !reflect.DeepEqual(again, current) {
		t.Errorf("repeating a save: got %+v, %v", again, err)
	}
	if opened, _ := mustOpen(t, db, saved.ID); !reflect.DeepEqual(opened, current) {
		t.Errorf("the campaign changed: %+v", opened)
	}
	if _, err := db.PreviewRule(t.Context(), saved.ID+1000, mine); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("preview for an unknown campaign: err = %v", err)
	}
}

// A new rule replaces a stored one that is no longer valid, so it repairs the draft.
func TestARuleReplacesABrokenOne(t *testing.T) {
	pool := testdb.Pool(t)
	db := New(pool)
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	if _, err := pool.Exec(t.Context(), `UPDATE campaigns SET rule = '{"conditions": []}' WHERE id = $1`, saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PreviewRule(t.Context(), saved.ID, parse(t, inVan)); !errors.Is(err, campaign.ErrUnusable) {
		t.Errorf("preview: err = %v, want ErrUnusable", err)
	}
	want := saved
	want.Rule, want.Version, want.RuleEdited = parse(t, inVan), 2, true
	if got := setRule(t, db, saved, inVan); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestOnlyOneOfManyRulesWins(t *testing.T) {
	db := New(testdb.Pool(t))
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	rules := make([]segment.Rule, 10)
	for i := range rules {
		rules[i] = parse(t, rule("order_count", "gte", fmt.Sprint(i)))
	}
	errs := make([]error, len(rules))
	var group sync.WaitGroup
	for i := range rules {
		group.Go(func() { _, errs[i] = db.SetRule(t.Context(), saved.ID, 1, rules[i]) })
	}
	group.Wait()

	opened, _ := mustOpen(t, db, saved.ID)
	for i, err := range errs {
		if reflect.DeepEqual(opened.Rule, rules[i]) != (err == nil) || (err != nil && !errors.Is(err, campaign.ErrChanged)) {
			t.Errorf("tab %d: err = %v, but %q is stored", i, err, opened.Rule.Describe(opened.AsOf))
		}
	}
	if opened.Version != 2 {
		t.Errorf("version = %d, want 2", opened.Version)
	}
}

// The draft is years old here, so counting from today would give other people.
func TestAnEditedRuleCountsFromTheBrief(t *testing.T) {
	cart := func(at time.Time) func(*seed.User) {
		return func(u *seed.User) { u.CreatedAt, u.CartAdds = draftDate.Add(-100*day), []time.Time{at} }
	}
	db := New(addUsers(t, []seed.User{
		customer(1, cart(draftDate.Add(-7*day))), // On the edge of the window.
		customer(2, cart(draftDate.Add(-8*day))),
		customer(3, cart(draftDate.Add(day))), // After the brief.
		customer(4, cart(time.Now().Add(-day))),
		customer(5, func(u *seed.User) { cart(draftDate.Add(-day))(u); u.SMSConsent = false }),
		customer(6, nil), // Joined after the brief.
	}))
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	for _, tt := range []struct {
		rule                string
		matched, sms, email int
	}{
		{rule("abandoned_cart", "since", `{"days_ago": 7}`), 2, 1, 2},
		// The brief came on 1 January 2020 in Turkey, so this is December 2019.
		{during("abandoned_cart", "last_month"), 3, 2, 3},
	} {
		edited := tt.rule
		preview, err := db.PreviewRule(t.Context(), saved.ID, parse(t, edited))
		if err != nil {
			t.Fatal(err)
		}
		if want := (Audience{AsOf: saved.AsOf, TotalUsers: 5, MatchedUsers: tt.matched, SMS: tt.sms, Email: tt.email}); preview != want {
			t.Errorf("%s: preview %+v, want %+v", edited, preview, want)
		}
		if opened, _ := mustOpen(t, db, saved.ID); !reflect.DeepEqual(opened, saved) {
			t.Fatalf("the preview changed the campaign: %+v", opened)
		}
		saved = setRule(t, db, saved, edited)
		if _, audience := mustOpen(t, db, saved.ID); audience.Audience != preview {
			t.Errorf("saved %+v, but the preview said %+v", audience.Audience, preview)
		}
	}
}

func TestApprovingAnEditedRule(t *testing.T) {
	inAnkara := rule("city", "in", `["Ankara"]`)
	// Users 1 and 2 are in Van, 3 and 4 in Ankara. Everyone gets an SMS and an email.
	db, pool := shoppers(t, nil, nil)
	users := func(messages []campaign.Message) (ids []int64) {
		for _, m := range messages {
			ids = append(ids, m.UserID)
		}
		return slices.Compact(ids)
	}

	draft := setRule(t, db, readyFor(t, db, inVan), inAnkara)
	if _, _, err := db.Approve(t.Context(), draft.ID, seen(t, db, draft.ID)); err != nil {
		t.Fatal(err)
	}
	if got := savedMessages(t, db, draft.ID); len(got) != 4 || !slices.Equal(users(got), []int64{3, 4}) {
		t.Errorf("the messages are %+v, want them for users 3 and 4", got)
	}

	broad := setRule(t, db, readyFor(t, db, inVan), rule("all_users", "is", "true"))
	approval := seen(t, db, broad.ID)
	if approval.Confirmed == nil || *approval.Confirmed != 8 {
		t.Fatalf("the number to type is %v, want 8", approval.Confirmed)
	}
	approval.Confirmed = nil
	if _, _, err := db.Approve(t.Context(), broad.ID, approval); !errors.Is(err, campaign.ErrNotConfirmed) {
		t.Errorf("broad: err = %v, want ErrNotConfirmed", err)
	}
	stillDraft(t, "broad", db, broad)

	// The texts fit everyone in Van, but the new audience has longer names.
	if _, err := pool.Exec(t.Context(), "UPDATE users SET first_name = 'Abdurrahman' WHERE id = 3"); err != nil {
		t.Fatal(err)
	}
	long := readyFor(t, db, inVan)
	long, err := db.SaveTexts(t.Context(), long.ID, int32(long.Version), content.Texts{SMS: "{{first_name}}" + strings.Repeat("a", 150), Email: long.Texts.Email, Fallback: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if blockers := reviewOf(t, db, long.ID).Blockers; len(blockers) > 0 {
		t.Fatalf("blocked before the edit: %q", blockers)
	}
	for _, tt := range []struct {
		name, rule, blocker string
	}{
		{"longer names", inAnkara, "1 of 2 recipients would get an SMS over 160 characters. The longest has 161."},
		{"nobody", rule("city", "in", `["Rize"]`), "No users match, so nobody would get this campaign."},
	} {
		long = setRule(t, db, long, tt.rule)
		var blocked *campaign.BlockedError
		_, _, err := db.Approve(t.Context(), long.ID, seen(t, db, long.ID))
		if !errors.As(err, &blocked) || !slices.Equal(blocked.Blockers, []string{tt.blocker}) {
			t.Errorf("%s: err = %v with %+v, want %q", tt.name, err, blocked, tt.blocker)
		}
		stillDraft(t, tt.name, db, long)
	}
}
