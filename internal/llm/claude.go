package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"insider-campaign/internal/campaign"
)

// ClaudeModel is fast and good enough for this small task. The evals show if it
// still is.
const ClaudeModel = "claude-sonnet-5-6"

const (
	// claudeMaxTokens limits what one answer can cost. Thinking counts too, so it
	// is more than twice what a long answer needs.
	claudeMaxTokens = 4096

	// Longer waits would use up the time that the marketer spends waiting.
	claudeRetryWait  = time.Second
	claudeMaxWaiting = 3 * time.Second
)

// Claude reads briefs and writes texts with the Claude API. Its answers are
// untrusted and are checked by the caller.
type Claude struct {
	client    anthropic.Client
	retryWait time.Duration // A field so that a test does not have to wait for it.
	use       func(Usage)
}

// Usage is how many tokens a request cost. Thinking is part of the output.
type Usage struct {
	Input, Output int64
}

// WithUsage reports the tokens of every request, also of those that failed after
// the answer had started.
func (c Claude) WithUsage(report func(Usage)) Claude {
	c.use = report
	return c
}

// NewClaude returns a client that uses this key and nothing from the environment,
// so that no other key is billed by accident.
func NewClaude(key string, options ...option.RequestOption) Claude {
	return Claude{
		client: anthropic.NewClient(append([]option.RequestOption{
			option.WithoutEnvironmentDefaults(),
			option.WithoutOpenTelemetry(), // The briefs stay between us and the API.
			option.WithAPIKey(key),
			option.WithMaxRetries(0), // Repeating is decided in this file.
		}, options...)...),
		retryWait: claudeRetryWait,
		use:       func(Usage) {},
	}
}

// SuggestSegment asks Claude for the audience of a brief.
func (c Claude) SuggestSegment(ctx context.Context, brief string, problems []string) ([]byte, error) {
	params, err := claudeParams(segmentPrompt, segmentSchema, segmentInput{Brief: brief, Problems: problems})
	if err != nil {
		return nil, err
	}
	var answer []byte
	err = c.repeat(ctx, func() (bool, error) {
		answer = nil
		return true, c.stream(ctx, params, func(piece []byte) error {
			answer = append(answer, piece...)
			return nil
		})
	})
	return answer, err
}

// WriteTexts asks Claude for the texts and hands them over while they arrive.
func (c Claude) WriteTexts(ctx context.Context, request campaign.TextRequest, send func([]byte) error) error {
	params, err := claudeParams(textPrompt, textSchema(request.Wanted), newTextInput(request))
	if err != nil {
		return err
	}
	return c.repeat(ctx, func() (bool, error) {
		started := false
		err := c.stream(ctx, params, func(piece []byte) error {
			started = true
			return send(piece)
		})
		return !started, err // What was handed over can't be taken back.
	})
}

func claudeParams(prompt string, schema map[string]any, input any) (anthropic.MessageNewParams, error) {
	message, err := escapedJSON(input)
	if err != nil {
		return anthropic.MessageNewParams{}, fmt.Errorf("ask Claude: %w", err)
	}
	return anthropic.MessageNewParams{
		Model:     ClaudeModel,
		MaxTokens: claudeMaxTokens,
		System:    []anthropic.TextBlockParam{{Text: prompt}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(message))},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortLow,
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		},
	}, nil
}

