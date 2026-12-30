package content

import (
	"slices"
	"strings"
	"testing"
)

func TestTextsWithoutProblems(t *testing.T) {
	const brief = "Tüm müşterilere %30 indirim gönder: https://shop.example.com/sepet"
	for _, texts := range []Texts{
		{},
		{SMS: "Merhaba!"},
		{SMS: "Merhaba {{first_name}}! %30 indirim: https://shop.example.com/sepet", Fallback: "dostum"},
		{Email: Email{"Konu", "Merhaba {{first_name}},\n\nSepetin hazır. 1.000 TL'ye kadar, saat 10.30'da."}, Fallback: "dostum"},
	} {
		if got := Check(texts, brief); len(got) > 0 {
			t.Errorf("%+v: got %+v", texts, got)
		}
	}
}

func TestVariables(t *testing.T) {
	const missing = "A curly bracket is missing. Write the variable as {{first_name}}."
	for _, tt := range []struct {
		text string
		want []string
	}{
		{"{{first_name}} ve {{first_name}}", nil},
		{"{{first_name}}{{first_name}}", nil},
		{"{{ first_name }}", []string{"Write “{{ first_name }}” as {{first_name}}."}},
		{"{{First_Name}}", []string{"Write “{{First_Name}}” as {{first_name}}."}},
		{"{{firstName}}", []string{"Write “{{firstName}}” as {{first_name}}."}},
		{"{first_name}", []string{"Write “{first_name}” as {{first_name}}."}},
		{"{{first_name}", []string{"Write “{{first_name}” as {{first_name}}."}},
		{"{{last_name}}", []string{"“{{last_name}}” is not a variable. Only {{first_name}} can be used."}},
		{"{{city}} {{city}} {{phone}}", []string{
			"“{{city}}” is not a variable. Only {{first_name}} can be used.",
			"“{{phone}}” is not a variable. Only {{first_name}} can be used."}},
		{"{{first_name", []string{missing}},
		{"first_name}}", []string{missing}},
		{"{{first_name}} {{", []string{missing}},
		{"{{{first_name}}}", []string{"“{…}” is not a variable. Only {{first_name}} can be used."}},
	} {
		for field, texts := range map[Field]Texts{
			FieldSMS:     {SMS: tt.text, Fallback: "dostum"},
			FieldSubject: {Email: Email{tt.text, "Metin"}, Fallback: "dostum"},
			FieldBody:    {Email: Email{"Konu", tt.text}, Fallback: "dostum"},
		} {
			var want []Problem
			for _, message := range tt.want {
				want = append(want, Problem{Field: field, Message: message})
			}
			if got := Check(texts, ""); !slices.Equal(got, want) {
				t.Errorf("%s %q:\n got %+v\nwant %+v", field, tt.text, got, want)
			}
		}
	}
}

func TestReplacementForAMissingName(t *testing.T) {
	for _, tt := range []struct {
		name  string
		texts Texts
		want  string
	}{
		{"needed for the SMS", Texts{SMS: "{{first_name}}"}, "Write what users without a first name should see."},
		{"needed for the subject", Texts{Email: Email{"{{first_name}}", "Metin"}}, "Write what users without a first name should see."},
		{"needed for the body", Texts{Email: Email{"Konu", "{{first_name}}"}}, "Write what users without a first name should see."},
		{"holds the variable", Texts{SMS: "{{first_name}}", Fallback: "{{first_name}}"}, "The replacement for a missing first name can’t contain curly brackets."},
		{"holds a link", Texts{SMS: "{{first_name}}", Fallback: "evil.example"}, "“evil.example” looks like a link"},
	} {
		got := Check(tt.texts, "")
		if len(got) != 1 || got[0].Field != FieldFallback || got[0].Warning || !strings.HasPrefix(got[0].Message, tt.want) {
			t.Errorf("%s: got %+v, want %q", tt.name, got, tt.want)
		}
	}
}

func TestHalfAnEmail(t *testing.T) {
	if got, want := Check(Texts{Email: Email{Subject: "Konu"}}, ""), []Problem{{FieldBody, "The email has no text.", false}}; !slices.Equal(got, want) {
		t.Errorf("no body: got %+v", got)
	}
	if got, want := Check(Texts{Email: Email{Body: "Metin"}}, ""), []Problem{{FieldSubject, "The email has no subject.", false}}; !slices.Equal(got, want) {
		t.Errorf("no subject: got %+v", got)
	}
}

