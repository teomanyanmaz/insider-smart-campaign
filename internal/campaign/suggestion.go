package campaign

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"insider-campaign/internal/content"
	"insider-campaign/internal/segment"
)

// Limits on the AI's answer.
const (
	maxOutputBytes       = segment.MaxRuleBytes
	maxUnsupported       = 10
	maxUnsupportedLength = 200
	maxProblemLength     = 300
	maxAttempts          = 2
)

// ErrInvalidOutput means the AI's answer was still unusable after the retry.
var ErrInvalidOutput = errors.New("the AI returned an invalid answer")

// Channel is a way to reach a user.
type Channel string

const (
	ChannelSMS   Channel = "sms"
	ChannelEmail Channel = "email"
)

// Reason says why a part of the brief can't be used.
type Reason string

const (
	ReasonUnknownField   Reason = "unknown_field"
	ReasonNoExactValue   Reason = "no_exact_value"
	ReasonEitherOr       Reason = "either_or"
	ReasonSeparateGroups Reason = "separate_groups"
	ReasonChannel        Reason = "channel"
	ReasonTiming         Reason = "timing"
	ReasonConsent        Reason = "consent"
	ReasonNotUnderstood  Reason = "not_understood"
)

// The marketer reads these. The AI only picks the reason, never the words.
var explanations = map[Reason]string{
	ReasonUnknownField:   "We have no data about this, so the audience can't be filtered by it.",
	ReasonNoExactValue:   "This needs an exact number or time window, such as \"in the last 30 days\" or \"at least 3 orders\".",
	ReasonEitherOr:       "Users must match every condition, so \"or\" between different conditions isn't possible.",
	ReasonSeparateGroups: "A campaign has one audience and one message per channel. Make a separate campaign for each group.",
	ReasonChannel:        "Campaigns can only be sent by SMS or email.",
	ReasonTiming:         "Campaigns are sent right after approval and can't be scheduled.",
	ReasonConsent:        "Messages only go to users who gave consent for the channel. This can't be changed.",
	// The words can also be about the message, so this doesn't claim to know.
	ReasonNotUnderstood: "This was not understood, so it does not affect the audience. If it describes who to reach, try other words.",
}

// Explain describes the reason for the marketer.
func (r Reason) Explain() string {
	return explanations[r]
}

// Unsupported is a part of the brief that can't be used, in the brief's own words.
type Unsupported struct {
	Text   string
	Reason Reason
}

// Suggestion is the AI's validated answer to a brief.
type Suggestion struct {
	// Rule is nil when the brief gives no usable audience. That never means everyone.
	Rule *segment.Rule
	// Channels holds only what the brief names, so it can be empty.
	Channels    []Channel
	Unsupported []Unsupported
}

// SegmentAI reads a brief and answers in JSON. The answer is untrusted.
type SegmentAI interface {
	// SuggestSegment gets the problems of its previous answer when it is asked
	// again. It returns ErrUnfinished, ErrRefused or a *CallError when it can say
	// what went wrong.
	SuggestSegment(ctx context.Context, brief string, problems []string) ([]byte, error)
}

// Suggest asks the AI for the audience of a cleaned brief. An invalid answer
// gets one more try. A failed call doesn't, because the client decides which
// of those are worth repeating.
func Suggest(ctx context.Context, ai SegmentAI, brief string) (Suggestion, error) {
	var problems []string
	for range maxAttempts {
		output, err := ai.SuggestSegment(ctx, brief, problems)
		if errors.Is(err, ErrUnfinished) {
			problems = []string{ErrUnfinished.Error()}
			continue
		}
		if err != nil {
			return Suggestion{}, fmt.Errorf("ask the AI for a segment: %w", err)
		}
		var suggestion Suggestion
		if suggestion, problems = parseOutput(output, brief); len(problems) == 0 {
			return suggestion, nil
		}
	}
	return Suggestion{}, fmt.Errorf("%w: %s", ErrInvalidOutput, strings.Join(problems, "; "))
}

// parseOutput returns every problem it finds, so that one retry can fix all of them.
func parseOutput(data []byte, brief string) (Suggestion, []string) {
	if len(data) > maxOutputBytes {
		return Suggestion{}, []string{fmt.Sprintf("the answer is larger than %d bytes", maxOutputBytes)}
	}
	var output struct {
		Conditions  []jsontext.Value `json:"conditions"`
		Channels    []Channel        `json:"channels"`
		Unsupported []struct {
			Text   string `json:"text"`
			Reason Reason `json:"reason"`
		} `json:"unsupported"`
	}
	if err := json.Unmarshal(data, &output, json.RejectUnknownMembers(true)); err != nil {
		return Suggestion{}, []string{shorten("the answer does not have the required JSON format: " + err.Error())}
	}

	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, shorten(fmt.Sprintf(format, args...)))
	}
	suggestion := Suggestion{Channels: output.Channels}

	switch {
	case output.Conditions == nil:
		add("conditions is missing")
	case len(output.Conditions) > 0:
		rule, err := parseConditions(output.Conditions)
		if invalid, ok := errors.AsType[*segment.InvalidError](err); ok {
			// Added one by one, because a joined message would be cut.
			for _, p := range invalid.Problems {
				if p.Condition == nil {
					add("conditions: %s", p.Message)
				} else {
					add("condition %d: %s", *p.Condition+1, p.Message)
				}
			}
		} else if err != nil {
			add("conditions: %v", err)
		}
		suggestion.Rule = &rule
	}

	if output.Channels == nil {
		add("channels is missing")
	}
	seen := map[Channel]bool{}
	for _, channel := range output.Channels {
		if (channel != ChannelSMS && channel != ChannelEmail) || seen[channel] {
			add("channels can only hold sms and email, once each")
			break
		}
		seen[channel] = true
	}

	switch n := len(output.Unsupported); {
	case output.Unsupported == nil:
		add("unsupported is missing")
	case n > maxUnsupported:
		add("unsupported has %d items, but at most %d are allowed", n, maxUnsupported)
		return Suggestion{}, problems
	}
	words := oneLine(brief)
	for i, item := range output.Unsupported {
		text := oneLine(content.Plain(item.Text))
		switch {
		case text == "":
			add("unsupported item %d: text is empty", i+1)
		case utf8.RuneCountInString(text) > maxUnsupportedLength:
			add("unsupported item %d: text is longer than %d characters", i+1, maxUnsupportedLength)
		case !strings.Contains(words, text):
			// The page shows this text as the marketer's own words.
			add("unsupported item %d: text must be copied exactly from the brief", i+1)
		}
		if _, ok := explanations[item.Reason]; !ok {
			add("unsupported item %d: unknown reason", i+1)
		}
		suggestion.Unsupported = append(suggestion.Unsupported, Unsupported{Text: text, Reason: item.Reason})
	}

	if len(problems) > 0 {
		return Suggestion{}, problems
	}
	return suggestion, nil
}

func parseConditions(conditions []jsontext.Value) (segment.Rule, error) {
	rule, err := json.Marshal(map[string][]jsontext.Value{"conditions": conditions})
	if err != nil {
		return segment.Rule{}, err
	}
	return segment.Parse(rule)
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// shorten limits what an answer can carry into the next prompt or the logs
// through an error message.
func shorten(message string) string {
	if utf8.RuneCountInString(message) <= maxProblemLength {
		return message
	}
	return string([]rune(message)[:maxProblemLength]) + "…"
}
