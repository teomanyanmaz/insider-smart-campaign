package content

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Name is a first name in the audience and how many people with it can be
// reached on each channel. It is empty for users without one.
type Name struct {
	FirstName  string
	SMS, Email int
}

// Length is how long a text gets once the names are filled in.
type Length struct {
	Limit      int
	Recipients int
	TooLong    int    // How many of the recipients get a text over the limit.
	Longest    string // The longest text anyone gets.
}

// Measure fills in the name of everyone who can be reached. Without recipients
// the longest text is the one with the fallback.
func (t Texts) Measure(names []Name) (sms, subject Length) {
	return measure(t.SMS, t.Fallback, MaxSMSLength, names, func(n Name) int { return n.SMS }),
		measure(t.Email.Subject, t.Fallback, MaxSubjectLength, names, func(n Name) int { return n.Email })
}

func measure(text, fallback string, limit int, names []Name, recipients func(Name) int) Length {
	result := Length{Limit: limit}
	longest := -1
	for _, name := range names {
		people := recipients(name)
		if people == 0 {
			continue
		}
		filled := Fill(text, name.FirstName, fallback)
		length := utf8.RuneCountInString(filled)
		result.Recipients += people
		if length > limit {
			result.TooLong += people
		}
		if length > longest {
			longest, result.Longest = length, filled
		}
	}
	if result.Recipients == 0 {
		result.Longest = Fill(text, "", fallback)
	}
	return result
}

// The letters of a normal SMS. The second list takes two places each. One
// letter outside of them, such as "ş", makes the whole SMS hold fewer.
const (
	gsmLetters = "@£$¥èéùìòÇ\nØøÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡" +
		"ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"
	gsmDouble = "^{}\\[~]|€"
)

// SMSParts is how many SMS a text is billed as. Phones join them again, so this
// is only about cost.
func SMSParts(text string) int {
	size, single, joined := gsmSize, 160, 153
	if strings.ContainsFunc(text, func(r rune) bool { return gsmSize(r) == 0 }) {
		size, single, joined = utf16.RuneLen, 70, 67
	}
	total, parts, used := 0, 1, 0
	for _, r := range text {
		n := size(r)
		total += n
		if used+n > joined { // A letter is never split over two parts.
			parts++
			used = 0
		}
		used += n
	}
	if total <= single {
		return 1
	}
	return parts
}

// MostSMSParts is the most parts any recipient gets. That isn't always the
// longest SMS, because a short name with "ş" can cost more than a long one.
func (t Texts) MostSMSParts(names []Name) int {
	if !t.HasSMS() {
		return 0
	}
	most := 0
	for _, name := range names {
		if name.SMS > 0 {
			most = max(most, SMSParts(Fill(t.SMS, name.FirstName, t.Fallback)))
		}
	}
	if most == 0 { // Nobody can be reached.
		return SMSParts(Fill(t.SMS, "", t.Fallback))
	}
	return most
}

func gsmSize(r rune) int {
	switch {
	case strings.ContainsRune(gsmLetters, r):
		return 1
	case strings.ContainsRune(gsmDouble, r):
		return 2
	}
	return 0
}
