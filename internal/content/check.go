package content

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Field is one input on the page. The names are the ones in the JSON.
type Field string

const (
	FieldSMS      Field = "sms"
	FieldSubject  Field = "subject"
	FieldBody     Field = "body"
	FieldFallback Field = "first_name_fallback"
)

// Problem is something wrong with a text, explained for the marketer. It blocks
// approval, unless it is only a warning.
type Problem struct {
	Field   Field
	Message string
	Warning bool
}

// Limits on what one check reports, because the AI can write anything.
const (
	maxPerCheck    = 5
	maxQuoteLength = 60
)

// Check looks for problems that don't depend on the recipients. Texts must be
// cleaned. A channel without any text is not a problem here, because only the
// campaign knows whether that channel is selected.
func Check(t Texts, brief string) []Problem {
	brief = Plain(brief)
	var problems []Problem
	report := func(field Field, warning bool, messages []string) {
		for i, message := range messages {
			if i == maxPerCheck {
				break
			}
			problems = append(problems, Problem{field, message, warning})
		}
	}

	linkInFallback := len(newLinks(Plain(t.Fallback), brief)) > 0 // Reported there.
	for _, part := range []struct {
		field Field
		text  string
	}{{FieldSMS, t.SMS}, {FieldSubject, t.Email.Subject}, {FieldBody, t.Email.Body}, {FieldFallback, t.Fallback}} {
		text := Plain(part.text) // Nothing invisible may split a link in two.
		if part.field == FieldFallback {
			if strings.ContainsAny(text, "{}") {
				report(part.field, false, []string{"The replacement for a missing first name can’t contain curly brackets."})
			}
		} else {
			report(part.field, false, wrongVariables(text))
		}
		links := newLinks(text, brief)
		if len(links) == 0 && !linkInFallback {
			// "{{first_name}}com" is a link when the fallback is "evil.".
			links = newLinks(Fill(text, "", t.Fallback), Fill(brief, "", t.Fallback))
		}
		report(part.field, false, links)
		report(part.field, true, newPercentages(text, brief))
	}

	if t.HasEmail() && t.Email.Subject == "" {
		report(FieldSubject, false, []string{"The email has no subject."})
	}
	if t.HasEmail() && t.Email.Body == "" {
		report(FieldBody, false, []string{"The email has no text."})
	}
	if t.Fallback == "" && strings.Contains(t.SMS+t.Email.Subject+t.Email.Body, Variable) {
		report(FieldFallback, false, []string{"Write what users without a first name should see."})
	}
	return problems
}

var brackets = regexp.MustCompile(`\{+[^{}]*\}+`)

// wrongVariables reports every curly bracket that isn't part of the variable,
// because it would be sent as it is.
func wrongVariables(text string) []string {
	rest := strings.ReplaceAll(text, Variable, "…")
	var messages []string
	for _, found := range brackets.FindAllString(rest, -1) {
		letters := strings.Map(func(r rune) rune {
			if !unicode.IsLetter(r) {
				return -1
			}
			return unicode.ToLower(r)
		}, found)
		message := fmt.Sprintf("%s is not a variable. Only %s can be used.", quote(found), Variable)
		if letters == "firstname" {
			message = fmt.Sprintf("Write %s as %s.", quote(found), Variable)
		}
		messages = addNew(messages, message)
	}
	if strings.ContainsAny(brackets.ReplaceAllString(rest, ""), "{}") {
		messages = append(messages, fmt.Sprintf("A curly bracket is missing. Write the variable as %s.", Variable))
	}
	return messages
}

// Some programs also accept other dots and emoji in a link, so those count too.
// Middle dots and wide hyphens can be inside a name. Without them, "ア・shop.com"
// would look like "shop.com". An ending such as ".कॉम" has vowel signs (\p{M}).
const (
	linkDot  = `[.\x{3002}\x{FF0E}\x{FF61}]`
	linkName = `[\p{L}\p{N}\p{So}\p{Sk}_][\p{L}\p{M}\p{N}\p{So}\p{Sk}_\x{B7}\x{30FB}\x{FF65}\x{FF0D}\x{FE63}-]*`
	linkEnd  = `\p{L}[\p{L}\p{M}]+`
	linkRest = `[^\s<>"“”'’]*`
)

