package store

import (
	"errors"
	"slices"
	"testing"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/seed"
)

func idsOf(people []Person) (ids []int64) {
	for _, p := range people {
		ids = append(ids, p.ID)
	}
	return ids
}

func TestWaitingPeople(t *testing.T) {
	db, pool := shoppers(t, nil, func(u *seed.User) { u.SMSConsent = false }, nil)
	if people, err := db.WaitingPeople(t.Context()); err != nil || len(people) != 0 {
		t.Errorf("nothing is queued: %+v, %v", people, err)
	}
	approve(t, db)
	finish(t, pool, newest(t, db).ID, "sms", "sent")
	people, err := db.WaitingPeople(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []Person{
		{3, "Ada Test", Consent{"+905000000003", true, true}, Consent{"3@example.com", true, true}},
		{2, "Ada Test", Consent{"+905000000002", false, false}, Consent{"2@example.com", true, true}},
		{1, "Ada Test", Consent{"+905000000001", true, false}, Consent{"1@example.com", true, true}},
	}
	if !slices.Equal(people, want) {
		t.Errorf("got  %+v\nwant %+v", people, want)
	}
}

func TestWaitingPeopleAreLimited(t *testing.T) {
	db, _ := queue(t, peoplePerPage+2)
	people, err := db.WaitingPeople(t.Context())
	if err != nil || len(people) != peoplePerPage || people[0].ID != peoplePerPage+2 {
		t.Errorf("got %v, %v", idsOf(people), err)
	}
}

func TestPeoplePages(t *testing.T) {
	db, _ := shoppers(t, slices.Repeat([]func(*seed.User){nil}, 6)...) // 12 people.
	first, more, err := db.People(t.Context(), 0)
	if err != nil || !more || len(first) != peoplePerPage || first[0].ID != 1 {
		t.Fatalf("first page: %v, %v, %v", idsOf(first), more, err)
	}
	if last, more, err := db.People(t.Context(), first[len(first)-1].ID); err != nil || more || !slices.Equal(idsOf(last), []int64{11, 12}) {
		t.Errorf("second page: %v, %v, %v", idsOf(last), more, err)
	}
	// Exactly one page.
	if last, more, err := db.People(t.Context(), 2); err != nil || more || len(last) != peoplePerPage {
		t.Errorf("exactly one page: %v, %v, %v", idsOf(last), more, err)
	}
}

func TestSetConsent(t *testing.T) {
	db, _ := shoppers(t, func(u *seed.User) { u.FirstName, u.Email = "", "" })
	for _, test := range []struct {
		channel    campaign.Channel
		allowed    bool
		sms, email bool
	}{
		{campaign.ChannelSMS, false, false, true},
		{campaign.ChannelSMS, false, false, true}, // Twice changes nothing.
		{campaign.ChannelEmail, false, false, false},
		{campaign.ChannelSMS, true, true, false},
		{campaign.ChannelEmail, true, true, true},
	} {
		got, err := db.SetConsent(t.Context(), 1, test.channel, test.allowed)
		want := Person{1, "Test", Consent{Address: "+905000000001", Allowed: test.sms}, Consent{Allowed: test.email}}
		if err != nil || got != want {
			t.Errorf("%s %v: got %+v, %v, want %+v", test.channel, test.allowed, got, err, want)
		}
	}
	if people, _, err := db.People(t.Context(), 1); err != nil || !people[0].SMS.Allowed || !people[0].Email.Allowed {
		t.Errorf("somebody else changed too: %+v, %v", people, err)
	}
	if _, err := db.SetConsent(t.Context(), 999, campaign.ChannelSMS, true); !errors.Is(err, ErrNoPerson) {
		t.Errorf("unknown person: %v", err)
	}
}

// This is what the list on the dashboard is for.
func TestConsentCountsAfterTheApproval(t *testing.T) {
	db, _ := queue(t, 2)
	claimed := claim(t, db, campaign.ChannelSMS, 2)
	for _, allowed := range []bool{false, true} {
		if _, err := db.SetConsent(t.Context(), claimed[1].UserID, campaign.ChannelSMS, allowed); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SetConsent(t.Context(), claimed[0].UserID, campaign.ChannelSMS, false); err != nil {
		t.Fatal(err)
	}
	for i, want := range []dispatch.Start{dispatch.StartSkipped, dispatch.StartSend} {
		if got, err := db.Start(t.Context(), claimed[i], minLease); err != nil || got != want {
			t.Errorf("message %d: %d, %v, want %d", i, got, err, want)
		}
	}
}