// repeat makes a call, and once more when that can help. The call says whether
// it can be repeated at all.
func (c Claude) repeat(ctx context.Context, call func() (repeatable bool, err error)) error {
	repeatable, err := call()
	failed, ok := errors.AsType[*failedCall](err)
	if !ok {
		return err
	}
	if wait, helps := failed.wait(c.retryWait); repeatable && helps {
		slog.Warn("Claude is asked again", "in", wait, "error", err)
		select {
		case <-time.After(wait):
			_, err = call()
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	if failed, ok := errors.AsType[*failedCall](err); ok {
		return &campaign.CallError{Reason: failed.reason, Err: err}
	}
	return err
}

// stream makes one request and hands over the text of the answer.
func (c Claude) stream(ctx context.Context, params anthropic.MessageNewParams, send func([]byte) error) error {
	stream := c.client.Messages.NewStreaming(ctx, params)
	defer stream.Close()
	var id string
	var stop anthropic.StopReason
	var usage Usage
	defer func() { c.use(usage) }()
	for stream.Next() {
		switch event := stream.Current().AsAny().(type) {
		case anthropic.MessageStartEvent:
			id = event.Message.ID
			usage = Usage{event.Message.Usage.InputTokens, event.Message.Usage.OutputTokens}
		case anthropic.ContentBlockDeltaEvent:
			if text, ok := event.Delta.AsAny().(anthropic.TextDelta); ok {
				if err := send([]byte(text.Text)); err != nil {
					return err
				}
			}
		case anthropic.MessageDeltaEvent:
			stop = event.Delta.StopReason
			usage.Output = event.Usage.OutputTokens // The total so far, not only what is new.
		}
	}
	err := stream.Err()
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("ask Claude: %w", ctx.Err()) // The time is over, or the browser is gone.
	case err != nil:
		return newFailedCall(err)
	}
	switch stop {
	case anthropic.StopReasonEndTurn:
		return nil
	case anthropic.StopReasonRefusal:
		return fmt.Errorf("%w (message %s)", campaign.ErrRefused, id)
	case "":
		// The connection can also end without an error.
		return &failedCall{reason: campaign.FallbackUnreachable, err: errors.New("ask Claude: the answer ended too early")}
	}
	// The token limit, or an answer that never fitted the schema.
	return fmt.Errorf("%w (%s, message %s)", campaign.ErrUnfinished, stop, id)
}

// failedCall is a request that got no answer.
type failedCall struct {
	reason campaign.FallbackReason
	err    error
	// final is true when the same request would fail again.
	final bool
	// asked is the time the API wants us to wait. Nil when it didn't say.
	asked *time.Duration
}

func (f *failedCall) Error() string { return f.err.Error() }
func (f *failedCall) Unwrap() error { return f.err }

// wait says how long to wait before asking again, and whether that helps.
func (f *failedCall) wait(usual time.Duration) (time.Duration, bool) {
	if f.final {
		return 0, false
	}
	if f.asked != nil {
		return *f.asked, *f.asked <= claudeMaxWaiting
	}
	return usual, true
}

// newFailedCall works out what went wrong. Its text has no part of the request
// or of the answer, because it is logged.
func newFailedCall(err error) *failedCall {
	answer, ok := errors.AsType[*anthropic.Error](err)
	if !ok {
		return &failedCall{reason: campaign.FallbackUnreachable, err: fmt.Errorf("reach Claude: %w", err)}
	}
	failed := &failedCall{
		err: fmt.Errorf("ask Claude: status %d, %q, request %s", answer.StatusCode, answer.Type(), answer.RequestID),
	}
	if answer.Response != nil {
		failed.asked = retryAfter(answer.Response.Header, time.Now())
	}
	// Once the answer has started, the status is always 200 and only the type says
	// what is wrong.
	switch status, kind := answer.StatusCode, answer.Type(); {
	case status == http.StatusUnauthorized, status == http.StatusForbidden,
		kind == anthropic.ErrorTypeAuthenticationError, kind == anthropic.ErrorTypePermissionError:
		failed.reason, failed.final = campaign.FallbackKeyRejected, true
	case status == http.StatusPaymentRequired, kind == anthropic.ErrorTypeBillingError, isSpendLimit(answer), isLowBalance(answer):
		failed.reason, failed.final = campaign.FallbackNoCredit, true
		failed.err = fmt.Errorf("%w: no credit left", failed.err) // The status alone doesn't tell.
	case status == http.StatusTooManyRequests, kind == anthropic.ErrorTypeRateLimitError:
		// Without a time, asking again would only add to the load.
		failed.reason, failed.final = campaign.FallbackBusy, failed.asked == nil
	case status == statusOverloaded, kind == anthropic.ErrorTypeOverloadedError:
		failed.reason = campaign.FallbackBusy
	case status >= 500, kind == anthropic.ErrorTypeAPIError, kind == anthropic.ErrorTypeTimeoutError:
		failed.reason = campaign.FallbackFailed
	default:
		failed.reason, failed.final = campaign.FallbackFailed, true
	}
	return failed
}

const statusOverloaded = 529

// isSpendLimit finds a monthly limit that is used up. It has the status of a
// rate limit, but waiting doesn't help.
func isSpendLimit(answer *anthropic.Error) bool {
	switch answer.Details.ErrorCode {
	case "enforced_spend_limit_reached", "contract_spend_limit_reached":
		return true
	}
	return false
}

// isLowBalance finds an account without credit. The API answers with the status
// and type of a bad request, so only the message tells them apart. If its words
// change, the marketer gets the general message instead.
func isLowBalance(answer *anthropic.Error) bool {
	return answer.StatusCode == http.StatusBadRequest && strings.Contains(answer.Error(), "credit balance is too low")
}

// retryAfter reads the Retry-After header, which holds seconds or a date. It
// returns nil when there is none that makes sense.
func retryAfter(header http.Header, now time.Time) *time.Duration {
	value := strings.TrimSpace(header.Get("Retry-After"))
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return new(time.Duration(seconds) * time.Second)
	}
	until, err := http.ParseTime(value)
	if err != nil {
		return nil
	}
	// The date is from the API's clock, which can differ from ours.
	if theirs, err := http.ParseTime(header.Get("Date")); err == nil {
		now = theirs
	}
	return new(max(0, until.Sub(now)))
}
