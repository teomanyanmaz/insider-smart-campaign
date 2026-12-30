package campaign

import (
	"slices"
	"strings"
	"testing"
	"time"

	"insider-campaign/internal/content"
)

var reviewed = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

// readyDraft has nothing to fix.
func readyDraft(channels ...Channel) Draft {
	return Draft{NewDraft: NewDraft{Brief: brief, AsOf: reviewed.Add(-time.Hour), Channels: channels}, ID: 7, Status: StatusDraft, Version: 1, Texts: written}
}

// reachOf is these people in an app with a hundred users.
func reachOf(people ...Person) Reach {
	return Reach{CountedAt: reviewed, TotalUsers: 100, People: people}
}

func person(id int64, change func(*Person)) Person {
	p := Person{UserID: id, FirstName: "Can", Phone: "+90", Email: "c@example.com"}
	if change != nil {
		change(&p)
	}
	return p
}

func noPhone(p *Person) { p.Phone = "" }
func noEmail(p *Person) { p.Email = "" }

func infoTexts(r Review) []string {
	var all []string
	for _, info := range r.Infos {
		all = append(all, info.Message)
	}
	return all
}

func TestReviewBlocksAndInforms(t *testing.T) {
	const (
		onlyEmail = "The SMS channel has 0 recipients, so only emails will be sent."
		onlySMS   = "The email channel has 0 recipients, so only SMS will be sent."
		nobody    = "Nobody in the audience can be reached on the selected channels."
	)
	sms, email := []Channel{ChannelSMS}, []Channel{ChannelEmail}
	everyone := reachOf(person(1, nil), person(2, noPhone), person(3, noEmail))
	open := func(ignored ...bool) func(*Draft) {
		return func(d *Draft) {
			for _, i := range ignored {
				d.Unsupported = append(d.Unsupported, Item{Unsupported{"kadın", ReasonUnknownField}, i})
			}
		}
	}
	for _, tt := range []struct {
		name            string
		channels        []Channel
		change          func(*Draft)
		reach           Reach
		blockers, infos []string
		sms, email      int
	}{
		{name: "both channels", channels: both, reach: everyone, sms: 2, email: 2},
		{name: "only the selected channel counts", channels: email, reach: everyone, email: 2},
		{name: "channels in the order of the AI", channels: []Channel{ChannelEmail, ChannelSMS}, reach: everyone, sms: 2, email: 2},
		{name: "one open part", channels: email, change: open(true, false), reach: everyone, email: 2,
			blockers: []string{"1 part of the brief can't be used. Edit the brief, or continue without it."}},
		{name: "two open parts", channels: email, change: open(false, false), reach: everyone, email: 2,
			blockers: []string{"2 parts of the brief can't be used. Edit the brief, or continue without them."}},
		{name: "every part continued without", channels: email, change: open(true, true), reach: everyone, email: 2},

		{name: "nobody matches", channels: both, reach: reachOf(),
			blockers: []string{"No users match, so nobody would get this campaign."}},
		{name: "nobody can be reached", channels: both, blockers: []string{nobody},
			reach: reachOf(person(1, func(p *Person) { p.Phone, p.Email = "", "" }))},
		{name: "the only channel reaches nobody", channels: sms, reach: reachOf(person(1, noPhone)), blockers: []string{nobody}},
		{name: "nobody matches and there is no text", channels: both, reach: reachOf(), change: func(d *Draft) { d.Texts = content.Texts{} },
			blockers: []string{"No users match, so nobody would get this campaign."}},
		{name: "the only channel reaches nobody and has no text", channels: sms, reach: reachOf(person(1, noPhone)), blockers: []string{nobody},
			change: func(d *Draft) { d.Texts.SMS = "" }},
		{name: "SMS reaches nobody", channels: both, reach: reachOf(person(1, noPhone)), infos: []string{onlyEmail}, email: 1},
		{name: "email reaches nobody", channels: both, reach: reachOf(person(1, noEmail)), infos: []string{onlySMS}, sms: 1},
		{name: "SMS reaches nobody and has no text", channels: both, reach: reachOf(person(1, noPhone)), infos: []string{onlyEmail}, email: 1,
			change: func(d *Draft) { d.Texts.SMS = "" }},
		{name: "SMS reaches nobody and has a new link", channels: both, reach: reachOf(person(1, noPhone)), infos: []string{onlyEmail}, email: 1,
			change: func(d *Draft) { d.Texts.SMS = "evil.com" }},
		{name: "SMS reaches nobody, but the email is wrong", channels: both, reach: reachOf(person(1, noPhone)), infos: []string{onlyEmail}, email: 1,
			change:   func(d *Draft) { d.Texts.Email = content.Email{} },
			blockers: []string{"Email text: There is no email text yet."}},

		{name: "missing text", channels: both, reach: everyone, sms: 2, email: 2,
			change:   func(d *Draft) { d.Texts.SMS = "" },
			blockers: []string{"SMS: There is no SMS text yet."}},
		{name: "missing text of a channel that isn't selected", channels: email, reach: everyone, email: 2,
			change: func(d *Draft) { d.Texts.SMS = "" }},
		{name: "unknown variable", channels: email, reach: everyone, email: 2,
			change:   func(d *Draft) { d.Texts.Email.Subject = "{{city}}" },
			blockers: []string{"Subject: “{{city}}” is not a variable. Only {{first_name}} can be used."}},
		{name: "new link", channels: sms, reach: everyone, sms: 2,
			change:   func(d *Draft) { d.Texts.SMS = "%s evil.com" },
			blockers: []string{"SMS: “evil.com” looks like a link that is not in the brief. Remove it, or add a space if it isn’t a link."}},
		{name: "no replacement for a missing name", channels: sms, reach: everyone, sms: 2,
			change:   func(d *Draft) { d.Texts.Fallback = "" },
			blockers: []string{"Replacement for a missing first name: Write what users without a first name should see."}},
		{name: "a new percentage only informs", channels: sms, reach: everyone, sms: 2,
			change: func(d *Draft) { d.Texts.SMS = "%97 indirim" },
			infos:  []string{"SMS: 97% is not in the brief. Check that it is right."}},
	} {
		draft := readyDraft(tt.channels...)
		if tt.change != nil {
			tt.change(&draft)
		}
		got := draft.Review(tt.reach, 0)
		if !slices.Equal(got.Blockers, tt.blockers) || !slices.Equal(infoTexts(got), tt.infos) {
			t.Errorf("%s: blockers %q, infos %q\nwant %q, %q", tt.name, got.Blockers, infoTexts(got), tt.blockers, tt.infos)
		}
		if got.SMS != tt.sms || got.Email != tt.email || got.Messages() != tt.sms+tt.email {
			t.Errorf("%s: %d SMS and %d emails, want %d and %d", tt.name, got.SMS, got.Email, tt.sms, tt.email)
		}
	}
}

