package eval

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/llm"
	"insider-campaign/internal/segment"
	"insider-campaign/internal/store"
)

// parallel is how many briefs are tried at the same time. More would be faster,
// but could hit the rate limit of a new API key.
const parallel = 2

// AI is one that both reads briefs and writes texts.
type AI interface {
	campaign.SegmentAI
	campaign.TextAI
}

// NewAI returns the AI for one attempt. It reports the tokens of every call.
type NewAI func(report func(llm.Usage)) AI

// Attempt is what the AI made of a brief.
type Attempt struct {
	Brief Brief
	// Expected and Actual describe the audience, channels and unsupported parts.
	Expected, Actual string
	Texts            content.Texts
	// Problems is empty when the attempt passed.
	Problems []string
	// Failed is set when the AI gave no answer that could be compared.
	Failed bool

	ReadTime, WriteTime time.Duration
	Usage               llm.Usage
	// Retries is what was wrong with every first answer that had to be repeated.
	Retries []string
}

// Run tries every brief a number of times. The attempts are in the order of the
// briefs. It only returns an error when the evals themselves don't work, and then
// stops at once, because every further brief would cost money for no report.
func Run(ctx context.Context, db *store.Store, briefs []Brief, runs int, source campaign.Source, newAI NewAI) ([]Attempt, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	attempts := make([]Attempt, len(briefs)*runs)
	next := make(chan int)
	var workers sync.WaitGroup
	for range parallel {
		workers.Go(func() {
			for i := range next {
				if ctx.Err() != nil {
					continue
				}
				brief := briefs[i/runs]
				attempt, err := try(ctx, db, brief, source, newAI)
				if err != nil {
					stop(err)
					continue
				}
				attempts[i] = attempt
				slog.Info("brief done", "brief", brief.ID, "run", i%runs+1, "passed", len(attempt.Problems) == 0)
			}
		})
	}
	for i := range attempts {
		next <- i
	}
	close(next)
	workers.Wait()
	return attempts, context.Cause(ctx)
}

