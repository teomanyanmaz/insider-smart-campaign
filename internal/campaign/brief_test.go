package campaign

import (
	"errors"
	"strings"
	"testing"
)

func TestCleanBrief(t *testing.T) {
	tests := []struct {
		name, raw, want string
		err             error
	}{
		{"plain", "İzmir'deki kullanıcılara yaz", "İzmir'deki kullanıcılara yaz", nil},
		{"outer spaces", " \n\t yaz \n", "yaz", nil},
		{"line breaks and tabs stay", "a\r\nb\rc\td\u2028e", "a\nb\nc\td\ne", nil},
		{"control characters", "ya\x00z\x1b[31m\x7f", "yaz[31m", nil},
		{"zero-width characters", "\ufeffİz\u200bm\u2060i\u200dr", "İzmir", nil},
		{"text direction override", "yaz\u202egizli\u202c", "yazgizli", nil},
		{"invisible tag characters", "yaz\U000E0053\U000E004D\U000E0053", "yaz", nil},
		{"invisible variation selectors", "yaz\ufe0f\U000E0101\U000E0102", "yaz", nil},
		{"invisible letters", "ya\u3164\u115fz", "yaz", nil},
		{"letters written as two characters", "I\u0307zmir, s\u0327ehir", "İzmir, şehir", nil},
		{"invalid UTF-8", "yaz\xff", "yaz\ufffd", nil},

		{"nothing", "", "", ErrEmptyBrief},
		{"only spaces", " \n\t\u00a0", "", ErrEmptyBrief},
		{"only invisible characters", "\u200b\u2060\U000E0041", "", ErrEmptyBrief},

		{"500 characters", strings.Repeat("ş", 500), strings.Repeat("ş", 500), nil},
		{"501 characters", strings.Repeat("ş", 501), "", ErrBriefTooLong},
		{"500 emoji", strings.Repeat("🛒", 500), strings.Repeat("🛒", 500), nil},
		{"500 letters written as two characters", strings.Repeat("s\u0327", 500), strings.Repeat("ş", 500), nil},
		{"500 characters after cleaning", "  " + strings.Repeat("a\u200b", 500) + "\n", strings.Repeat("a", 500), nil},
	}
	for _, tt := range tests {
		got, err := CleanBrief(tt.raw)
		if got != tt.want || !errors.Is(err, tt.err) {
			t.Errorf("%s: got %q, %v, want %q, %v", tt.name, got, err, tt.want, tt.err)
		}
	}
}
