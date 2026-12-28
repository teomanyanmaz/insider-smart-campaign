package content

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// readPieces joins what was streamed for each field.
func readPieces(pieces ...string) Texts {
	var reader StreamReader
	got := map[Field]string{}
	for _, piece := range pieces {
		for _, p := range reader.Read([]byte(piece)) {
			got[p.Field] += p.Text
		}
	}
	return Texts{SMS: got[FieldSMS], Email: Email{got[FieldSubject], got[FieldBody]}, Fallback: got[FieldFallback]}
}

// Everything that could go wrong at the end of a piece: letters of two to four
// bytes, escaped letters and emoji, quotes, and text that looks like JSON.
const trickyAnswer = ` { "first_name_fallback" : "de\u011ferli \"dostum\"" , "s\u006ds":"Ayşe \ud83d\uded2🛒 {\"sms\": \"x\"}, \\\\ \/ €",
	"email":{"body":"a\r\n\tb\\","subject":"Konu: \u0130ndirim, [yeni]"}}`

var trickyTexts = Texts{
	SMS:      "Ayşe 🛒🛒 {\"sms\": \"x\"}, \\\\ / €",
	Email:    Email{Subject: "Konu: İndirim, [yeni]", Body: "a\r\n\tb\\"},
	Fallback: "değerli \"dostum\"",
}

func TestStreamedTextIsTheSameWhereverAPieceEnds(t *testing.T) {
	for _, tt := range []struct {
		name, answer string
		want         Texts
	}{
		{"tricky", trickyAnswer, trickyTexts},
		{"ordinary", goodAnswer, Texts{
			SMS:      "Merhaba {{first_name}}, sepetin seni bekliyor. %30 indirim!",
			Email:    Email{"{{first_name}}, %30 indirim", "Merhaba {{first_name}},\n\nSepetin seni bekliyor. 🛒"},
			Fallback: "değerli müşterimiz",
		}},
	} {
		if got := readPieces(tt.answer); got != tt.want {
			t.Errorf("%s in one piece: got %+q, want %+q", tt.name, got, tt.want)
		}
		if got := readPieces(strings.Split(tt.answer, "")...); got != tt.want {
			t.Errorf("%s letter by letter: got %+q", tt.name, got)
		}
		var single []string
		for i := range len(tt.answer) {
			single = append(single, tt.answer[i:i+1])
			for j := i; j <= len(tt.answer); j++ {
				if got := readPieces(tt.answer[:i], tt.answer[i:j], tt.answer[j:]); got != tt.want {
					t.Fatalf("%s cut at %d and %d: got %+q", tt.name, i, j, got)
				}
			}
		}
		if got := readPieces(single...); got != tt.want {
			t.Errorf("%s byte by byte: got %+q", tt.name, got)
		}
	}
	if texts, problems := Parse([]byte(trickyAnswer), both, ""); texts.SMS != trickyTexts.SMS {
		t.Errorf("Parse reads another text: %+q, %q", texts, problems)
	}
}

func TestStreamReaderReturnsTextsInOrder(t *testing.T) {
	var reader StreamReader
	got := reader.Read([]byte(`{"sms": "", "email": {"subject": "Ko", "body": "Me"}, "first_name_fallback": "do`))
	want := []Piece{{FieldSubject, "Ko"}, {FieldBody, "Me"}, {FieldFallback, "do"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := reader.Read([]byte(`stum`)); !slices.Equal(got, []Piece{{FieldFallback, "stum"}}) {
		t.Errorf("then got %q", got)
	}
}

func TestOnlyTheTextsAreStreamed(t *testing.T) {
	for _, answer := range []string{
		``, `Here is your "sms": "hello"`, `"sms"`, `["sms", "a"]`, `{"SMS": "a"}`, `{"sms": ["a", "b"]}`, `{"sms": {"text": "a"}}`,
		`{"sms": 5, "approved": "yes"}`, `{"texts": {"sms": "a"}}`, `{"email": "a"}`, `{"email": {"sms": "a", "bcc": "x"}}`,
		`{"email": [{"subject": "a"}]}`, `{"subject": "a", "body": "b"}`, `{"email.subject": "a"}`,
		`}}]]:,`, `{]}[`, `{"sms"`, `{"sms":`,
	} {
		if got := readPieces(answer); got != (Texts{}) {
			t.Errorf("%s: got %+q", answer, got)
		}
	}
}

func TestBrokenLettersDontStopTheStream(t *testing.T) {
	for answer, want := range map[string]string{
		`{"sms": "a\ud83dz"}`:            "a\ufffdz",
		`{"sms": "a\ud83d"}`:             "a\ufffd",
		`{"sms": "a\ud83d\nb"}`:          "a\ufffd\nb",
		`{"sms": "a\ude00b"}`:            "a\ufffdb",
		`{"sms": "a\ud83d\u0062"}`:       "a\ufffdb",
		`{"sms": "a\uzzzzb"}`:            "a\ufffdb",
		"{\"sms\": \"a\xffb\"}":          "a\ufffdb",
		`{"sms": "a\ud83d\ud83d"}`:       "a\ufffd\ufffd",
		"{\"x\":\"\xc3\",\"sms\":\"b\"}": "b",
	} {
		if got := readPieces(answer).SMS; got != want {
			t.Errorf("%q: got %+q, want %+q", answer, got, want)
		}
	}
}

// The AI is untrusted, so nothing it sends may crash the server or keep it busy.
func TestStreamReaderSurvivesAnything(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	parts := []string{`{`, `}`, `[`, `]`, `"`, `:`, `,`, `\`, `u`, `d83d`, `sms`, `email`, `body`, "ş", "\xf0\x9f", " "}
	for range 20_000 {
		var pieces []string
		for range random.IntN(30) {
			pieces = append(pieces, parts[random.IntN(len(parts))])
		}
		if whole, split := readPieces(strings.Join(pieces, "")), readPieces(pieces...); whole != split {
			t.Fatalf("%q: got %+q in pieces and %+q at once", pieces, split, whole)
		}
	}

	begin := time.Now()
	for _, answer := range []string{
		`{"sms": "` + strings.Repeat("a", MaxOutputBytes),
		strings.Repeat("[", MaxOutputBytes),
		strings.Repeat(`{"a":`, MaxOutputBytes/10) + strings.Repeat(`"",`, MaxOutputBytes/6),
	} {
		readPieces(answer)
		readPieces(strings.Split(answer, "")...)
	}
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("took %s", took)
	}
}
