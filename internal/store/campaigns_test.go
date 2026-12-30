package store

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/seed"
	"insider-campaign/internal/testdb"
)

// 00:30 on 1 January 2020 in Turkey, but still December in UTC. It is long ago,
// so a query that uses today's date instead can't pass by accident.
var draftDate = time.Date(2019, 12, 31, 21, 30, 0, 0, time.UTC)

func newDraft(t *testing.T, rule string) campaign.NewDraft {
	t.Helper()
	return campaign.NewDraft{
		Brief:    "İzmir'deki kadın müşterilere\nyarın yaz",
		AsOf:     draftDate,
		Rule:     parse(t, rule),
		Channels: []campaign.Channel{campaign.ChannelEmail},
		Unsupported: []campaign.Item{
			{Unsupported: campaign.Unsupported{Text: "kadın", Reason: campaign.ReasonUnknownField}},
			{Unsupported: campaign.Unsupported{Text: `"quoted" \ '`, Reason: campaign.ReasonTiming}},
		},
		ChannelsSource: campaign.ChannelsDefault,
		Source:         campaign.SourceMock,
	}
}

func save(t *testing.T, db *Store, draft campaign.NewDraft) campaign.Draft {
	t.Helper()
	saved, err := db.SaveDraft(t.Context(), draft)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func ignoredItems(d campaign.Draft) []bool {
	var all []bool
	for _, item := range d.Unsupported {
		all = append(all, item.Ignored)
	}
	return all
}

func TestSavedDraftIsReadBackUnchanged(t *testing.T) {
	db := New(testdb.Pool(t))
	both := newDraft(t, rule("order_count", "gte", "2"))
	both.Channels, both.ChannelsSource = []campaign.Channel{campaign.ChannelSMS, campaign.ChannelEmail}, campaign.ChannelsFromBrief
	both.Unsupported, both.Source = nil, campaign.SourceClaude
	drafts := []campaign.NewDraft{newDraft(t, during("purchased", "last_month")), both}
	// Every reason, because the database has its own list of them.
	for _, reason := range []campaign.FallbackReason{campaign.FallbackKeyRejected, campaign.FallbackNoCredit, campaign.FallbackBusy,
		campaign.FallbackUnreachable, campaign.FallbackTooSlow, campaign.FallbackFailed} {
		fallback := newDraft(t, rule("all_users", "is", "true"))
		fallback.Fallback = reason
		drafts = append(drafts, fallback)
	}

	for _, want := range drafts {
		saved := save(t, db, want)
		opened, _, err := db.OpenCampaign(t.Context(), saved.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(opened, saved) {
			t.Errorf("opened %+v\n saved %+v", opened, saved)
		}
		if saved.ID == 0 || saved.Status != campaign.StatusDraft || saved.Version != 1 || saved.CreatedAt.IsZero() {
			t.Errorf("saved ID %d, %q, version %d, created %v", saved.ID, saved.Status, saved.Version, saved.CreatedAt)
		}
		if !opened.AsOf.Equal(want.AsOf) {
			t.Errorf("as_of = %v, want %v", opened.AsOf, want.AsOf)
		}
		got := opened.NewDraft
		got.AsOf = want.AsOf // The same moment, but maybe in another time zone.
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
	}
}

func TestDraftOpenedLongAfterItsDate(t *testing.T) {
	member := func(id int64, cart time.Time) seed.User {
		return customer(id, func(u *seed.User) {
			u.CreatedAt, u.CartAdds = draftDate.Add(-100*day), []time.Time{cart}
		})
	}
	bought := member(3, draftDate.Add(-day))
	bought.Orders = []seed.Order{order(draftDate.Add(5*day), 100)}
	noEmail := member(4, draftDate.Add(-day))
	noEmail.EmailConsent = false
	pool := addUsers(t, []seed.User{
		member(1, draftDate.Add(-30*day)), // On the edge of the window.
		member(2, draftDate.Add(5*day)),   // Only filled a cart later.
		bought,
		noEmail,
		customer(5, nil), // Joined after the draft.
	})
	db := New(pool)
	saved := save(t, db, newDraft(t, rule("abandoned_cart", "since", `{"days_ago": 30}`)))

	open := func() Audience {
		t.Helper()
		_, audience, err := db.OpenCampaign(t.Context(), saved.ID)
		if err != nil || !audience.AsOf.Equal(draftDate) {
			t.Fatalf("as_of = %v, %v, want %v", audience.AsOf, err, draftDate)
		}
		audience.AsOf = time.Time{}
		return audience.Audience
	}
	if got, want := open(), (Audience{TotalUsers: 4, MatchedUsers: 2, SMS: 2, Email: 1}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE users SET sms_consent = false WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if got, want := open(), (Audience{TotalUsers: 4, MatchedUsers: 2, SMS: 1, Email: 1}); got != want {
		t.Errorf("after consent was withdrawn: got %+v, want %+v", got, want)
	}
}

func TestIgnoredChoiceIsSavedAndUndone(t *testing.T) {
	db := New(testdb.Pool(t))
	saved, other := save(t, db, newDraft(t, rule("all_users", "is", "true"))), save(t, db, newDraft(t, rule("all_users", "is", "true")))
	steps := []struct {
		index   int32
		ignored bool
		want    []bool
		version int
	}{
		{0, false, []bool{false, false}, 1}, // Nothing changes.
		{1, true, []bool{false, true}, 2},
		{1, true, []bool{false, true}, 2}, // A double click.
		{0, true, []bool{true, true}, 3},
		{1, false, []bool{true, false}, 4},
	}
	for i, step := range steps {
		changed, err := db.SetIgnored(t.Context(), saved.ID, step.index, step.ignored)
		if err != nil {
			t.Fatal(err)
		}
		opened, _, err := db.OpenCampaign(t.Context(), saved.ID)
		if err != nil || !reflect.DeepEqual(opened, changed) {
			t.Errorf("step %d returned %+v, but stored %+v, %v", i, changed, opened, err)
		}
		if got := ignoredItems(changed); !slices.Equal(got, step.want) || changed.Version != step.version {
			t.Errorf("step %d: ignored = %v, version %d, want %v, %d", i, got, changed.Version, step.want, step.version)
		}
		if changed.Unsupported[1].Unsupported != saved.Unsupported[1].Unsupported {
			t.Errorf("step %d changed the text or reason: %+v", i, changed.Unsupported[1])
		}
	}
	if opened, _, err := db.OpenCampaign(t.Context(), other.ID); err != nil || !reflect.DeepEqual(opened, other) {
		t.Errorf("another campaign changed: %+v, %v", opened, err)
	}
}

func TestParallelChoicesAreAllKept(t *testing.T) {
	db := New(testdb.Pool(t))
	const items = 10
	draft := newDraft(t, rule("all_users", "is", "true"))
	draft.Unsupported = slices.Repeat(draft.Unsupported[:1], items)
	saved := save(t, db, draft)

	var group sync.WaitGroup
	for i := range items {
		group.Go(func() {
			if _, err := db.SetIgnored(t.Context(), saved.ID, int32(i), true); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	opened, _, err := db.OpenCampaign(t.Context(), saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := ignoredItems(opened); slices.Contains(got, false) || opened.Version != items+1 {
		t.Errorf("ignored = %v, version %d, want all true and %d", got, opened.Version, items+1)
	}
}

func TestUnknownCampaignOrItem(t *testing.T) {
	db := New(testdb.Pool(t))
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	if _, _, err := db.OpenCampaign(t.Context(), saved.ID+1000); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("unknown campaign: err = %v", err)
	}
	for _, at := range []struct {
		id    int64
		index int32
	}{{saved.ID + 1000, 0}, {saved.ID, 2}, {saved.ID, -1}} {
		if _, err := db.SetIgnored(t.Context(), at.id, at.index, true); !errors.Is(err, campaign.ErrNotFound) {
			t.Errorf("campaign %d, item %d: err = %v", at.id, at.index, err)
		}
	}
	if opened, _, err := db.OpenCampaign(t.Context(), saved.ID); err != nil || !reflect.DeepEqual(opened, saved) {
		t.Errorf("the campaign changed: %+v, %v", opened, err)
	}
}

func TestChangedRowsAreCheckedAgain(t *testing.T) {
	pool := testdb.Pool(t)
	db := New(pool)
	for name, change := range map[string]string{
		"unknown field":          `rule = '{"conditions": [{"field": "age", "op": "gt", "value": 18}]}'`,
		"consent as a field":     `rule = '{"conditions": [{"field": "sms_consent", "op": "is", "value": false}]}'`,
		"empty rule":             `rule = '{"conditions": []}'`,
		"extra key":              `rule = rule || '{"sql": "1=1"}'`,
		"unknown reason":         `unsupported = '[{"text": "a", "reason": "approved", "ignored": true}]'`,
		"items of a wrong shape": `unsupported = '["kadın"]'`,
	} {
		saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
		if _, err := pool.Exec(t.Context(), "UPDATE campaigns SET "+change+" WHERE id = $1", saved.ID); err != nil {
			t.Fatal(err)
		}
		if _, _, err := db.OpenCampaign(t.Context(), saved.ID); !errors.Is(err, campaign.ErrUnusable) {
			t.Errorf("%s: err = %v, want ErrUnusable", name, err)
		}
	}
}

func TestSaveDraftRefusesInvalidDrafts(t *testing.T) {
	db := New(testdb.Pool(t))
	for name, change := range map[string]func(*campaign.NewDraft){
		"unparsed rule":   func(d *campaign.NewDraft) { d.Rule = campaign.NewDraft{}.Rule },
		"no channel":      func(d *campaign.NewDraft) { d.Channels = []campaign.Channel{} },
		"unknown channel": func(d *campaign.NewDraft) { d.Channels = []campaign.Channel{"whatsapp"} },
		"unknown AI":      func(d *campaign.NewDraft) { d.Source = "other" },
		"unknown reason":  func(d *campaign.NewDraft) { d.Fallback = "other" },
		"unknown source":  func(d *campaign.NewDraft) { d.ChannelsSource = "" },
	} {
		draft := newDraft(t, rule("all_users", "is", "true"))
		change(&draft)
		if saved, err := db.SaveDraft(t.Context(), draft); err == nil {
			t.Errorf("%s was saved as campaign %d", name, saved.ID)
		}
	}
}