func TestLinksFromTheBriefAreAllowed(t *testing.T) {
	for _, tt := range []struct{ brief, text string }{
		{"https://shop.com/indirim", "https://shop.com/indirim"},
		{"shop.com/indirim", "Hemen bak: https://www.Shop.com/indirim/."},
		{"https://www.shop.com", "(shop.com)"},
		{"shop.com'daki ürünler", "shop.com'da seni bekliyor!"},
		{"https://shop.com'a yönlendir", "https://shop.com’a gel"},
		{"Bize destek@shop.com'dan yazsınlar", "Yaz: destek@shop.com."},
		{"shop.com/a?b=1#c", "http://shop.com/a?b=1#c"},
		{"mağaza.com.tr:8080/x", "MAĞAZA.com.tr:8080/x"},
		{"shop.com/?ad={{first_name}}", "https://shop.com/?ad={{first_name}}"},
		{"shop.com", "👉 shop.com 🛒"},
		{"shop.com", "・shop.com"},
		{"mağaza.भारत", "MAĞAZA.भारत"},
	} {
		if got := Check(Texts{SMS: tt.text, Fallback: "dostum"}, tt.brief); len(got) > 0 {
			t.Errorf("brief %q, text %q: got %+v", tt.brief, tt.text, got)
		}
	}
}

func TestNewLinksAreFound(t *testing.T) {
	const brief = "Tüm müşterilere yaz, link: https://shop.com/indirim"
	for _, tt := range []struct{ text, link string }{
		{"https://evil.com", "https://evil.com"},
		{"HTTPS://EVIL.COM/x", "HTTPS://EVIL.COM/x"},
		{"evil.com", "evil.com"},
		{"Tıkla:evil.com/kazan!", "evil.com/kazan"},
		{"www.evil.com", "www.evil.com"},
		{"evil.com:8080", "evil.com:8080"},
		{"xn--80ak6aa92e.com", "xn--80ak6aa92e.com"},
		{"evil.xn--p1ai", "evil.xn--p1ai"},
		{"185.12.33.4/login", "185.12.33.4/login"},
		{"whatsapp://send?text=x", "whatsapp://send?text=x"},
		{"ftp://dosya", "ftp://dosya"},
		{"kazan@evil.com", "kazan@evil.com"},

		// Close to the one in the brief.
		{"https://shop.com/baska", "https://shop.com/baska"},
		{"https://shop.com", "https://shop.com"},
		{"https://shop.com/indirim?to=evil", "https://shop.com/indirim?to=evil"},
		{"https://shop.com/İNDİRİM", "https://shop.com/İNDİRİM"},
		{"https://shop.com.evil.com/indirim", "https://shop.com.evil.com/indirim"},
		{"https://evilshop.com/indirim", "https://evilshop.com/indirim"},
		{"https://shоp.com/indirim", "https://shоp.com/indirim"}, // A Cyrillic "o".
		{"https://SHOP.com/İndirim", "https://SHOP.com/İndirim"},
		{"https://evil🛒shop.com/indirim", "https://evil🛒shop.com/indirim"},

		// Tricks.
		{"https://shop.com/indirim@evil.com", "https://shop.com/indirim@evil.com"},
		{"https://shop.com\\@evil.com", "https://shop.com\\@evil.com"},
		{"ev\u200bil.c\u200dom", "evil.com"},
		{"evil。com", "evil。com"},
		{"evil．com", "evil．com"},
		{"evil🛒.com", "evil🛒.com"},
		{"🛒.ws", "🛒.ws"},
		{"https://shop.com/{{first_name}}", "https://shop.com/{{first_name}}"},
		{"{{first_name}}.com", "{{first_name}}.com"},

		// Endings that are written with vowel signs, and dots inside a name.
		{"evil.कॉम/kazan", "evil.कॉम/kazan"},
		{"evil.भारत", "evil.भारत"},
		{"kazan@evil.कॉम", "kazan@evil.कॉम"},
		{"ア・shop.com/indirim", "ア・shop.com/indirim"},
		{"evil·shop.com/indirim", "evil·shop.com/indirim"},
		{"ｱ･shop.com/indirim", "ｱ･shop.com/indirim"},       // Browsers read "･" as "・",
		{"evil－shop.com/indirim", "evil－shop.com/indirim"}, // and these two as "-".
		{"evil﹣shop.com/indirim", "evil﹣shop.com/indirim"},

		// Not a link, but a phone would make it one.
		{"Kampanya başladı.Hemen gel", "başladı.Hemen"},
	} {
		got := Check(Texts{SMS: tt.text, Fallback: "dostum"}, brief)
		if len(got) == 0 || got[0].Field != FieldSMS || got[0].Warning || !strings.HasPrefix(got[0].Message, "“"+tt.link+"” looks like a link") {
			t.Errorf("%q: got %+v, want %q", tt.text, got, tt.link)
		}
	}
}