// linkPattern finds everything a phone or mail program could make clickable:
// links with "://", email addresses, bare domains and IP addresses.
var linkPattern = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://` + linkRest +
	`|[^\s@<>"“”(),:;]+@(?:` + linkName + linkDot + `)+` + linkEnd +
	`|(?:` + linkName + linkDot + `)+(?:xn--[a-z0-9-]+|` + linkEnd + `)(?::\d+)?(?:[/?#]` + linkRest + `)?` +
	`|\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?(?:[/?#]` + linkRest + `)?`)

// anyName stands for the variable in a link. It is made of letters, because a
// name can become part of a link: "{{first_name}}.com".
const anyName = "ǂǂ"

func findLinks(text string) []string {
	return linkPattern.FindAllString(strings.ReplaceAll(text, Variable, anyName), -1)
}

// newLinks reports links that aren't in the brief. A missing space after a full
// stop also looks like one, so the message says how to fix that.
func newLinks(text, brief string) []string {
	var known []string
	for _, link := range findLinks(brief) {
		known = append(known, linkKey(link))
	}
	var messages []string
	for _, link := range findLinks(text) {
		if !slices.Contains(known, linkKey(link)) {
			shown := strings.ReplaceAll(trimLink(link), anyName, Variable)
			messages = addNew(messages, fmt.Sprintf(
				"%s looks like a link that is not in the brief. Remove it, or add a space if it isn’t a link.", quote(shown)))
		}
	}
	return messages
}

func trimLink(link string) string {
	return strings.TrimRight(link, ".,!?;:)]…")
}

var webScheme = regexp.MustCompile(`(?i)^https?://`)

// linkKey is equal for different ways to write the same link: "https://",
// "www." and the last slash don't matter, and neither do capitals in the domain.
func linkKey(link string) string {
	link = webScheme.ReplaceAllString(trimLink(link), "")
	host, rest := link, ""
	if i := strings.IndexAny(link, "/?#"); i >= 0 {
		host, rest = link[:i], link[i:]
	}
	// Browsers read "İ" as "i" with an extra dot, which is another domain than "i".
	host = strings.ToLower(strings.ReplaceAll(host, "İ", "i\u0307"))
	return strings.TrimPrefix(host, "www.") + strings.TrimSuffix(rest, "/")
}

// "10 %30 indirim" is 30%, so a "%" that starts the next number doesn't count.
// Ranges such as "%30-50" hold two.
var percentPattern = regexp.MustCompile(`(?i)(?:(\d+)[-–])?(\d+(?:[.,]\d+)?)%|%\s?(\d+(?:[.,]\d+)?)(?:[-–](\d+))?|(\d+(?:[.,]\d+)?)\s+%(?:\D|$)` +
	`|(\d+(?:[.,]\d+)?)\s*per\s?cent|yüzde\s+(\d+(?:[.,]\d+)?)`)

func percentages(text string) []string {
	var all []string
	for _, groups := range percentPattern.FindAllStringSubmatch(text, -1) {
		for _, number := range groups[1:] {
			number = strings.Replace(number, ",", ".", 1)
			if strings.Contains(number, ".") {
				number = strings.TrimRight(strings.TrimRight(number, "0"), ".")
			}
			if number != "" {
				all = addNew(all, number)
			}
		}
	}
	return all
}

// newPercentages reports percentages that aren't in the brief. It is a warning,
// because "%100 pamuk" can be fine.
func newPercentages(text, brief string) []string {
	known := percentages(brief)
	var messages []string
	for _, number := range percentages(text) {
		if !slices.Contains(known, number) {
			messages = append(messages, fmt.Sprintf("%s%% is not in the brief. Check that it is right.", number))
		}
	}
	return messages
}

func addNew(list []string, item string) []string {
	if slices.Contains(list, item) {
		return list
	}
	return append(list, item)
}

func quote(text string) string {
	if utf8.RuneCountInString(text) > maxQuoteLength {
		text = string([]rune(text)[:maxQuoteLength]) + "…"
	}
	return "“" + text + "”"
}
