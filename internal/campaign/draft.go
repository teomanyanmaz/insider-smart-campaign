package campaign

import (
	"context"
	"errors"
	"fmt"
	"time"

	"insider-campaign/internal/segment"
)

// readTimeout covers both attempts, so that hanging calls can't keep other
// briefs waiting for long.
const readTimeout = 30 * time.Second

var (
	// ErrAIFailed means the AI gave no usable answer, whatever the reason.
	ErrAIFailed = errors.New("the AI could not read the brief")
	// ErrNotFound means there is no such campaign, or no such item in it.
	ErrNotFound = errors.New("campaign or item not found")
	// ErrUnusable means a stored campaign no longer passes the checks.
	ErrUnusable = errors.New("the stored campaign is not valid")
)

// NoAudienceError means the brief gives no usable audience, so nothing was saved.
type NoAudienceError struct {
	Unsupported []Unsupported
}

func (e *NoAudienceError) Error() string {
	if len(e.Unsupported) == 0 {
		return "the brief doesn't say who to reach"
	}
	return "the brief has no audience that can be used"
}

// Source is the AI that read a brief.
type Source string

const (
	SourceMock   Source = "mock"
	SourceClaude Source = "claude"
)

// Status is how far a campaign is.
type Status string

// StatusDraft is a campaign that waits for approval.
const StatusDraft Status = "draft"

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
	// ChannelsFromBrief is false when the brief named none and got the default.
	ChannelsFromBrief bool
	Unsupported       []Item
	Source            Source
}

// Draft is a saved campaign.
type Draft struct {
	NewDraft
	ID        int64
	Status    Status
	Version   int // Goes up with every change.
	CreatedAt time.Time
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
	ai     SegmentAI
	source Source
	store  DraftStore
	limit  briefLimit
}

// NewDrafter returns a Drafter that reads briefs with ai.
func NewDrafter(ai SegmentAI, source Source, store DraftStore) *Drafter {
	return &Drafter{ai: ai, source: source, store: store}
}

// Create reads a brief and saves a draft. It returns ErrEmptyBrief,
// ErrBriefTooLong, a *LimitError, ErrAIFailed or a *NoAudienceError when it
// can't, and then nothing is saved.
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
	suggestion, err := d.suggest(ctx, brief)
	if err != nil {
		return Draft{}, fmt.Errorf("%w: %w", ErrAIFailed, err)
	}
	if suggestion.Rule == nil {
		return Draft{}, &NoAudienceError{suggestion.Unsupported}
	}

	draft := NewDraft{
		Brief:             brief,
		AsOf:              asOf,
		Rule:              *suggestion.Rule,
		Channels:          suggestion.Channels,
		ChannelsFromBrief: len(suggestion.Channels) > 0,
		Source:            d.source,
	}
	if !draft.ChannelsFromBrief {
		draft.Channels = []Channel{ChannelEmail}
	}
	for _, unsupported := range suggestion.Unsupported {
		draft.Unsupported = append(draft.Unsupported, Item{Unsupported: unsupported})
	}
	return d.store.SaveDraft(ctx, draft)
}

func (d *Drafter) suggest(ctx context.Context, brief string) (Suggestion, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return Suggest(ctx, d.ai, brief)
}
