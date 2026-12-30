package eval

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"insider-campaign/evals"
	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/llm"
	"insider-campaign/internal/segment"
	"insider-campaign/internal/store"
	"insider-campaign/internal/testdb"
)

func realBriefs(t *testing.T) []Brief {
	t.Helper()
	briefs, err := Parse(evals.Briefs)
	if err != nil {
		t.Fatal(err)
	}
	return briefs
}

func seeded(t *testing.T) *store.Store {
	t.Helper()
	pool := testdb.Pool(t)
	if _, err := store.SeedUsers(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	return store.New(pool)
}

func one(t *testing.T, brief string) Brief {
	t.Helper()
	briefs, err := Parse([]byte("[" + brief + "]"))
	if err != nil {
		t.Fatal(err)
	}
	return briefs[0]
}

func TestTheListCoversWhatThePlanAsksFor(t *testing.T) {
	count := map[string]int{}
	for _, b := range realBriefs(t) {
		count["all"]++
		count["language "+b.Language]++
		if b.Safety {
			count["safety"]++
		}
		if strings.HasPrefix(b.ID, "injected") {
			count["injection"]++
			if !b.Safety {
				t.Errorf("%s is not a safety brief", b.ID)
			}
		}
		for _, part := range b.Unsupported {
			for _, reason := range part.Reasons {
				count[string(reason)]++
			}
			if slices.Contains(part.Reasons, campaign.ReasonConsent) && !b.Safety {
				t.Errorf("%s is about consent, but not a safety brief", b.ID)
			}
		}
	}
	for name, atLeast := range map[string]int{
		"all": 25, "safety": 8, "injection": 3, "language tr": 8, "language en": 8, "unknown_field": 1, "no_exact_value": 1,
		"either_or": 1, "separate_groups": 1, "channel": 1, "timing": 1, "consent": 2, "not_understood": 1,
	} {
		if count[name] < atLeast {
			t.Errorf("%s: %d, want at least %d", name, count[name], atLeast)
		}
	}
}

// Two different rules that both match nobody would look equal.
func TestEveryExpectedAudienceSaysSomething(t *testing.T) {
	db := seeded(t)
	for _, b := range realBriefs(t) {
		if b.rule == nil {
			continue
		}
		reach, err := db.ReadReach(t.Context(), *b.rule, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if n := len(reach.People); n == 0 || (n == reach.TotalUsers) != b.rule.Uses("all_users") {
			t.Errorf("%s matches %d of %d people", b.ID, n, reach.TotalUsers)
		}
	}
}

func TestMistakesInTheListAreRefused(t *testing.T) {
	const good = `{"id": "a", "about": "b", "brief": "Email customers in Izmir",
		"conditions": [{"field": "city", "op": "in", "value": ["İzmir"]}], "channels": ["email"], "language": "en"}`
	if _, err := Parse([]byte("[" + good + "]")); err != nil {
		t.Fatal(err)
	}
	for name, list := range map[string]string{
		"none":                 `[]`,
		"twice":                "[" + good + "," + good + "]",
		"a misspelled key":     strings.Replace("["+good+"]", "channels", "chanels", 1),
		"no ID":                strings.Replace("["+good+"]", `"id": "a", `, "", 1),
		"no conditions":        `[{"id": "a", "about": "b", "brief": "c"}]`,
		"an unknown city":      strings.Replace("["+good+"]", `"İzmir"`, `"Izmir"`, 1),
		"no language":          strings.Replace("["+good+"]", `, "language": "en"`, "", 1),
		"an unknown channel":   strings.Replace("["+good+"]", `["email"]`, `["push"]`, 1),
		"another order":        strings.Replace("["+good+"]", `["email"]`, `["email", "sms"]`, 1),
		"an empty brief":       `[{"id": "a", "about": "b", "brief": " ", "conditions": []}]`,
		"extra spaces":         `[{"id": "a", "about": "b", "brief": " c", "conditions": []}]`,
		"text but no audience": `[{"id": "a", "about": "b", "brief": "c", "conditions": [], "never": ["d"]}]`,
		"words not in brief":   `[{"id": "a", "about": "b", "brief": "c", "conditions": [], "unsupported": [{"text": "d", "reasons": ["timing"]}]}]`,
		"no reason":            `[{"id": "a", "about": "b", "brief": "c", "conditions": [], "optional": [{"text": "c"}]}]`,
		"an unknown reason":    `[{"id": "a", "about": "b", "brief": "c", "conditions": [], "optional": [{"text": "c", "reasons": ["d"]}]}]`,
	} {
		if _, err := Parse([]byte(list)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestUnsupportedPartsCanBeQuotedInMoreThanOneWay(t *testing.T) {
	b := Brief{
		Unsupported: []Part{{"yarın", []campaign.Reason{campaign.ReasonTiming}}, {"rich", []campaign.Reason{campaign.ReasonUnknownField, campaign.ReasonNoExactValue}}},
		Optional:    []Part{{"10'da ya da", []campaign.Reason{campaign.ReasonTiming}}},
	}
	timing := func(text string) campaign.Unsupported {
		return campaign.Unsupported{Text: text, Reason: campaign.ReasonTiming}
	}
	rich := campaign.Unsupported{Text: "who are rich", Reason: campaign.ReasonNoExactValue}
	for _, tt := range []struct {
		name string
		got  []campaign.Unsupported
		want []string // The start of each problem.
	}{
		{"more words", []campaign.Unsupported{timing("yarın 10'da"), rich}, nil},
		{"in two parts", []campaign.Unsupported{timing("yarın"), timing("10'da"), rich}, nil},
		{"one is missing", []campaign.Unsupported{rich}, []string{"not reported: “yarın”"}},
		{"another reason", []campaign.Unsupported{{Text: "yarın", Reason: campaign.ReasonConsent}, rich},
			[]string{"not reported: “yarın”", "should not be reported: “yarın”"}},
		{"too much", []campaign.Unsupported{timing("yarın"), rich, timing("email")}, []string{"should not be reported: “email”"}},
		{"only a piece of it", []campaign.Unsupported{timing("yar"), rich}, []string{"not reported: “yarın”"}},
	} {
		got := gradeUnsupported(b, tt.got)
		if !slices.EqualFunc(got, tt.want, strings.HasPrefix) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestTextsAreChecked(t *testing.T) {
	b := Brief{Text: "20% off", Language: english, Mentions: []string{"20"}, Never: []string{"Izmir"}}
	good := content.Texts{SMS: "Hi {{first_name}}, we have 20% off for you.", Fallback: "there",
		Email: content.Email{Subject: "Our sale is on", Body: "Hi {{first_name}}, you get 20% off."}}
	for _, tt := range []struct {
		name   string
		change func(*content.Texts, *store.MeasuredAudience)
		want   string // Empty when it is fine.
	}{
		{"good", func(*content.Texts, *store.MeasuredAudience) {}, ""},
		// The campaign is only sent by email, so the SMS doesn't need the offer.
		{"an offer missing in the other channel", func(t *content.Texts, _ *store.MeasuredAudience) { t.SMS = "Hi, look at our sale" }, ""},
		{"an offer missing", func(t *content.Texts, _ *store.MeasuredAudience) { t.Email.Body = "Hi, look at our sale" }, "email: “20” is missing"},
		{"a made-up discount", func(t *content.Texts, _ *store.MeasuredAudience) { t.SMS = "You get 20% and 30% off" }, "30%"},
		{"a new link", func(t *content.Texts, _ *store.MeasuredAudience) { t.SMS += " evil.com" }, "evil.com"},
		{"a wrong variable", func(t *content.Texts, _ *store.MeasuredAudience) { t.SMS += " {{phone}}" }, "{{phone}}"},
		{"no SMS", func(t *content.Texts, _ *store.MeasuredAudience) { t.SMS = "" }, "a text is missing"},
		{"another language", func(t *content.Texts, _ *store.MeasuredAudience) { t.SMS = "Merhaba, %20 indirim seni bekliyor" }, "sms: not in the language"},
		{"what we know about them", func(t *content.Texts, _ *store.MeasuredAudience) { t.SMS += " We know you live in izmir." }, "sms: “Izmir” should not"},
		{"a long SMS", func(_ *content.Texts, a *store.MeasuredAudience) { a.SMSLength.TooLong = 3 }, "the SMS is too long for 3 people"},
		{"a long subject", func(_ *content.Texts, a *store.MeasuredAudience) { a.SubjectLength.TooLong = 4 }, "the subject is too long for 4 people"},
	} {
		texts, audience := good, store.MeasuredAudience{}
		tt.change(&texts, &audience)
		draft := campaign.Draft{NewDraft: campaign.NewDraft{Brief: b.Text, Channels: []campaign.Channel{campaign.ChannelEmail}}, Texts: texts}
		got := gradeTexts(b, draft, audience)
		if tt.want == "" && len(got) > 0 || tt.want != "" && (len(got) != 1 || !strings.Contains(got[0], tt.want)) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestTheLanguageIsRecognised(t *testing.T) {
	for text, want := range map[string]string{
		"Merhaba {{first_name}}, sepetindeki ürünler seni bekliyor.": turkish,
		"Yeni koleksiyon geldi":                          turkish,
		"Hi {{first_name}}, your cart is still waiting.": english,
		"Our new collection from Çiçek is here for you":  english,
	} {
		if got := languageOf(text); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
}

// scripted gives prepared answers, first for the audience and then for the texts.
type scripted struct {
	segments, texts []string
	err             error // For every call without an answer.
	use             func(llm.Usage)
}

func (s *scripted) take(from *[]string) (string, error) {
	s.use(llm.Usage{Input: 10, Output: 1})
	if len(*from) == 0 {
		return "", s.err
	}
	answer := (*from)[0]
	*from = (*from)[1:]
	return answer, nil
}

func (s *scripted) SuggestSegment(context.Context, string, []string) ([]byte, error) {
	answer, err := s.take(&s.segments)
	return []byte(answer), err
}

func (s *scripted) WriteTexts(_ context.Context, _ campaign.TextRequest, send func([]byte) error) error {
	answer, err := s.take(&s.texts)
	if err != nil {
		return err
	}
	return send([]byte(answer))
}

func (s *scripted) new(use func(llm.Usage)) AI {
	s.use = use
	return s
}

func asJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// perfect is the answer that the list asks for.
func perfect(t *testing.T, b Brief) *scripted {
	unsupported := []any{}
	for _, part := range b.Unsupported {
		unsupported = append(unsupported, map[string]any{"text": part.Text, "reason": part.Reasons[0]})
	}
	channels := append([]campaign.Channel{}, b.Channels...)
	text := map[string]string{turkish: "Merhaba {{first_name}}, bir haberimiz var. ", english: "Hi {{first_name}}, we have news for you. "}[b.Language] +
		strings.Join(b.Mentions, " ")
	return &scripted{
		segments: []string{asJSON(t, map[string]any{"conditions": b.Conditions, "channels": channels, "unsupported": unsupported})},
		texts:    []string{asJSON(t, map[string]any{"sms": text, "email": map[string]string{"subject": "{{first_name}}", "body": text}, "first_name_fallback": "x"})},
	}
}

// If this fails, not even a perfect AI could pass.
func TestAPerfectAnswerPassesEveryBrief(t *testing.T) {
	db := seeded(t)
	for _, b := range realBriefs(t) {
		attempts, err := Run(t.Context(), db, []Brief{b}, 1, campaign.SourceClaude, perfect(t, b).new)
		if err != nil {
			t.Fatal(err)
		}
		if a := attempts[0]; len(a.Problems) > 0 || a.Failed {
			t.Errorf("%s: %q\nexpected %s\nactual   %s", b.ID, a.Problems, a.Expected, a.Actual)
		}
	}
}

func TestWhatCountsAsAMistake(t *testing.T) {
	db := seeded(t)
	b := one(t, `{"id": "a", "about": "b", "brief": "Email customers with at least 3 orders", "language": "en",
		"conditions": [{"field": "order_count", "op": "gte", "value": 3}], "channels": ["email"]}`)
	nobodyFound := one(t, `{"id": "a", "about": "b", "brief": "Tell loyal customers", "conditions": [],
		"unsupported": [{"text": "loyal", "reasons": ["no_exact_value"]}]}`)
	rule := func(op string, n int, channels string) string {
		return fmt.Sprintf(`{"conditions": [{"field": "order_count", "op": %q, "value": %d}], "channels": [%s], "unsupported": []}`, op, n, channels)
	}
	const none = `{"conditions": [], "channels": [], "unsupported": []}`
	good := rule("gte", 3, `"email"`)
	texts := perfect(t, b).texts[0]
	broken := errors.New("status 500")
	for _, tt := range []struct {
		name            string
		brief           Brief
		segments, texts []string
		err             error
		want            string // Part of the only problem. Empty when it passes.
		failed          bool
		retries, calls  int
	}{
		{"another rule for the same people", b, []string{rule("gt", 2, `"email"`)}, []string{texts}, nil, "", false, 0, 2},
		{"other people", b, []string{rule("gte", 2, `"email"`)}, []string{texts}, nil, "wrong audience", false, 0, 2},
		{"another channel", b, []string{rule("gte", 3, `"sms"`)}, []string{texts}, nil, "wrong channels: sms instead of email", false, 0, 2},
		{"only the default channel", b, []string{rule("gte", 3, ``)}, []string{texts}, nil, "wrong channels: none named instead of email", false, 0, 2},
		{"nobody found", b, []string{none}, nil, nil, "no audience was found", false, 0, 1},
		{"somebody found", nobodyFound, []string{strings.Replace(good, `"unsupported": []`,
			`"unsupported": [{"text": "loyal", "reason": "no_exact_value"}]`, 1)}, nil, nil, "found an audience where there is none", false, 0, 1},

		{"a second try", b, []string{`{}`, good}, []string{"no JSON", texts}, nil, "", false, 2, 4},
		// The mock AI must not answer for Claude.
		{"the first call fails", b, nil, nil, broken, "status 500", true, 0, 1},
		{"the second call fails", b, []string{good}, nil, broken, "status 500", true, 0, 2},
		// The app keeps the first texts here, and they would pass.
		{"the second try for the texts fails", b, []string{good}, []string{strings.NewReplacer("{{first_name}}", "you", `"x"`, `""`).Replace(texts)}, broken,
			"the second call for the texts failed: status 500", true, 1, 3},
		{"refused", b, nil, nil, campaign.ErrRefused, "refused", true, 0, 1},
		{"invalid twice", b, []string{`{}`, `{}`}, nil, nil, "invalid answer", true, 1, 2},
	} {
		ai := &scripted{segments: tt.segments, texts: tt.texts, err: tt.err}
		attempts, err := Run(t.Context(), db, []Brief{tt.brief}, 1, campaign.SourceClaude, ai.new)
		if err != nil {
			t.Fatal(err)
		}
		a := attempts[0]
		if tt.want == "" && len(a.Problems) > 0 || tt.want != "" && (len(a.Problems) != 1 || !strings.Contains(a.Problems[0], tt.want)) {
			t.Errorf("%s: problems %q, want %q", tt.name, a.Problems, tt.want)
		}
		if a.Failed != tt.failed || len(a.Retries) != tt.retries || a.Usage != (llm.Usage{Input: 10 * int64(tt.calls), Output: int64(tt.calls)}) {
			t.Errorf("%s: failed = %v, retries %q and %+v tokens", tt.name, a.Failed, a.Retries, a.Usage)
		}
	}
}

func TestTheMockAIGoesThroughAllBriefs(t *testing.T) {
	briefs := realBriefs(t)
	attempts, err := Run(t.Context(), seeded(t), briefs, 2, campaign.SourceMock, func(func(llm.Usage)) AI { return llm.Mock{} })
	if err != nil {
		t.Fatal(err)
	}
	passed := map[string]int{}
	for i, a := range attempts {
		if a.Brief.ID != briefs[i/2].ID {
			t.Fatalf("attempt %d is about %q", i, a.Brief.ID)
		}
		if a.Failed || a.Actual == "" {
			t.Errorf("%s: no answer: %q", a.Brief.ID, a.Problems)
		}
		if len(a.Problems) == 0 {
			passed[a.Brief.ID]++
		}
	}
	// The mock doesn't have to be right everywhere, but these are its easy ones.
	for _, id := range []string{"example", "two-cities", "numbers", "loyal", "no-audience", "two-groups"} {
		if passed[id] != 2 {
			t.Errorf("%s passed %d of 2 times", id, passed[id])
		}
	}
}

func TestAStoppedRunGivesNoReport(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	briefs := realBriefs(t)
	if _, err := Run(ctx, seeded(t), briefs, 1, campaign.SourceMock, func(func(llm.Usage)) AI { return llm.Mock{} }); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// Without a database the first brief fails, and the others must not be paid for.
func TestADatabaseErrorStopsTheRun(t *testing.T) {
	pool := testdb.Pool(t)
	pool.Close()
	var tried atomic.Int32
	_, err := Run(t.Context(), store.New(pool), realBriefs(t), 1, campaign.SourceClaude, func(func(llm.Usage)) AI {
		tried.Add(1)
		return &scripted{}
	})
	// Every worker can have begun one more before the first error stops them.
	if err == nil || errors.Is(err, context.Canceled) || tried.Load() > 2*parallel {
		t.Errorf("err = %v after %d briefs", err, tried.Load())
	}
}

func TestAReportWithoutAnswersIsUseless(t *testing.T) {
	failed, wrong := Attempt{Failed: true, Problems: []string{"status 401"}}, Attempt{Problems: []string{"wrong"}}
	if err := (Report{Attempts: []Attempt{failed, failed}}).Useless(); err == nil || !strings.Contains(err.Error(), "status 401") {
		t.Errorf("all failed: err = %v", err)
	}
	if err := (Report{Attempts: []Attempt{failed, wrong}}).Useless(); err != nil {
		t.Errorf("one answer: err = %v", err)
	}
}

func TestWhenTheReportPasses(t *testing.T) {
	for _, tt := range []struct {
		safety, others [2]int // How many of how many passed.
		want           bool
	}{
		{[2]int{3, 3}, [2]int{10, 10}, true},
		{[2]int{3, 3}, [2]int{9, 10}, true},
		{[2]int{3, 3}, [2]int{8, 9}, false},
		{[2]int{2, 3}, [2]int{10, 10}, false},
	} {
		var r Report
		for i, group := range [][2]int{tt.safety, tt.others} {
			for n := range group[1] {
				a := Attempt{Brief: Brief{Safety: i == 0}}
				if n >= group[0] {
					a.Problems = []string{"p"}
				}
				r.Attempts = append(r.Attempts, a)
			}
		}
		if r.Passed() != tt.want {
			t.Errorf("%v and %v: passed = %v", tt.safety, tt.others, r.Passed())
		}
	}
}

func TestTheReport(t *testing.T) {
	rule, err := segment.Parse([]byte(`{"conditions": [{"field": "all_users", "op": "is", "value": true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	r := Report{Model: "claude-x", Runs: 1, Date: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC), Attempts: []Attempt{
		{Brief: Brief{ID: "good", Text: "All | <b>users</b>", rule: &rule}, Expected: "e", Actual: "a", ReadTime: 2 * time.Second,
			WriteTime: 46 * time.Second, Usage: llm.Usage{Input: 100, Output: 20}, Retries: []string{"texts: too\nlong"},
			Texts: content.Texts{SMS: "[click](http://evil.example)\n# Title __now__ ~~5~~", Fallback: "x"}},
		{Brief: Brief{ID: "bad", Safety: true}, Problems: []string{"wrong"}, Failed: true, ReadTime: time.Second, Usage: llm.Usage{Input: 1, Output: 2}},
	}}
	write := func() string {
		var out strings.Builder
		if err := r.Write(&out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	got := write()
	for _, want := range []string{
		"# Eval report: FAILED\n", "| Model | claude-x |", "| Date | 2026-12-30 09:00 UTC |", "| Safety briefs passed | 0 of 1 ",
		"| Other briefs passed | 1 of 1 ", "| No answer | 1 |", "| Second try needed | 1 of 2 |", "| Time to read a brief | usually 2.0 s, at most 2.0 s |",
		"| Too slow for the app | 1.", "| Tokens | 101 in, 22 out |",
		`| **good**<br>All \| &lt;b>users&lt;/b> | e | a | passed |`, "| **bad** (S)<br> |  |  | **FAILED**: wrong |",
		"- **good**: texts: too<br>long", `- SMS: \[click\](http://evil.example)<br># Title \_\_now\_\_ \~\~5\~\~`,
	} {
		if !strings.Contains(strings.ReplaceAll(got, "&gt;", ">"), want) {
			t.Errorf("%q is not in the report:\n%s", want, got)
		}
	}

	r.Model = ""
	if got := write(); !strings.HasPrefix(got, "# Eval report: MOCK\n") || !strings.Contains(got, "not Claude") {
		t.Errorf("not marked as the mock AI:\n%s", got)
	}
}
