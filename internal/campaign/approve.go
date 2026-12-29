package campaign

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"insider-campaign/internal/content"
)

var (
	// ErrReviewChanged means the review on the page is no longer true, because
	// the people in the audience or something worth knowing changed.
	ErrReviewChanged = errors.New("the audience or a warning changed in the meantime, check the campaign again")
	// ErrNotApproved means that a draft has nothing to send yet.
	ErrNotApproved = errors.New("this campaign is not approved yet")
	// ErrNotConfirmed means a broad audience without the right number of messages.
	ErrNotConfirmed = errors.New("this reaches more than half of all users, type the number of messages to approve it")
)

// BlockedError means that the draft can't be approved as it is.
type BlockedError struct {
	Blockers []string
}

func (e *BlockedError) Error() string { return "this campaign can't be approved yet" }

// Approval is what the marketer saw when approving.
type Approval struct {
	Version     int32
	Fingerprint string // Of the review.
	// Confirmed is the number of messages the marketer typed, or nil.
	Confirmed *int
}

// Message is one text for one person on one channel, as it will be sent.
type Message struct {
	UserID        int64
	Channel       Channel
	Address       string
	Subject, Body string // An SMS has no subject.
}

// Approve checks that a draft is still what the marketer saw and that nothing
// blocks it, and returns its messages. The caller must keep the draft from
// changing until they are saved.
func (d Draft) Approve(reach Reach, sameBrief int64, approval Approval) ([]Message, error) {
	if d.Version != int(approval.Version) {
		return nil, ErrChanged
	}
	// The checks only work on clean texts. Saving cleans them, but the stored
	// ones may be older than the rules for it.
	if cleaned, err := d.Texts.Clean(); err != nil || cleaned != d.Texts {
		return nil, fmt.Errorf("%w: the texts are not clean", ErrUnusable)
	}
	review := d.Review(reach, sameBrief)
	switch {
	case review.Fingerprint != approval.Fingerprint:
		return nil, ErrReviewChanged
	case len(review.Blockers) > 0:
		return nil, &BlockedError{review.Blockers}
	case review.Broad && (approval.Confirmed == nil || *approval.Confirmed != review.Messages()):
		return nil, ErrNotConfirmed
	}

	messages := make([]Message, 0, review.Messages())
	for _, p := range reach.People {
		fill := func(text string) string { return content.Fill(text, p.FirstName, d.Texts.Fallback) }
		if p.Phone != "" && slices.Contains(d.Channels, ChannelSMS) {
			messages = append(messages, Message{UserID: p.UserID, Channel: ChannelSMS, Address: p.Phone, Body: fill(d.Texts.SMS)})
		}
		if p.Email != "" && slices.Contains(d.Channels, ChannelEmail) {
			messages = append(messages, Message{p.UserID, ChannelEmail, p.Email, fill(d.Texts.Email.Subject), fill(d.Texts.Email.Body)})
		}
	}
	return messages, nil
}

// MaskAddress hides most of an address. The page only has to tell people apart.
func MaskAddress(address string) string {
	const hidden = "•••"
	if at := strings.LastIndex(address, "@"); at >= 0 {
		_, first := utf8.DecodeRuneInString(address)
		if at <= first { // One letter would be the whole name.
			return hidden + address[at:]
		}
		return address[:first] + hidden + address[at:]
	}
	number := []rune(address)
	if len(number) < 10 { // Too short to show a part of it.
		return hidden
	}
	return hidden + " " + string(number[len(number)-4:])
}
