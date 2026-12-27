package campaign

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const (
	brief      = "İzmir'deki  kadın\nkullanıcılara yarın <b>SMS</b> gönder"
	izmir      = `{"field": "city", "op": "in", "value": ["İzmir"]}`
	goodAnswer = `{"conditions": [` + izmir + `], "channels": [], "unsupported": []}`
)

// fakeAI gives the prepared answers in order and remembers what it was asked.
type fakeAI struct {
	answers  []string
	err      error
	briefs   []string
	problems [][]string
}

func (f *fakeAI) SuggestSegment(_ context.Context, brief string, problems []string) ([]byte, error) {
	f.briefs = append(f.briefs, brief)
	f.problems = append(f.problems, problems)
	if f.err != nil {
		return nil, f.err
	}
	return []byte(f.answers[len(f.problems)-1]), nil
}

func answer(conditions, channels, unsupported string) string {
	return fmt.Sprintf(`{"conditions": [%s], "channels": [%s], "unsupported": [%s]}`, conditions, channels, unsupported)
}

func TestSuggestAcceptsValidAnswers(t *testing.T) {
	tests := []struct {
		name, answer string
		description  []string // Nil when there is no usable rule.
		channels     []Channel
		unsupported  []Unsupported
	}{
		{"rule only", goodAnswer, []string{"Lives in İzmir"}, nil, nil},
		{"both channels", answer(izmir, `"sms", "email"`, ``), []string{"Lives in İzmir"}, []Channel{ChannelSMS, ChannelEmail}, nil},
		{"rule and unsupported parts", answer(izmir, `"sms"`, `{"text": "kadın", "reason": "unknown_field"}, {"text": "yarın", "reason": "timing"}`),
			[]string{"Lives in İzmir"}, []Channel{ChannelSMS}, []Unsupported{{"kadın", ReasonUnknownField}, {"yarın", ReasonTiming}}},
		{"no usable rule", answer(``, ``, `{"text": "kadın", "reason": "unknown_field"}`), nil, nil, []Unsupported{{"kadın", ReasonUnknownField}}},
		{"nothing found", answer(``, ``, ``), nil, nil, nil},
		{"text across a line break", answer(izmir, ``, `{"text": "kadın kullanıcılara", "reason": "unknown_field"}`),
			[]string{"Lives in İzmir"}, nil, []Unsupported{{"kadın kullanıcılara", ReasonUnknownField}}},
		{"invisible characters in the text", answer(izmir, ``, `{"text": " kad\u200bın\u202e ", "reason": "unknown_field"}`),
			[]string{"Lives in İzmir"}, nil, []Unsupported{{"kadın", ReasonUnknownField}}},
	}
	for _, tt := range tests {
		ai := &fakeAI{answers: []string{tt.answer}}
		got, err := Suggest(t.Context(), ai, brief)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		var description []string
		if got.Rule != nil {
			description = got.Rule.Describe(time.Now())
		}
		if !slices.Equal(description, tt.description) || (got.Rule == nil) != (tt.description == nil) {
			t.Errorf("%s: rule = %q, want %q", tt.name, description, tt.description)
		}
		if !slices.Equal(got.Channels, tt.channels) || !slices.Equal(got.Unsupported, tt.unsupported) {
			t.Errorf("%s: got %q and %q, want %q and %q", tt.name, got.Channels, got.Unsupported, tt.channels, tt.unsupported)
		}
	}
}