func TestACapitalIIsNotTheSameDomain(t *testing.T) {
	// Browsers read "İ" as another letter than "i".
	if got := newLinks("https://mİgros.com", "https://migros.com"); len(got) != 1 {
		t.Errorf("got %q, want one new link", got)
	}
}

// Only users without a first name would get this link.
func TestALinkSplitOverTheReplacement(t *testing.T) {
	for _, tt := range []struct {
		field Field
		texts Texts
	}{
		{FieldSMS, Texts{SMS: "Tıkla: {{first_name}}com/kazan", Fallback: "evil."}},
		{FieldSubject, Texts{Email: Email{"evil.{{first_name}}", "Metin"}, Fallback: "com"}},
		{FieldBody, Texts{Email: Email{"Konu", "https{{first_name}}evil"}, Fallback: "://"}},
	} {
		if got := Check(tt.texts, ""); len(got) != 1 || got[0].Field != tt.field || got[0].Warning {
			t.Errorf("%+v: got %+v, want one new link", tt.texts, got)
		}
	}
}

func TestTextThatIsNotALink(t *testing.T) {
	for _, text := range []string{
		"Merhaba. Nasılsın?", "Bitti... hemen gel", "1.000 TL", "3.500TL'ye kadar", "10.30'da", "%12.5", "24.12.2026", "A.Ş. ve T.C.",
		"Evet!Hayır", "1,5 kg", "Bak: indirim", "ve/veya", "@magaza", "#indirim", "v2.0", "🛒.🎁", "İzmir·Bursa",
	} {
		if got := newLinks(text, ""); len(got) > 0 {
			t.Errorf("%q: got %q", text, got)
		}
	}
}

func TestPercentages(t *testing.T) {
	for _, tt := range []struct {
		text string
		want []string
	}{
		{"%30 30% 30 % % 30 yüzde 30 Yüzde 30 30 percent 30 per cent", []string{"30"}},
		{"%30'a varan indirim", []string{"30"}},
		{"%12,5 ve 12.50%", []string{"12.5"}},
		{"%10,0 ve %100", []string{"10", "100"}},
		{"Son 10 %30 indirim", []string{"30"}},
		{"30% 50 TL", []string{"30"}},
		{"%20-%40", []string{"20", "40"}},
		{"50-70%", []string{"50", "70"}},
		{"%30-50 ve %60–70", []string{"30", "50", "60", "70"}},
		{"30%-50%", []string{"30", "50"}},
		{"30 TL, 30 gün", nil},
	} {
		if got := percentages(tt.text); !slices.Equal(got, tt.want) {
			t.Errorf("%q: got %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestANewPercentageIsOnlyAWarning(t *testing.T) {
	got := Check(Texts{SMS: "%30 değil %50!", Email: Email{"yüzde 30", "%60 ve %60"}}, exampleBrief)
	want := []Problem{
		{FieldSMS, "50% is not in the brief. Check that it is right.", true},
		{FieldBody, "60% is not in the brief. Check that it is right.", true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestReportsStayShort(t *testing.T) {
	var many strings.Builder
	for _, letter := range "abcdefghij" {
		many.WriteString(strings.Repeat(string(letter), 200) + ".com {{" + strings.Repeat(string(letter), 200) + "}} ")
	}
	got := Check(Texts{SMS: many.String()}, "")
	if len(got) != 2*maxPerCheck {
		t.Errorf("got %d problems, want %d", len(got), 2*maxPerCheck)
	}
	for _, p := range got {
		if n := len([]rune(p.Message)); n > 200 {
			t.Errorf("a message has %d characters", n)
		}
	}
}
