package campaign

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// What the first AI gets of readTimeout and writeTimeout when another one can
// take over. The rest is enough for the mock AI, which answers from memory.
const (
	firstReadTimeout  = 20 * time.Second
	firstWriteTimeout = 45 * time.Second
)

var (
	// ErrRefused means that the AI doesn't want to do this. No other AI takes over,
	// because that would go around the refusal.
	ErrRefused = errors.New("the AI refused this brief")
	// ErrUnfinished means that the AI stopped before its answer was complete. It
	// counts as an invalid answer and not as a failed call.
	ErrUnfinished = errors.New("the answer stopped before it was complete, so keep it shorter")

	// errNotShown means that nobody is watching any more.
	errNotShown = errors.New("show the texts")
)

// Source is an AI that can read briefs and write texts.
type Source string

const (
	SourceMock   Source = "mock"
	SourceClaude Source = "claude"
)

// FallbackReason says why the mock AI did something instead of Claude.
type FallbackReason string

const (
	FallbackKeyRejected FallbackReason = "key_rejected"
	FallbackNoCredit    FallbackReason = "no_credit"
	FallbackBusy        FallbackReason = "busy"
	FallbackUnreachable FallbackReason = "unreachable"
	FallbackTooSlow     FallbackReason = "too_slow"
	FallbackFailed      FallbackReason = "failed"
)

// The marketer reads these. Nothing from the API's own answer is shown.
var fallbackMessages = map[FallbackReason]string{
	FallbackKeyRejected: "Anthropic key rejected, continuing with the mock AI.",
	FallbackNoCredit:    "No Anthropic credit left, continuing with the mock AI.",
	FallbackBusy:        "Claude is busy right now, continuing with the mock AI.",
	FallbackUnreachable: "Claude could not be reached, continuing with the mock AI.",
	FallbackTooSlow:     "Claude took too long, continuing with the mock AI.",
	FallbackFailed:      "Claude could not answer, continuing with the mock AI.",
}

// Explain describes the reason for the marketer. It is empty when there is none.
func (r FallbackReason) Explain() string {
	return fallbackMessages[r]
}

// CallError is a call to the AI that failed for a reason that has nothing to do
// with the brief.
type CallError struct {
	Reason FallbackReason
	Err    error
}

func (e *CallError) Error() string { return e.Err.Error() }
func (e *CallError) Unwrap() error { return e.Err }

// Author says which AI did something. Fallback is empty when it was the one that
// is asked first.
type Author struct {
	Source   Source
	Fallback FallbackReason
}

// chosen is the AI that is asked first, and the mock AI that takes over when a
// call to it fails. Every request starts with the first one again, so it is used
// as soon as it works.
type chosen[AI any] struct {
	first  AI
	source Source
	mock   *AI // Nil when nothing can take over.
}

// ask calls the first AI, then the mock AI if that failed. Both together get
// limit, and the first one gets firstLimit of it.
func ask[AI, Answer any](
	ctx context.Context, ai chosen[AI], limit, firstLimit time.Duration, call func(context.Context, AI) (Answer, error),
) (Answer, Author, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if ai.mock == nil {
		answer, err := call(ctx, ai.first)
		return answer, Author{Source: ai.source}, err
	}

	firstCtx, cancelFirst := context.WithTimeout(ctx, firstLimit)
	answer, err := call(firstCtx, ai.first)
	cancelFirst()
	// When ctx is over, the browser is gone and the answer is for nobody.
	if err == nil || ctx.Err() != nil || !isFailedCall(err) {
		return answer, Author{Source: ai.source}, err
	}
	reason := fallbackReason(err)
	slog.Warn("the mock AI takes over", "from", ai.source, "reason", reason, "error", err)
	answer, err = call(ctx, *ai.mock)
	return answer, Author{SourceMock, reason}, err
}

// isFailedCall is false for the errors that can be about the brief itself.
func isFailedCall(err error) bool {
	for _, other := range []error{ErrRefused, ErrInvalidOutput, errNotShown} {
		if errors.Is(err, other) {
			return false
		}
	}
	return true
}

func fallbackReason(err error) FallbackReason {
	if failed, ok := errors.AsType[*CallError](err); ok {
		return failed.Reason
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return FallbackTooSlow
	}
	return FallbackFailed
}
