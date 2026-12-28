// Package campaign turns a marketer's brief into a campaign draft.
package campaign

import (
	"errors"
	"unicode/utf8"

	"insider-campaign/internal/content"
)

// MaxBriefLength is counted in characters after cleaning.
const MaxBriefLength = 500

var (
	ErrEmptyBrief   = errors.New("the brief is empty")
	ErrBriefTooLong = errors.New("the brief is too long")
)

// CleanBrief removes what the marketer can't see, because it can hide
// instructions for the AI, and checks the length. A long brief is rejected, not
// cut, because cutting could drop a criterion.
func CleanBrief(raw string) (string, error) {
	brief := content.Plain(raw)
	switch n := utf8.RuneCountInString(brief); {
	case n == 0:
		return "", ErrEmptyBrief
	case n > MaxBriefLength:
		return "", ErrBriefTooLong
	}
	return brief, nil
}