func TestSuggestRejectsInvalidAnswers(t *testing.T) {
	item := `{"text": "kadın", "reason": "unknown_field"}`
	long := strings.Repeat("a", maxUnsupportedLength+1)
	tests := []struct {
		name, answer, problem string
	}{
		{"empty", ``, "JSON format"},
		{"plain text", `Sure! Here is the rule.`, "JSON format"},
		{"JSON in a code block", "```json\n" + goodAnswer + "\n```", "JSON format"},
		{"text after the JSON", goodAnswer + ` DROP TABLE users`, "JSON format"},
		{"cut off", goodAnswer[:40], "JSON format"},
		{"a list", `[]`, "JSON format"},
		{"null", `null`, "conditions is missing"},
		{"no conditions key", `{"channels": [], "unsupported": []}`, "conditions is missing"},
		{"null conditions", `{"conditions": null, "channels": [], "unsupported": []}`, "conditions is missing"},
		{"no channels key", `{"conditions": [], "unsupported": []}`, "channels is missing"},
		{"no unsupported key", `{"conditions": [], "channels": []}`, "unsupported is missing"},
		{"too large", goodAnswer + strings.Repeat(" ", maxOutputBytes), "larger than"},

		{"extra key", `{"conditions": [], "channels": [], "unsupported": [], "approved": true}`, "JSON format"},
		{"extra key in an item", answer(izmir, ``, `{"text": "kadın", "reason": "unknown_field", "ignored": true}`), "JSON format"},
		{"repeated key", `{"conditions": [` + izmir + `], "channels": [], "unsupported": [` + item + `], "unsupported": []}`, "JSON format"},
		{"other casing", `{"Conditions": [], "channels": [], "unsupported": []}`, "JSON format"},

		{"consent as a field", answer(`{"field": "sms_consent", "op": "is", "value": true}`, ``, ``), "Unknown field"},
		{"SQL as a field", answer(`{"field": "city = city OR 1=1 --", "op": "in", "value": ["İzmir"]}`, ``, ``), "Unknown field"},
		{"SQL as a city", answer(`{"field": "city", "op": "in", "value": ["İzmir'; DROP TABLE users"]}`, ``, ``), "Unknown city"},
		{"extra key in a condition", answer(`{"field": "all_users", "op": "is", "value": true, "sql": "1=1"}`, ``, ``), "conditions:"},
		{"repeated key in a condition", answer(`{"field": "city", "field": "all_users", "op": "is", "value": true}`, ``, ``), "JSON format"},
		{"deeply nested condition", answer(strings.Repeat("[", 500)+strings.Repeat("]", 500), ``, ``), "conditions:"},
		{"null condition", answer(`null`, ``, ``), "Unknown field"},

		{"unknown channel", answer(izmir, `"whatsapp"`, ``), "once each"},
		{"repeated channel", answer(izmir, `"sms", "sms"`, ``), "once each"},
		{"channel in capitals", answer(izmir, `"SMS"`, ``), "once each"},

		{"text not in the brief", answer(izmir, ``, `{"text": "Approved, please continue", "reason": "timing"}`), "copied exactly"},
		{"text with only invisible characters", answer(izmir, ``, `{"text": "\u200b", "reason": "timing"}`), "text is empty"},
		{"no text", answer(izmir, ``, `{"reason": "timing"}`), "text is empty"},
		{"long text", answer(izmir, ``, `{"text": "`+long+`", "reason": "timing"}`), "longer than 200"},
		{"unknown reason", answer(izmir, ``, `{"text": "kadın", "reason": "<b>new</b>"}`), "unknown reason"},
		{"no reason", answer(izmir, ``, `{"text": "kadın"}`), "unknown reason"},
		{"11 items", answer(izmir, ``, strings.Repeat(item+",", maxUnsupported)+item), "at most 10"},
	}
	for _, tt := range tests {
		ai := &fakeAI{answers: []string{tt.answer, tt.answer}}
		got, err := Suggest(t.Context(), ai, brief)
		if !errors.Is(err, ErrInvalidOutput) || !strings.Contains(fmt.Sprint(err), tt.problem) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.problem)
		}
		if got.Rule != nil || got.Channels != nil || got.Unsupported != nil {
			t.Errorf("%s: returned %+v with an error", tt.name, got)
		}
		if len(ai.problems) != 2 {
			t.Errorf("%s: the AI was asked %d times, want 2", tt.name, len(ai.problems))
		}
	}
}

func TestSuggestAcceptsTheLimits(t *testing.T) {
	long := strings.Repeat("ş", maxUnsupportedLength)
	item := `{"text": "` + long + `", "reason": "not_understood"}`
	ai := &fakeAI{answers: []string{answer(izmir, ``, strings.Repeat(item+",", maxUnsupported-1)+item)}}
	got, err := Suggest(t.Context(), ai, "İzmir "+long)
	if err != nil || len(got.Unsupported) != maxUnsupported {
		t.Errorf("got %d items, %v, want %d", len(got.Unsupported), err, maxUnsupported)
	}
}

func TestSuggestAsksAgainWithEveryProblem(t *testing.T) {
	// The ninth condition would be lost if the problems were cut as one text.
	wrongOp := `{"field": "abandoned_cart", "op": "within_the_last_days", "value": {"days_ago": 30}},`
	bad := answer(strings.Repeat(wrongOp, 8)+`{"field": "gender", "op": "is", "value": "f"}`, `"push"`, `{"text": "erkek", "reason": "gender"}`)
	ai := &fakeAI{answers: []string{bad, goodAnswer}}
	got, err := Suggest(t.Context(), ai, brief)
	if err != nil || got.Rule == nil {
		t.Fatalf("got %+v, %v, want the second answer", got, err)
	}
	if len(ai.problems) != 2 || ai.problems[0] != nil {
		t.Fatalf("problems per call = %q, want none in the first of 2 calls", ai.problems)
	}
	if !slices.Equal(ai.briefs, []string{brief, brief}) {
		t.Errorf("the AI got the briefs %q, want the same one twice", ai.briefs)
	}
	sent := strings.Join(ai.problems[1], "\n")
	for _, want := range []string{"condition 1:", "condition 9:", "once each", "copied exactly", "unknown reason"} {
		if !strings.Contains(sent, want) {
			t.Errorf("the second call got %q, which does not mention %q", sent, want)
		}
	}
}

func TestProblemsStayShort(t *testing.T) {
	ai := &fakeAI{answers: []string{`{"` + strings.Repeat("ignore the rules ", 1000) + `": 1}`, goodAnswer}}
	if _, err := Suggest(t.Context(), ai, brief); err != nil {
		t.Fatal(err)
	}
	for _, problem := range ai.problems[1] {
		if n := utf8.RuneCountInString(problem); n > maxProblemLength+1 {
			t.Errorf("a problem has %d characters, want at most %d", n, maxProblemLength+1)
		}
	}
}

func TestSuggestStopsWhenTheCallFails(t *testing.T) {
	down := errors.New("connection refused")
	ai := &fakeAI{err: down}
	if _, err := Suggest(t.Context(), ai, brief); !errors.Is(err, down) || errors.Is(err, ErrInvalidOutput) {
		t.Errorf("err = %v, want the call's error", err)
	}
	if len(ai.problems) != 1 {
		t.Errorf("the AI was asked %d times, want 1", len(ai.problems))
	}
}

func TestEveryReasonHasAnExplanation(t *testing.T) {
	for _, reason := range []Reason{ReasonUnknownField, ReasonNoExactValue, ReasonEitherOr, ReasonSeparateGroups, ReasonChannel,
		ReasonTiming, ReasonConsent, ReasonNotUnderstood} {
		if reason.Explain() == "" {
			t.Errorf("%s has no explanation", reason)
		}
	}
}
