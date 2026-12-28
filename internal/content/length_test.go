package content

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLimitsAfterFillingInNames(t *testing.T) {
	const long = "Şehrazat Gülbahar" // 17 characters.
	names := []Name{{"", 1, 2}, {"Can", 10, 20}, {long, 3, 4}}
	// text is n characters long once this name is in it.
	text := func(n int, name string) string {
		return Variable + strings.Repeat("ş", n-utf8.RuneCountInString(name))
	}
	for _, tt := range []struct {
		name                string
		n                   int // For the long name.
		sms, subject        int // How many are over the limit.
		smsText, subjectFor string
	}{
		{name: "all fit", n: 0},
		{name: "only the long name is over", n: 1, sms: 3, subject: 4},
		{name: "the fallback is over too", n: 1 + 17 - 6, sms: 4, subject: 6},
		{name: "everyone is over", n: 1 + 17 - 3, sms: 14, subject: 26},
	} {
		texts := Texts{SMS: text(MaxSMSLength+tt.n, long), Email: Email{Subject: text(MaxSubjectLength+tt.n, long)}, Fallback: "dostum"}
		sms, subject := texts.Measure(names)
		if want := (Length{MaxSMSLength, 14, tt.sms, Fill(texts.SMS, long, "")}); sms != want {
			t.Errorf("%s: sms = %+v, want %+v", tt.name, sms, want)
		}
		if want := (Length{MaxSubjectLength, 26, tt.subject, Fill(texts.Email.Subject, long, "")}); subject != want {
			t.Errorf("%s: subject = %+v, want %+v", tt.name, subject, want)
		}
	}
}

func TestMeasureCountsCharacters(t *testing.T) {
	for name, letter := range map[string]string{"Turkish letter": "ş", "emoji": "🛒", "letter": "a"} {
		for length, want := range map[int]int{159: 0, 160: 0, 161: 5} {
			sms, _ := Texts{SMS: strings.Repeat(letter, length)}.Measure([]Name{{"Can", 5, 0}})
			if sms.TooLong != want {
				t.Errorf("%d × %s: %d too long, want %d", length, name, sms.TooLong, want)
			}
		}
		for length, want := range map[int]int{80: 0, 81: 5} {
			_, subject := Texts{Email: Email{Subject: strings.Repeat(letter, length)}}.Measure([]Name{{"Can", 0, 5}})
			if subject.TooLong != want {
				t.Errorf("subject, %d × %s: %d too long, want %d", length, name, subject.TooLong, want)
			}
		}
	}
}

// Someone who can't get an SMS must not make it look too long.
func TestOnlyReachableNamesCount(t *testing.T) {
	texts := Texts{SMS: Variable, Email: Email{Subject: Variable}, Fallback: "dostum"}
	sms, subject := texts.Measure([]Name{{strings.Repeat("a", 200), 0, 1}, {"Can", 2, 0}})
	if want := (Length{MaxSMSLength, 2, 0, "Can"}); sms != want {
		t.Errorf("sms = %+v, want %+v", sms, want)
	}
	if want := (Length{MaxSubjectLength, 1, 1, strings.Repeat("a", 200)}); subject != want {
		t.Errorf("subject = %+v, want %+v", subject, want)
	}
}

func TestMeasureWithoutRecipients(t *testing.T) {
	sms, _ := Texts{SMS: "Merhaba {{first_name}}", Fallback: "dostum"}.Measure(nil)
	if want := (Length{MaxSMSLength, 0, 0, "Merhaba dostum"}); sms != want {
		t.Errorf("got %+v, want %+v", sms, want)
	}
}

func TestMostSMSParts(t *testing.T) {
	long := strings.Repeat("a", 80)
	for _, tt := range []struct {
		name  string
		texts Texts
		names []Name
		want  int
	}{
		{"no text", Texts{Fallback: "ş"}, []Name{{"Ali", 1, 1}}, 0},
		{"a short name with ş costs more than a long one", Texts{SMS: long + Variable}, []Name{{"Ayşe", 1, 0}, {"Alexandra", 1, 0}}, 2},
		{"nobody with ş gets an SMS", Texts{SMS: long + Variable}, []Name{{"Ayşe", 0, 1}, {"Alexandra", 1, 0}}, 1},
		{"the replacement has ş", Texts{SMS: long + Variable, Fallback: "arkadaş"}, []Name{{"", 1, 0}, {"Ali", 1, 0}}, 2},
		{"nobody can be reached", Texts{SMS: long + Variable, Fallback: "arkadaş"}, nil, 2},
	} {
		if got := tt.texts.MostSMSParts(tt.names); got != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestSMSParts(t *testing.T) {
	repeat := strings.Repeat
	for _, tt := range []struct {
		name, text string
		want       int
	}{
		{"nothing", "", 1},
		{"160 normal letters", repeat("a", 160), 1},
		{"161 normal letters", repeat("a", 161), 2},
		{"306 normal letters", repeat("a", 306), 2},
		{"307 normal letters", repeat("a", 307), 3},
		{"letters that Turkish shares", repeat("öüÖÜÇ", 32), 1},
		{"70 with ş", repeat("a", 69) + "ş", 1},
		{"71 with ş", repeat("a", 70) + "ş", 2},
		{"134 with ş", repeat("a", 133) + "ş", 2},
		{"135 with ş", repeat("a", 134) + "ş", 3},
		{"160 with ş", repeat("ş", 160), 3},
		{"80 euro signs", repeat("€", 80), 1},
		{"81 euro signs", repeat("€", 81), 2},
		{"a euro sign isn't split", repeat("a", 152) + "€" + repeat("a", 152), 3},
		{"35 emoji", repeat("🛒", 35), 1},
		{"36 emoji", repeat("🛒", 36), 2},
		{"an emoji isn't split", repeat("🛒", 67), 3},
	} {
		if got := SMSParts(tt.text); got != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, got, tt.want)
		}
	}
}
