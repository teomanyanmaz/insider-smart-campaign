package content

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const exampleBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

var both = Wanted{SMS: true, Email: true}

func TestPlainAndClean(t *testing.T) {
	for _, tt := range []struct{ name, raw, plain, clean string }{
		{"text", " İzmir\r\nşehri\t! ", "İzmir\nşehri\t!", "İzmir\nşehri\t!"},
		{"hidden in a word", "in\u200bdi\u200drim\u202e\x00", "indirim", "indirim"},
		{"letters written as two characters", "s\u0327ehir", "şehir", "şehir"},
		{"coloured heart", "❤\ufe0f", "❤", "❤\ufe0f"},
		{"family", "👨\u200d👩\u200d👧", "👨👩👧", "👨\u200d👩\u200d👧"},
		{"skin tone", "👩🏽\u200d💻", "👩🏽💻", "👩🏽\u200d💻"},
		{"heart on fire", "❤\ufe0f\u200d🔥", "❤🔥", "❤\ufe0f\u200d🔥"},
		{"keycap", "1\ufe0f\u20e3", "1\u20e3", "1\ufe0f\u20e3"},
		{"coloured arrow", "\u2194\ufe0f", "\u2194", "\u2194\ufe0f"},
		{"hidden after a letter", "a\ufe0fb", "ab", "ab"},
		{"repeated joiners after an emoji", "🛒\u200d\u200d\u200d\ufe0f\ufe0f", "🛒", "🛒\u200d"},
		{"only invisible", "\ufe0f\u200d\u200b", "", ""},
	} {
		if got := Plain(tt.raw); got != tt.plain {
			t.Errorf("%s: Plain = %+q, want %+q", tt.name, got, tt.plain)
		}
		if got := Clean(tt.raw); got != tt.clean {
			t.Errorf("%s: Clean = %+q, want %+q", tt.name, got, tt.clean)
		}
	}
}

func TestCleanTexts(t *testing.T) {
	got, err := Texts{
		SMS:      " Merhaba\u200b ",
		Email:    Email{Subject: "Sepetin\r\nBcc: x@example.com\u2028burada", Body: "Bir\n\niki"},
		Fallback: "değerli\nmüşterimiz",
	}.Clean()
	want := Texts{SMS: "Merhaba", Email: Email{"Sepetin Bcc: x@example.com burada", "Bir\n\niki"}, Fallback: "değerli müşterimiz"}
	if err != nil || got != want {
		t.Errorf("got %+q, %v, want %+q", got, err, want)
	}
}

func TestAHugeTextIsRefused(t *testing.T) {
	fits, tooLong := strings.Repeat("ş", MaxTextLength), strings.Repeat("ş", MaxTextLength+1)
	for name, make := range map[string]func(string) Texts{
		"sms":      func(s string) Texts { return Texts{SMS: s} },
		"subject":  func(s string) Texts { return Texts{Email: Email{Subject: s}} },
		"body":     func(s string) Texts { return Texts{Email: Email{Body: s}} },
		"fallback": func(s string) Texts { return Texts{Fallback: s} },
	} {
		if got, err := make(fits).Clean(); err != nil || got != make(fits) {
			t.Errorf("%s with %d characters: err = %v", name, MaxTextLength, err)
		}
		if got, err := make(tooLong).Clean(); !errors.Is(err, ErrTextTooLong) || got != (Texts{}) {
			t.Errorf("%s with %d characters: err = %v, want ErrTextTooLong", name, MaxTextLength+1, err)
		}
	}
}

