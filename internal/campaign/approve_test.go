package campaign

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"insider-campaign/internal/content"
)

func approvalOf(d Draft, reach Reach) Approval {
	return Approval{Version: int32(d.Version), Fingerprint: d.Review(reach, 0).Fingerprint}
}

func TestApproveMakesTheMessages(t *testing.T) {
	draft := readyDraft(both...)
	draft.Texts = content.Texts{
		SMS:      "Merhaba {{first_name}}",
		Email:    content.Email{Subject: "{{first_name}}, sepetin", Body: "Selam {{first_name}},\n\n{{first_name}}!"},
		Fallback: "dostum",
	}
	reach := reachOf(
		person(1, nil),
		person(2, func(p *Person) { p.FirstName, p.Email = "", "" }),
		person(3, func(p *Person) { p.FirstName, p.Phone = " {{first_name}}\r\nBcc: x ", "" }), // Must stay plain text on one line.
		person(4, func(p *Person) { p.Phone, p.Email = "", "" }),
	)
	want := []Message{
		{1, ChannelSMS, "+90", "", "Merhaba Can"},
		{1, ChannelEmail, "c@example.com", "Can, sepetin", "Selam Can,\n\nCan!"},
		{2, ChannelSMS, "+90", "", "Merhaba dostum"},
		{3, ChannelEmail, "c@example.com", "{{first_name}} Bcc: x, sepetin", "Selam {{first_name}} Bcc: x,\n\n{{first_name}} Bcc: x!"},
	}
	got, err := draft.Approve(reach, 0, approvalOf(draft, reach))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}

	draft.Channels = []Channel{ChannelEmail}
	got, err = draft.Approve(reach, 0, approvalOf(draft, reach))
	if err != nil || len(got) != 2 || got[0] != want[1] || got[1] != want[3] {
		t.Errorf("only email: got %+v, %v", got, err)
	}
}

func TestApproveRefuses(t *testing.T) {
	people := reachOf(person(1, nil), person(2, nil))
	broad := Reach{CountedAt: reviewed, TotalUsers: 3, People: people.People}
	number := func(n int) *int { return &n }
	var blocked *BlockedError
	for _, tt := range []struct {
		name   string
		change func(*Draft, *Approval)
		reach  Reach
		want   error // Nil when it must work, &BlockedError{} when something blocks it.
	}{
		{"nothing wrong", nil, people, nil},
		{"an older version", func(_ *Draft, a *Approval) { a.Version = 0 }, people, ErrChanged},
		{"a newer version", func(_ *Draft, a *Approval) { a.Version = 2 }, people, ErrChanged},
		{"another fingerprint", func(_ *Draft, a *Approval) { a.Fingerprint = "f" }, people, ErrReviewChanged},
		{"no fingerprint", func(_ *Draft, a *Approval) { a.Fingerprint = "" }, people, ErrReviewChanged},
		{"an open part", func(d *Draft, _ *Approval) { d.Unsupported = []Item{{Ignored: false}} }, people, &BlockedError{}},
		{"a missing text", func(d *Draft, _ *Approval) { d.Texts.SMS = "" }, people, &BlockedError{}},
		{"a new link", func(d *Draft, _ *Approval) { d.Texts.SMS = "evil.com" }, people, &BlockedError{}},
		{"an SMS over the limit", func(d *Draft, _ *Approval) { d.Texts.SMS = strings.Repeat("a", 161) }, people, &BlockedError{}},
		{"nobody", nil, reachOf(), &BlockedError{}},
		{"stored texts that were never cleaned", func(d *Draft, _ *Approval) { d.Texts.Email.Subject = "a\nBcc: x" }, people, ErrUnusable},
		{"broad without a number", nil, broad, ErrNotConfirmed},
		{"broad with the number of people", func(_ *Draft, a *Approval) { a.Confirmed = number(2) }, broad, ErrNotConfirmed},
		{"broad with the number of messages", func(_ *Draft, a *Approval) { a.Confirmed = number(4) }, broad, nil},
		{"not broad, but a number", func(_ *Draft, a *Approval) { a.Confirmed = number(1) }, people, nil},
	} {
		draft := readyDraft(both...)
		approval := Approval{Version: 1}
		if tt.change != nil {
			tt.change(&draft, &approval)
		}
		if approval.Fingerprint == "" && tt.name != "no fingerprint" {
			approval.Fingerprint = draft.Review(tt.reach, 0).Fingerprint
		}
		messages, err := draft.Approve(tt.reach, 0, approval)
		_, wantsBlocked := tt.want.(*BlockedError)
		switch {
		case wantsBlocked && (!errors.As(err, &blocked) || len(blocked.Blockers) == 0):
			t.Errorf("%s: err = %v, want blockers", tt.name, err)
		case !wantsBlocked && !errors.Is(err, tt.want):
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		case (len(messages) > 0) != (tt.want == nil):
			t.Errorf("%s: %d messages", tt.name, len(messages))
		}
	}
}

// A page that is already open can't show a warning that came up later.
func TestANewWarningStopsTheApprovalOnce(t *testing.T) {
	people := reachOf(person(1, nil))
	draft := readyDraft(ChannelEmail)
	draft.AsOf = reviewed.Add(-24 * time.Hour)
	seen := approvalOf(draft, people)

	if _, err := draft.Approve(people, 12, seen); !errors.Is(err, ErrReviewChanged) {
		t.Errorf("the same brief was approved: err = %v", err)
	}
	seen.Fingerprint = draft.Review(people, 12).Fingerprint
	if _, err := draft.Approve(people, 12, seen); err != nil {
		t.Errorf("after seeing it: %v", err)
	}
	if _, err := draft.Approve(people, 13, seen); !errors.Is(err, ErrReviewChanged) {
		t.Errorf("another campaign: err = %v", err)
	}

	seen = approvalOf(draft, people)
	later := people
	later.CountedAt = reviewed.Add(time.Second)
	if _, err := draft.Approve(later, 0, seen); !errors.Is(err, ErrReviewChanged) {
		t.Errorf("the dates became old: err = %v", err)
	}
	soon := people
	soon.CountedAt = reviewed.Add(-time.Hour)
	if _, err := draft.Approve(soon, 0, seen); err != nil {
		t.Errorf("only time passed: %v", err)
	}
}

func TestMaskAddress(t *testing.T) {
	for address, want := range map[string]string{
		"+905001234567":           "••• 4567",
		"0500":                    "•••",
		"":                        "•••",
		"ada.lovelace@example.co": "a•••@example.co",
		"şule@example.com":        "ş•••@example.com",
		"a@example.com":           "•••@example.com",
		"@example.com":            "•••@example.com",
		`"a@b"@example.com`:       `"•••@example.com`,
	} {
		if got := MaskAddress(address); got != want {
			t.Errorf("%s: got %s, want %s", address, got, want)
		}
	}
}
