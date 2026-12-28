// Package content checks the texts of a campaign. What the AI wrote and what the
// marketer typed go through the same checks.
package content

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	joiner     = '\u200d' // Joins several emoji into one, as in families.
	emojiStyle = '\ufe0f' // Asks for the coloured form, as in ❤️, ↔️ and 1️⃣.
)

var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// Plain removes control and invisible characters, which can hide something from
// the marketer. Line breaks and tabs stay. Joined emoji fall apart into single
// ones, so texts that are sent use Clean.
func Plain(raw string) string {
	return visible(raw, false)
}

// Clean is Plain for texts that are sent: it keeps emoji in one piece.
func Clean(raw string) string {
	return visible(raw, true)
}

func visible(raw string, keepEmoji bool) string {
	var b strings.Builder
	var last rune // The last one that was kept.
	for _, r := range lineBreaks.Replace(raw) {
		switch {
		case r == '\n' || r == '\t':
		case keepEmoji && r == emojiStyle && (isEmoji(last) || unicode.Is(unicode.Sm, last) || strings.ContainsRune("0123456789#*", last)):
		case keepEmoji && r == joiner && (isEmoji(last) || last == emojiStyle):
		case unicode.In(r, unicode.C, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point):
			continue
		}
		b.WriteRune(r)
		last = r
	}
	// Some systems write "ş" as two characters. Without this it would count
	// twice and not match the same word typed elsewhere.
	return strings.TrimSpace(norm.NFC.String(b.String()))
}

// isEmoji also accepts other symbols, which does no harm here. Sk holds the skin
// tones.
func isEmoji(r rune) bool {
	return unicode.In(r, unicode.So, unicode.Sk)
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