func TestFill(t *testing.T) {
	for _, tt := range []struct{ name, text, firstName, want string }{
		{"name", "Merhaba {{first_name}}!", "Ayşe", "Merhaba Ayşe!"},
		{"twice", "{{first_name}}, evet {{first_name}}", "Can", "Can, evet Can"},
		{"no variable", "Merhaba!", "Can", "Merhaba!"},
		{"no name", "Merhaba {{first_name}}!", "", "Merhaba değerli müşterimiz!"},
		{"only spaces", "Merhaba {{first_name}}!", " \t\u200b ", "Merhaba değerli müşterimiz!"},
		{"name with a line break", "Merhaba {{first_name}}!", "Ada\r\nBcc: x", "Merhaba Ada Bcc: x!"},
		{"name with the variable in it", "Merhaba {{first_name}}!", "{{first_name}}", "Merhaba {{first_name}}!"},
		{"name with another variable in it", "Merhaba {{first_name}}!", "{{city}}", "Merhaba {{city}}!"},
	} {
		if got := Fill(tt.text, tt.firstName, "değerli müşterimiz"); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

const goodAnswer = `{"sms": "Merhaba {{first_name}}, sepetin seni bekliyor. %30 indirim!",
	"email": {"subject": "{{first_name}}, %30 indirim", "body": "Merhaba {{first_name}},\n\nSepetin seni bekliyor. 🛒"},
	"first_name_fallback": "değerli müşterimiz"}`

func TestParse(t *testing.T) {
	texts := Texts{
		SMS:      "Merhaba {{first_name}}, sepetin seni bekliyor. %30 indirim!",
		Email:    Email{"{{first_name}}, %30 indirim", "Merhaba {{first_name}},\n\nSepetin seni bekliyor. 🛒"},
		Fallback: "değerli müşterimiz",
	}
	if got, problems := Parse([]byte(goodAnswer), both, exampleBrief); got != texts || len(problems) > 0 {
		t.Errorf("got %+q, %q", got, problems)
	}

	got, problems := Parse([]byte(`{"sms": "Merhaba", "first_name_fallback": "dostum"}`), Wanted{SMS: true}, exampleBrief)
	if want := (Texts{SMS: "Merhaba", Fallback: "dostum"}); got != want || len(problems) > 0 {
		t.Errorf("only SMS: got %+q, %q", got, problems)
	}
	got, problems = Parse([]byte(`{"email": {"subject": "Konu", "body": "Metin"}, "first_name_fallback": "dostum"}`), Wanted{Email: true}, exampleBrief)
	if want := (Texts{Email: Email{"Konu", "Metin"}, Fallback: "dostum"}); got != want || len(problems) > 0 {
		t.Errorf("only email: got %+q, %q", got, problems)
	}
}

// A percentage the brief doesn't have is only a warning, so it is no reason to
// ask the AI again.
func TestParseAcceptsWarnings(t *testing.T) {
	if _, problems := Parse([]byte(`{"sms": "%100 pamuk", "first_name_fallback": "dostum"}`), Wanted{SMS: true}, exampleBrief); len(problems) > 0 {
		t.Errorf("got %q", problems)
	}
}

func TestParseRefusesBadAnswers(t *testing.T) {
	answer := func(old, new string) string { return strings.Replace(goodAnswer, old, new, 1) }
	for _, tt := range []struct {
		name, data string
		wanted     Wanted
		problem    string
	}{
		{"not JSON", "Here is your SMS: hello", both, "JSON format"},
		{"text around it", "```json\n" + goodAnswer + "\n```", both, "JSON format"},
		{"cut off", goodAnswer[:80], both, "JSON format"},
		{"two answers", goodAnswer + goodAnswer, both, "JSON format"},
		{"null", "null", both, "sms is missing"},
		{"extra key", answer(`"sms"`, `"approved": true, "sms"`), both, "JSON format"},
		{"extra key in the email", answer(`"subject"`, `"bcc": "x@example.com", "subject"`), both, "JSON format"},
		{"repeated key", answer(`"sms"`, `"sms": "a", "sms"`), both, "JSON format"},
		{"wrong type", answer(`"değerli müşterimiz"`, `5`), both, "JSON format"},
		{"invalid UTF-8", answer("Merhaba", "Merhaba\xff"), both, "JSON format"},
		{"too large", `{"sms": "` + strings.Repeat("a", MaxOutputBytes) + `"}`, both, "larger than"},

		{"no email", `{"sms": "a", "first_name_fallback": "b"}`, both, "email is missing"},
		{"email not wanted", goodAnswer, Wanted{SMS: true}, "email was not asked for"},
		{"SMS not wanted", goodAnswer, Wanted{Email: true}, "sms was not asked for"},
		{"invisible SMS", `{"sms": " \u200b", "first_name_fallback": "b"}`, Wanted{SMS: true}, "sms is empty"},
		{"empty email", `{"email": {}, "first_name_fallback": "b"}`, Wanted{Email: true}, "email is empty"},
		{"text over 5,000", answer("🛒", strings.Repeat("a", MaxTextLength)), both, "longer than 5000"},
	} {
		got, problems := Parse([]byte(tt.data), tt.wanted, exampleBrief)
		if got != (Texts{}) {
			t.Errorf("%s: got texts %+q", tt.name, got)
		}
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, tt.problem) }) {
			t.Errorf("%s: %q is not in %q", tt.name, tt.problem, problems)
		}
	}
}

