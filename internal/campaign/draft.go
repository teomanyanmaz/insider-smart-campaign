package campaign

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"insider-campaign/internal/content"
	"insider-campaign/internal/segment"
)

// readTimeout covers both attempts and the fallback, so that hanging calls can't
// keep other briefs waiting for long.
const readTimeout = 30 * time.Second

var (
	// ErrAIFailed means the AI gave no usable answer, whatever the reason.
	ErrAIFailed = errors.New("the AI could not read the brief")
	// ErrNotFound means there is no such campaign, or no such item in it.
	ErrNotFound = errors.New("campaign or item not found")
	// ErrChanged means the campaign is not the one the marketer was looking at.
	ErrChanged = errors.New("the campaign was changed in the meantime")
	// ErrApproved means the campaign can't be changed any more.
	ErrApproved = errors.New("this campaign is already approved")
	// ErrInvalidChannels means no channel, an unknown one or one named twice.
	ErrInvalidChannels = errors.New("choose SMS, email or both")
	// ErrUnusable means a stored campaign no longer passes the checks.
	ErrUnusable = errors.New("the stored campaign is not valid")
)

// NoAudienceError means the brief gives no usable audience, so nothing was saved.
type NoAudienceError struct {
	Unsupported []Unsupported
	// Fallback is why the mock AI read the brief. It matters here too, because
	// Claude may have understood it.
	Fallback FallbackReason
}

func (e *NoAudienceError) Error() string {
	if len(e.Unsupported) == 0 {
		return "the brief doesn't say who to reach"
	}
	return "the brief has no audience that can be used"
}

// ChannelsSource says who chose the channels of a campaign.
type ChannelsSource string

const (
	ChannelsFromBrief ChannelsSource = "brief"
	// ChannelsDefault means the brief named none.
	ChannelsDefault  ChannelsSource = "default"
	ChannelsMarketer ChannelsSource = "marketer"
)

// Status is how far a campaign is.
type Status string

const (
	// StatusDraft is a campaign that waits for approval. Only drafts can be changed.
	StatusDraft    Status = "draft"
	StatusApproved Status = "approved"
)

// Item is an unsupported part of the brief and what the marketer chose.
type Item struct {
	Unsupported
	Ignored bool // "Continue without this".
}

// NewDraft is what a brief was turned into, before it is saved.
type NewDraft struct {
	Brief string
	// AsOf is where the date windows of the rule count back from.
	AsOf     time.Time
	Rule     segment.Rule
	Channels []Channel
	// ChannelsSource says who chose the channels.
	ChannelsSource ChannelsSource
	Unsupported    []Item
	// Source is the AI that read the brief, and Fallback why it wasn't Claude.
	Source   Source
	Fallback FallbackReason
}

// Draft is a saved campaign.
type Draft struct {
	NewDraft
	ID        int64
	Status    Status
	Version   int // Goes up with every change.
	CreatedAt time.Time
	// RuleEdited means that the marketer changed the rule that the AI chose.
	RuleEdited bool
	Texts      content.Texts // Empty until they are written.
	// TextsBy is the AI that wrote the texts. Empty when no AI did.
	TextsBy Author
}

// Problems is everything wrong with the texts of the selected channels, except
// for their lengths. Those depend on who receives them.
func (d Draft) Problems() []content.Problem {
	// A removed channel keeps its text, but that must not block approval.
	sent := d.Texts
	if !slices.Contains(d.Channels, ChannelSMS) {
		sent.SMS = ""
	}
	if !slices.Contains(d.Channels, ChannelEmail) {
		sent.Email = content.Email{}
	}
	problems := content.Check(sent, d.Brief)
	if slices.Contains(d.Channels, ChannelSMS) && !d.Texts.HasSMS() {
		problems = append(problems, content.Problem{Field: content.FieldSMS, Message: "There is no SMS text yet."})
	}
	if slices.Contains(d.Channels, ChannelEmail) && !d.Texts.HasEmail() {
		problems = append(problems, content.Problem{Field: content.FieldBody, Message: "There is no email text yet."})
	}
	return problems
}

// OrderChannels checks a choice of channels and puts them in a fixed order, so
// that the same choice is always stored the same way.
func OrderChannels(chosen []Channel) ([]Channel, error) {
	var ordered []Channel
	for _, channel := range []Channel{ChannelSMS, ChannelEmail} {
		if slices.Contains(chosen, channel) {
			ordered = append(ordered, channel)
		}
	}
	if len(ordered) == 0 || len(ordered) != len(chosen) {
		return nil, ErrInvalidChannels
	}
	return ordered, nil
}

// DraftStore saves drafts. The interface keeps this package independent of the
// database, which needs the types above.
type DraftStore interface {
	Now(ctx context.Context) (time.Time, error)
	SaveDraft(ctx context.Context, draft NewDraft) (Draft, error)
}

// Drafter turns briefs into drafts. The brief limit only works if the whole app
// shares one Drafter.
type Drafter struct {
	ai    chosen[SegmentAI]
	store DraftStore
	limit callLimit
}

// NewDrafter returns a Drafter that reads briefs with ai.
func NewDrafter(ai SegmentAI, source Source, store DraftStore) *Drafter {
	return &Drafter{ai: chosen[SegmentAI]{first: ai, source: source}, store: store}
}

// WithFallback lets the mock AI take over when a call to the first AI fails.
func (d *Drafter) WithFallback(mock SegmentAI) *Drafter {
	d.ai.mock = &mock
	return d
}

// Create reads a brief and saves a draft. It returns ErrEmptyBrief,
// ErrBriefTooLong, a *LimitError, ErrAIFailed or a *NoAudienceError when it
// can't, and then nothing is saved. ErrAIFailed comes with ErrRefused when the
// AI refused the brief.
func (d *Drafter) Create(ctx context.Context, rawBrief string) (Draft, error) {
	brief, err := CleanBrief(rawBrief)
	if err != nil {
		return Draft{}, err
	}
	finish, err := d.limit.start()
	if err != nil {
		return Draft{}, err
	}
	defer finish()

	// Read before the AI is called, so that "today" is the day of the brief
	// even if the answer comes after midnight.
	asOf, err := d.store.Now(ctx)
	if err != nil {
		return Draft{}, err
	}
	suggestion, by, err := ask(ctx, d.ai, readTimeout, FirstReadTimeout,
		func(ctx context.Context, ai SegmentAI) (Suggestion, error) { return Suggest(ctx, ai, brief) })
	if err != nil {
		return Draft{}, fmt.Errorf("%w: %w", ErrAIFailed, err)
	}
	if suggestion.Rule == nil {
		return Draft{}, &NoAudienceError{suggestion.Unsupported, by.Fallback}
	}

	draft := NewDraft{
		Brief:          brief,
		AsOf:           asOf,
		Rule:           *suggestion.Rule,
		Channels:       suggestion.Channels,
		ChannelsSource: ChannelsFromBrief,
		Source:         by.Source,
		Fallback:       by.Fallback,
	}
	if len(draft.Channels) == 0 {
		draft.Channels, draft.ChannelsSource = []Channel{ChannelEmail}, ChannelsDefault
	}
	for _, unsupported := range suggestion.Unsupported {
		draft.Unsupported = append(draft.Unsupported, Item{Unsupported: unsupported})
	}
	return d.store.SaveDraft(ctx, draft)
}