// try sends one brief through the app's own code, without the mock AI as a
// fallback. Its answers would count as Claude's.
func try(ctx context.Context, db *store.Store, brief Brief, source campaign.Source, newAI NewAI) (Attempt, error) {
	attempt := Attempt{Brief: brief}
	ai := &watchedAI{attempt: &attempt}
	ai.AI = newAI(func(usage llm.Usage) {
		attempt.Usage.Input += usage.Input
		attempt.Usage.Output += usage.Output
	})
	fail := func(err error) (Attempt, error) {
		if ctx.Err() != nil {
			return attempt, ctx.Err()
		}
		attempt.Failed = true
		attempt.Problems = append(attempt.Problems, err.Error())
		return attempt, nil
	}

	// A new one each time, because the app's cap on briefs per minute isn't tested here.
	begin := time.Now()
	attempt.Expected = describe(brief.rule, begin, brief.Channels, describeParts(brief.Unsupported))
	draft, err := campaign.NewDrafter(ai, source, db).Create(ctx, brief.Text)
	attempt.ReadTime = time.Since(begin)
	if none, ok := errors.AsType[*campaign.NoAudienceError](err); ok {
		attempt.Actual = describe(nil, time.Time{}, nil, describeUnsupported(none.Unsupported))
		if brief.rule != nil {
			attempt.Problems = append(attempt.Problems, "no audience was found")
		}
		attempt.Problems = append(attempt.Problems, gradeUnsupported(brief, none.Unsupported)...)
		return attempt, nil
	}
	if errors.Is(err, campaign.ErrAIFailed) {
		return fail(err)
	}
	if err != nil {
		return attempt, fmt.Errorf("brief %q: %w", brief.ID, err)
	}

	var unsupported []campaign.Unsupported
	for _, item := range draft.Unsupported {
		unsupported = append(unsupported, item.Unsupported)
	}
	attempt.Actual = describe(&draft.Rule, draft.AsOf, namedChannels(draft), describeUnsupported(unsupported))
	if brief.rule == nil {
		attempt.Problems = append(attempt.Problems, "found an audience where there is none")
		attempt.Problems = append(attempt.Problems, gradeUnsupported(brief, unsupported)...)
		return attempt, nil // Texts for the wrong people would only cost money.
	}
	want, err := db.ReadReach(ctx, *brief.rule, draft.AsOf)
	if err != nil {
		return attempt, fmt.Errorf("brief %q: %w", brief.ID, err)
	}
	got, err := db.ReadReach(ctx, draft.Rule, draft.AsOf)
	if err != nil {
		return attempt, fmt.Errorf("brief %q: %w", brief.ID, err)
	}
	attempt.Problems = append(attempt.Problems, gradePeople(want, got)...)
	attempt.Problems = append(attempt.Problems, gradeChannels(brief, draft)...)
	attempt.Problems = append(attempt.Problems, gradeUnsupported(brief, unsupported)...)

	// Both texts, like the page does for every new draft.
	begin = time.Now()
	_, err = campaign.NewWriter(ai, source, db).Write(ctx, draft.ID, []campaign.Channel{campaign.ChannelSMS, campaign.ChannelEmail}, nobody{})
	attempt.WriteTime = time.Since(begin)
	if errors.Is(err, campaign.ErrWriteFailed) {
		return fail(err)
	}
	if err != nil {
		return attempt, fmt.Errorf("brief %q: %w", brief.ID, err)
	}
	if ai.failed != nil {
		// The app keeps the first texts when only the second call fails.
		attempt.Failed = true
		attempt.Problems = append(attempt.Problems, "the second call for the texts failed: "+ai.failed.Error())
	}
	draft, audience, err := db.OpenCampaign(ctx, draft.ID)
	if err != nil {
		return attempt, fmt.Errorf("brief %q: %w", brief.ID, err)
	}
	attempt.Texts = draft.Texts
	attempt.Problems = append(attempt.Problems, gradeTexts(brief, draft, audience)...)
	return attempt, nil
}

// watchedAI notes why the app asks an AI again, and a call for texts that failed.
type watchedAI struct {
	AI
	attempt *Attempt
	failed  error
}

func (w *watchedAI) SuggestSegment(ctx context.Context, brief string, problems []string) ([]byte, error) {
	w.note("audience", problems)
	return w.AI.SuggestSegment(ctx, brief, problems)
}

func (w *watchedAI) WriteTexts(ctx context.Context, request campaign.TextRequest, send func([]byte) error) error {
	w.note("texts", request.Problems)
	stopped := false // By the app, because the answer is too large. That is no failed call.
	err := w.AI.WriteTexts(ctx, request, func(piece []byte) error {
		err := send(piece)
		stopped = stopped || err != nil
		return err
	})
	if err != nil && !stopped && !errors.Is(err, campaign.ErrUnfinished) {
		w.failed = err
	}
	return err
}

func (w *watchedAI) note(what string, problems []string) {
	if len(problems) > 0 {
		w.attempt.Retries = append(w.attempt.Retries, what+": "+strings.Join(problems, "; "))
	}
}

// nobody watches the texts while they are written.
type nobody struct{}

func (nobody) Start() error             { return nil }
func (nobody) Text(content.Piece) error { return nil }

func describe(rule *segment.Rule, asOf time.Time, channels []campaign.Channel, unsupported string) string {
	if unsupported == "" {
		unsupported = "nothing"
	}
	if rule == nil {
		return "No audience. Reported: " + unsupported
	}
	return fmt.Sprintf("%s. Channels: %s. Reported: %s", strings.Join(rule.Describe(asOf), ", "), listChannels(channels), unsupported)
}

func describeUnsupported(unsupported []campaign.Unsupported) string {
	parts := make([]Part, len(unsupported))
	for i, u := range unsupported {
		parts[i] = Part{u.Text, []campaign.Reason{u.Reason}}
	}
	return describeParts(parts)
}
