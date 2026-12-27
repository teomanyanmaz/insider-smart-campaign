// Package campaign turns a marketer's brief into a campaign draft.
package campaign

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// MaxBriefLength is counted in characters after cleaning.
const MaxBriefLength = 500

var (
	ErrEmptyBrief   = errors.New("the brief is empty")
	ErrBriefTooLong = errors.New("the brief is too long")
)

// CleanBrief removes what the marketer can't see and checks the length. A long
// brief is rejected, not cut, because cutting could drop a criterion.
func CleanBrief(raw string) (string, error) {
	brief := cleanText(raw)
	switch n := utf8.RuneCountInString(brief); {
	case n == 0:
		return "", ErrEmptyBrief
	case n > MaxBriefLength:
		return "", ErrBriefTooLong
	}
	return brief, nil
}

var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// cleanText removes control and invisible characters, which can hide
// instructions from the marketer but not from the AI. Line breaks and tabs
// stay. Joined emoji fall apart into single ones, which is harmless here.
func cleanText(raw string) string {
	visible := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.In(r, unicode.C, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) {
			return -1
		}
		return r
	}, lineBreaks.Replace(raw))
	// Some systems write "ş" as two characters. Without this it would count
	// twice and not match the same word typed elsewhere.
	return strings.TrimSpace(norm.NFC.String(visible))
}
