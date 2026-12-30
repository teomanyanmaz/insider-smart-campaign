package campaign

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"insider-campaign/internal/content"
)

const (
	// broadPercent of all users is the most that can be reached without typing
	// the number of messages.
	broadPercent = 50
	// oldAfter is when the marketer is told that the dates are old.
	oldAfter = 24 * time.Hour
)

// Person is someone who matches the rule. Phone and Email are empty when that
// channel can't reach them, also when they have an address but gave no consent.
type Person struct {
	UserID                  int64
	FirstName, Phone, Email string
}

// Reach is everyone who matches a rule at one moment. All numbers and messages
// of a campaign come from the same Reach, so they can't disagree.
type Reach struct {
	CountedAt  time.Time // By the database clock.
	TotalUsers int
	People     []Person // Ordered by user, so that the fingerprint is stable.
}

func (p Person) address(channel Channel) string {
	if channel == ChannelSMS {
		return p.Phone
	}
	return p.Email
}

// Count is how many people a channel can reach.
func (r Reach) Count(channel Channel) int {
	n := 0
	for _, p := range r.People {
		if p.address(channel) != "" {
			n++
		}
	}
	return n
}

// Names returns the different first names of everyone who can be reached.
func (r Reach) Names() []content.Name {
	byName := map[string]content.Name{}
	for _, p := range r.People {
		if p.Phone == "" && p.Email == "" {
			continue
		}
		name := byName[p.FirstName]
		name.FirstName = p.FirstName
		if p.Phone != "" {
			name.SMS++
		}
		if p.Email != "" {
			name.Email++
		}
		byName[p.FirstName] = name
	}
	names := make([]content.Name, 0, len(byName))
	for _, name := range byName {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b content.Name) int { return cmp.Compare(a.FirstName, b.FirstName) })
	return names
}

// fingerprint is equal when the same people get a message on these channels, at
// the same address and with the same name. Counts can't show that, because one
// person can leave while another one joins.
func (r Reach) fingerprint(channels []Channel) string {
	hash := sha256.New()
	for _, p := range r.People {
		for _, channel := range []Channel{ChannelSMS, ChannelEmail} {
			if address := p.address(channel); address != "" && slices.Contains(channels, channel) {
				// Quoted, so that a name can't look like the next field.
				fmt.Fprintf(hash, "%s %d %q %q\n", channel, p.UserID, address, p.FirstName)
			}
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// Review is what the marketer has to know before approving. The approval makes
// the same review again, so the page and the approval can't disagree.
type Review struct {
	// Fingerprint changes with the people, the infos and Broad. So an approval
	// can't miss a warning that came up after the page was opened.
	Fingerprint string
	SMS, Email  int // Messages, so 0 for a channel that isn't selected.
	// Broad means that the marketer must type the number of messages.
	Broad bool
	// Problems of the texts that will be sent. Those that aren't warnings are
	// also in Blockers.
	Problems []content.Problem
	Blockers []string
	Infos    []Info
}

// Messages is how many messages the campaign sends.
func (r Review) Messages() int { return r.SMS + r.Email }

// Info is good to know, but doesn't block the approval.
type Info struct {
	Message string
	// CampaignID is the campaign it is about, if that is another one.
	CampaignID int64
}

var fieldNames = map[content.Field]string{
	content.FieldSMS:      "SMS",
	content.FieldSubject:  "Subject",
	content.FieldBody:     "Email text",
	content.FieldFallback: "Replacement for a missing first name",
}

// Review checks a draft. sameBrief is another campaign with this brief that was
// approved recently, or 0.
func (d Draft) Review(reach Reach, sameBrief int64) Review {
	var review Review
	block := func(format string, args ...any) {
		review.Blockers = append(review.Blockers, fmt.Sprintf(format, args...))
	}
	inform := func(message string) { review.Infos = append(review.Infos, Info{Message: message}) }

	sms, email := slices.Contains(d.Channels, ChannelSMS), slices.Contains(d.Channels, ChannelEmail)
	if sms {
		review.SMS = reach.Count(ChannelSMS)
	}
	if email {
		review.Email = reach.Count(ChannelEmail)
	}

	open := 0
	for _, item := range d.Unsupported {
		if !item.Ignored {
			open++
		}
	}
	switch {
	case open == 1:
		block("1 part of the brief can't be used. Edit the brief, or continue without it.")
	case open > 1:
		block("%d parts of the brief can't be used. Edit the brief, or continue without them.", open)
	}

	// Nobody would get the text of a channel without recipients, so it can't be wrong.
	toSend := d
	switch {
	case len(reach.People) == 0:
		toSend.Channels = nil
		block("No users match, so nobody would get this campaign.")
	case review.Messages() == 0:
		toSend.Channels = nil
		block("Nobody in the audience can be reached on the selected channels.")
	case sms && review.SMS == 0:
		toSend.Channels = []Channel{ChannelEmail}
		inform("The SMS channel has 0 recipients, so only emails will be sent.")
	case email && review.Email == 0:
		toSend.Channels = []Channel{ChannelSMS}
		inform("The email channel has 0 recipients, so only SMS will be sent.")
	}

	review.Problems = toSend.Problems()
	for _, problem := range review.Problems {
		message := fieldNames[problem.Field] + ": " + problem.Message
		if problem.Warning {
			inform(message)
		} else {
			block("%s", message)
		}
	}
	sendsText := slices.Contains(toSend.Channels, ChannelSMS) && d.Texts.HasSMS() ||
		slices.Contains(toSend.Channels, ChannelEmail) && d.Texts.HasEmail()
	if d.RuleEdited && sendsText {
		inform("You changed the audience. Check that the texts still fit, for example if they mention a cart.")
	}
	smsLength, subjectLength := d.Texts.Measure(reach.Names())
	for _, part := range []struct {
		name     string
		selected bool
		length   content.Length
	}{{"an SMS", sms, smsLength}, {"a subject", email, subjectLength}} {
		if part.selected && part.length.TooLong > 0 {
			block("%d of %d recipients would get %s over %d characters. The longest has %d.", part.length.TooLong,
				part.length.Recipients, part.name, part.length.Limit, utf8.RuneCountInString(part.length.Longest))
		}
	}

	review.Broad = len(reach.People)*100 > reach.TotalUsers*broadPercent
	if reach.CountedAt.Sub(d.AsOf) > oldAfter {
		inform("The dates count from more than 24 hours ago, so newer customers and carts are not included. " +
			"For newer dates, make a new draft with “Edit brief”. Your edits to the audience and the texts are not copied to it.")
	}
	if sameBrief != 0 {
		review.Infos = append(review.Infos, Info{"The same brief was already approved in the last 7 days.", sameBrief})
	}
	shown := sha256.Sum256(fmt.Appendf(nil, "%s %t %#v", reach.fingerprint(d.Channels), review.Broad, review.Infos))
	review.Fingerprint = hex.EncodeToString(shown[:])
	return review
}