// The marketer can fix these, so the texts come with the problem.
func TestParseReturnsFixableTexts(t *testing.T) {
	good, _ := Parse([]byte(goodAnswer), both, exampleBrief)
	onlySMS := Wanted{SMS: true}
	for _, tt := range []struct {
		name, old, new string // The change to a good answer.
		wanted         Wanted
		change         func(*Texts)
		problem        string
	}{
		{"no subject", `"{{first_name}}, %30 indirim"`, `""`, both,
			func(t *Texts) { t.Email.Subject = "" }, "subject: The email has no subject."},
		{"no fallback", "değerli müşterimiz", "", both, func(t *Texts) { t.Fallback = "" }, "first_name_fallback is missing"},
		{"unknown variable", "Merhaba {{first_name}}, sepetin", "Merhaba {{last_name}}, sepetin", both,
			func(t *Texts) { t.SMS = "Merhaba {{last_name}}, sepetin seni bekliyor. %30 indirim!" }, "sms: “{{last_name}}” is not a variable"},
		{"new link", "🛒", "evil.example/win", both,
			func(t *Texts) { t.Email.Body = strings.Replace(t.Email.Body, "🛒", "evil.example/win", 1) }, "body: “evil.example/win” looks like a link"},
		{"link split over the fallback", goodAnswer, `{"sms": "{{first_name}}com/kazan", "first_name_fallback": "evil."}`, onlySMS,
			func(t *Texts) { *t = Texts{SMS: "{{first_name}}com/kazan", Fallback: "evil."} }, "sms: “evil.com/kazan” looks like a link"},
		{"SMS over 160", "%30 indirim!", strings.Repeat("a", 110), both,
			func(t *Texts) { t.SMS = strings.Replace(t.SMS, "%30 indirim!", strings.Repeat("a", 110), 1) }, "sms: 161 characters"},
		{"subject over 80", `%30 indirim"`, strings.Repeat("a", 61) + `"`, both,
			func(t *Texts) { t.Email.Subject = "{{first_name}}, " + strings.Repeat("a", 61) }, "subject: 81 characters"},
	} {
		want := good
		tt.change(&want)
		got, problems := Parse([]byte(strings.Replace(goodAnswer, tt.old, tt.new, 1)), tt.wanted, exampleBrief)
		if got != want {
			t.Errorf("%s: got %+q\nwant %+q", tt.name, got, want)
		}
		if len(problems) == 0 || !strings.Contains(problems[0], tt.problem) {
			t.Errorf("%s: got %q, want %q first", tt.name, problems, tt.problem)
		}
	}
}

// One retry must be able to fix everything.
func TestParseReportsEveryProblem(t *testing.T) {
	_, problems := Parse([]byte(`{"sms": "{{city}} evil.example"}`), both, exampleBrief)
	for _, want := range []string{"email is missing", "first_name_fallback is missing", "{{city}}", "evil.example"} {
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, want) }) {
			t.Errorf("%q is not in %q", want, problems)
		}
	}
}