func TestReviewBlocksTextsOverTheLimit(t *testing.T) {
	people := reachOf(
		person(1, nil),
		person(2, func(p *Person) { p.FirstName = "Şule" }),
		person(3, func(p *Person) { p.FirstName, p.Phone = "Abdurrahman", "" }), // Only gets the email.
	)
	text := func(n int) string { return content.Variable + strings.Repeat("ş", n-len([]rune("Şule"))) }
	for _, tt := range []struct {
		name         string
		sms, subject string
		channels     []Channel
		want         []string
	}{
		{"160 and 73 characters", text(160), text(73), both, nil},
		{"161 characters for one", text(161), "Konu", both, []string{"1 of 2 recipients would get an SMS over 160 characters. The longest has 161."}},
		{"162 characters for both", text(162), "Konu", both, []string{"2 of 2 recipients would get an SMS over 160 characters. The longest has 162."}},
		{"81 characters for the longest name", "SMS", text(74), both, []string{"1 of 3 recipients would get a subject over 80 characters. The longest has 81."}},
		{"a channel that isn't selected", text(161), "Konu", []Channel{ChannelEmail}, nil},
	} {
		draft := readyDraft(tt.channels...)
		draft.Texts.SMS, draft.Texts.Email.Subject = tt.sms, tt.subject
		if got := draft.Review(people, 0); !slices.Equal(got.Blockers, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got.Blockers, tt.want)
		}
	}
}

func TestMoreThanHalfOfAllUsersIsBroad(t *testing.T) {
	people := func(n int) []Person {
		var all []Person
		for i := range n {
			// Matched users count, also when they can't be reached.
			all = append(all, Person{UserID: int64(i + 1)})
		}
		return all
	}
	for _, tt := range []struct {
		matched, total int
		want           bool
	}{{50, 100, false}, {51, 100, true}, {100, 100, true}, {1, 3, false}, {2, 3, true}, {0, 0, false}} {
		got := readyDraft(ChannelEmail).Review(Reach{CountedAt: reviewed, TotalUsers: tt.total, People: people(tt.matched)}, 0)
		if got.Broad != tt.want {
			t.Errorf("%d of %d: broad = %v", tt.matched, tt.total, got.Broad)
		}
	}
}

