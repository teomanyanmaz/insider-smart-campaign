package content

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Limits in characters. SMS and subject are checked after filling in names.
const (
	MaxSMSLength     = 160
	MaxSubjectLength = 80
	// MaxTextLength is for every single text, so that nobody can save a huge one.
	MaxTextLength = 5000
)

// MaxOutputBytes is the largest answer that is read from the AI.
const MaxOutputBytes = 64 << 10

// ErrTextTooLong means that a text is over MaxTextLength.
var ErrTextTooLong = errors.New("a text is too long")

// Variable is replaced by the first name of each recipient. It is the only one.
const Variable = "{{first_name}}"

// Texts is everything a campaign can send. A channel without a text is empty.
type Texts struct {
	SMS   string
	Email Email
	// Fallback replaces the first name of users who have none.
	Fallback string
}

// Email is plain text, never HTML.
type Email struct {
	Subject, Body string
}

// HasSMS reports whether there is an SMS text.
func (t Texts) HasSMS() bool { return t.SMS != "" }

// HasEmail reports whether any part of the email is written.
func (t Texts) HasEmail() bool { return t.Email != Email{} }

// Clean removes invisible characters and line breaks where they can't be. A long
// text is rejected, not cut.
func (t Texts) Clean() (Texts, error) {
	cleaned := Texts{
		SMS: Clean(t.SMS),
		// A line break in a subject could add its own email header.
		Email:    Email{Subject: oneLine(Clean(t.Email.Subject)), Body: Clean(t.Email.Body)},
		Fallback: oneLine(Clean(t.Fallback)),
	}
	for _, text := range []string{cleaned.SMS, cleaned.Email.Subject, cleaned.Email.Body, cleaned.Fallback} {
		if utf8.RuneCountInString(text) > MaxTextLength {
			return Texts{}, ErrTextTooLong
		}
	}
	return cleaned, nil
}

// Fill puts a first name into a text, or the fallback when there is none. It is
// done once, so a name that contains a variable stays as it is.
func Fill(text, firstName, fallback string) string {
	name := oneLine(Plain(firstName))
	if name == "" {
		name = fallback
	}
	return strings.ReplaceAll(text, Variable, name)
}

// Wanted says which texts the AI was asked for.
type Wanted struct {
	SMS, Email bool
}

// Parse reads the AI's answer. It returns every problem it finds, so that one
// retry can fix all of them. A broken answer gives no texts. An answer with
// problems that the marketer can fix gives both.
func Parse(data []byte, wanted Wanted, brief string) (Texts, []string) {
	if len(data) > MaxOutputBytes {
		return Texts{}, []string{fmt.Sprintf("the answer is larger than %d bytes", MaxOutputBytes)}
	}
	var output struct {
		SMS   *string `json:"sms"`
		Email *struct {
			Subject string `json:"subject"`
			Body    string `json:"body"`
		} `json:"email"`
		Fallback string `json:"first_name_fallback"`
	}
	if err := json.Unmarshal(data, &output, json.RejectUnknownMembers(true)); err != nil {
		return Texts{}, []string{"the answer does not have the required JSON format: " + err.Error()}
	}

	var problems []string
	for _, part := range []struct {
		name          string
		wanted, given bool
	}{{"sms", wanted.SMS, output.SMS != nil}, {"email", wanted.Email, output.Email != nil}} {
		if part.wanted && !part.given {
			problems = append(problems, part.name+" is missing")
		}
		if !part.wanted && part.given {
			problems = append(problems, part.name+" was not asked for")
		}
	}
	texts := Texts{Fallback: output.Fallback}
	if output.SMS != nil {
		texts.SMS = *output.SMS
	}
	if output.Email != nil {
		texts.Email = Email(*output.Email)
	}
	texts, err := texts.Clean()
	if err != nil {
		return Texts{}, append(problems, fmt.Sprintf("a text is longer than %d characters", MaxTextLength))
	}

	if output.SMS != nil && !texts.HasSMS() {
		problems = append(problems, "sms is empty")
	}
	if output.Email != nil && !texts.HasEmail() {
		problems = append(problems, "email is empty")
	}
	broken := len(problems) > 0
	if texts.Fallback == "" {
		problems = append(problems, "first_name_fallback is missing")
	}
	for _, p := range Check(texts, brief) {
		if !p.Warning {
			problems = append(problems, fmt.Sprintf("%s: %s", p.Field, p.Message))
		}
	}
	// Nobody's real name is known here. Those are checked for the whole audience.
	sms, subject := texts.Measure(nil)
	for _, part := range []struct {
		name   string
		length Length
	}{{"sms", sms}, {"subject", subject}} {
		if n := utf8.RuneCountInString(part.length.Longest); n > part.length.Limit {
			problems = append(problems, fmt.Sprintf("%s: %d characters with first_name_fallback filled in, but at most %d are allowed",
				part.name, n, part.length.Limit))
		}
	}
	if broken {
		return Texts{}, problems
	}
	return texts, problems
}