func TestReviewMentionsOldDatesAndTheSameBrief(t *testing.T) {
	draft := readyDraft(ChannelEmail)
	for _, tt := range []struct {
		age  time.Duration
		want bool
	}{{24 * time.Hour, false}, {24*time.Hour + time.Second, true}} {
		draft.AsOf = reviewed.Add(-tt.age)
		got := draft.Review(reachOf(person(1, nil)), 0)
		if len(got.Blockers) > 0 || (len(got.Infos) == 1) != tt.want || tt.want && !strings.Contains(got.Infos[0].Message, "24 hours") {
			t.Errorf("%v old: blockers %q, infos %q", tt.age, got.Blockers, infoTexts(got))
		}
	}
	got := readyDraft(ChannelEmail).Review(reachOf(person(1, nil)), 12)
	if len(got.Blockers) > 0 || len(got.Infos) != 1 || got.Infos[0].CampaignID != 12 {
		t.Errorf("same brief: blockers %q, infos %+v", got.Blockers, got.Infos)
	}
}

// Texts for the old audience can still fit, so this never blocks.
func TestReviewMentionsAnEditedAudience(t *testing.T) {
	const info = "You changed the audience. Check that the texts still fit, for example if they mention a cart."
	onlySMS := content.Texts{SMS: "Merhaba"}
	for _, tt := range []struct {
		name     string
		edited   bool
		texts    content.Texts
		channels []Channel
		reach    Reach
		want     bool
	}{
		{"edited", true, written, both, reachOf(person(1, nil)), true},
		{"not edited", false, written, both, reachOf(person(1, nil)), false},
		{"no text yet", true, content.Texts{}, both, reachOf(person(1, nil)), false},
		{"only one text", true, onlySMS, both, reachOf(person(1, nil)), true},
		{"a text that isn't selected", true, onlySMS, []Channel{ChannelEmail}, reachOf(person(1, nil)), false},
		{"a text that nobody gets", true, onlySMS, both, reachOf(person(1, noPhone)), false},
		{"nobody matches", true, written, both, reachOf(), false},
	} {
		draft := readyDraft(tt.channels...)
		draft.Texts, draft.RuleEdited = tt.texts, tt.edited
		got := draft.Review(tt.reach, 0)
		if slices.Contains(infoTexts(got), info) != tt.want || slices.Contains(got.Blockers, info) {
			t.Errorf("%s: infos %q, blockers %q", tt.name, infoTexts(got), got.Blockers)
		}
	}
}

func TestFingerprint(t *testing.T) {
	base := []Person{person(1, nil), person(2, nil)}
	first := func(change func(*Person)) []Person { return []Person{person(1, change), person(2, nil)} }
	for _, tt := range []struct {
		name       string
		people     []Person
		sms, email bool // Whether the fingerprint of that channel changes.
	}{
		{"nothing", base, false, false},
		{"another person", []Person{person(1, nil), person(3, nil)}, true, true},
		{"one person less", base[:1], true, true},
		{"SMS consent withdrawn", first(noPhone), true, false},
		{"another email address", first(func(p *Person) { p.Email = "d@example.com" }), false, true},
		{"another name", first(func(p *Person) { p.FirstName = "Ece" }), true, true},
		{"someone who can't be reached", append(slices.Clone(base), Person{UserID: 9, FirstName: "Ali"}), false, false},
	} {
		changed := func(channels ...Channel) bool {
			return reachOf(tt.people...).fingerprint(channels) != reachOf(base...).fingerprint(channels)
		}
		if changed(ChannelSMS) != tt.sms || changed(ChannelEmail) != tt.email || changed(both...) != (tt.sms || tt.email) {
			t.Errorf("%s: SMS %v, email %v, both %v", tt.name, changed(ChannelSMS), changed(ChannelEmail), changed(both...))
		}
	}

	reach := reachOf(base...)
	if reach.fingerprint([]Channel{ChannelEmail, ChannelSMS}) != reach.fingerprint(both) {
		t.Error("the order of the channels must not matter")
	}
	if reach.fingerprint(both) == reach.fingerprint([]Channel{ChannelSMS}) {
		t.Error("the same fingerprint for other channels")
	}
	// A name must not be able to imitate the next line.
	one := []Person{{UserID: 1, Phone: "1", FirstName: "a\"\nsms 2 \"2\" \"b"}}
	two := []Person{{UserID: 1, Phone: "1", FirstName: "a"}, {UserID: 2, Phone: "2", FirstName: "b"}}
	if reachOf(one...).fingerprint(both) == reachOf(two...).fingerprint(both) {
		t.Error("a name imitates another person")
	}
}
