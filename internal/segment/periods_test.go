package segment

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// at reads a Turkish date and time without using the code under test.
func at(t *testing.T, moment string) time.Time {
	t.Helper()
	parsed, err := time.Parse("2006-01-02 15:04:05 -07:00", moment+" +03:00")
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// The end is the first day after the period. All dates are written by hand.
func TestPeriodDates(t *testing.T) {
	type want struct{ from, end string }
	tests := []struct {
		name, asOf string
		periods    map[string]want
	}{
		{"a Sunday in December", "2026-12-27 15:00:00", map[string]want{
			"today":          {"2026-12-27", "2026-12-28"},
			"yesterday":      {"2026-12-26", "2026-12-27"},
			"this_week":      {"2026-12-21", "2026-12-28"},
			"last_week":      {"2026-12-14", "2026-12-21"},
			"this_month":     {"2026-12-01", "2027-01-01"},
			"last_month":     {"2026-11-01", "2026-12-01"},
			"this_year":      {"2026-01-01", "2027-01-01"},
			"last_year":      {"2025-01-01", "2026-01-01"},
			"january":        {"2026-01-01", "2026-02-01"},
			"november":       {"2026-11-01", "2026-12-01"},
			"december":       {"2026-12-01", "2027-01-01"},
			"last_january":   {"2026-01-01", "2026-02-01"},
			"last_november":  {"2026-11-01", "2026-12-01"},
			"last_december":  {"2025-12-01", "2026-01-01"},
			"spring":         {"2026-03-01", "2026-06-01"},
			"summer":         {"2026-06-01", "2026-09-01"},
			"autumn":         {"2026-09-01", "2026-12-01"},
			"winter":         {"2026-12-01", "2027-03-01"},
			"last_spring":    {"2026-03-01", "2026-06-01"},
			"last_summer":    {"2026-06-01", "2026-09-01"},
			"last_autumn":    {"2026-09-01", "2026-12-01"},
			"last_winter":    {"2025-12-01", "2026-03-01"},
			"last_september": {"2026-09-01", "2026-10-01"},
		}},
		{"a Monday", "2026-12-28 10:00:00", map[string]want{
			"this_week": {"2026-12-28", "2027-01-04"},
			"last_week": {"2026-12-21", "2026-12-28"},
		}},
		// Still 31 December in UTC.
		{"just after midnight on New Year's Day", "2027-01-01 00:30:00", map[string]want{
			"today":         {"2027-01-01", "2027-01-02"},
			"yesterday":     {"2026-12-31", "2027-01-01"},
			"this_week":     {"2026-12-28", "2027-01-04"},
			"last_week":     {"2026-12-21", "2026-12-28"},
			"this_month":    {"2027-01-01", "2027-02-01"},
			"last_month":    {"2026-12-01", "2027-01-01"},
			"this_year":     {"2027-01-01", "2028-01-01"},
			"last_year":     {"2026-01-01", "2027-01-01"},
			"january":       {"2027-01-01", "2027-02-01"},
			"last_january":  {"2026-01-01", "2026-02-01"},
			"december":      {"2026-12-01", "2027-01-01"},
			"last_december": {"2026-12-01", "2027-01-01"},
			"winter":        {"2026-12-01", "2027-03-01"},
			"last_winter":   {"2025-12-01", "2026-03-01"},
		}},
		{"in February, inside a winter that started last year", "2027-02-10 12:00:00", map[string]want{
			"winter":      {"2026-12-01", "2027-03-01"},
			"last_winter": {"2025-12-01", "2026-03-01"},
			"summer":      {"2026-06-01", "2026-09-01"},
		}},
		{"the last second of November", "2026-11-30 23:59:59", map[string]want{
			"november":      {"2026-11-01", "2026-12-01"},
			"last_november": {"2025-11-01", "2025-12-01"},
			"last_month":    {"2026-10-01", "2026-11-01"},
			"last_autumn":   {"2025-09-01", "2025-12-01"},
			"december":      {"2025-12-01", "2026-01-01"},
		}},
		{"the first moment of December", "2026-12-01 00:00:00", map[string]want{
			"november":      {"2026-11-01", "2026-12-01"},
			"last_november": {"2026-11-01", "2026-12-01"},
			"last_month":    {"2026-11-01", "2026-12-01"},
			"last_autumn":   {"2026-09-01", "2026-12-01"},
			"december":      {"2026-12-01", "2027-01-01"},
			"last_december": {"2025-12-01", "2026-01-01"},
			"yesterday":     {"2026-11-30", "2026-12-01"},
		}},
		{"a leap day", "2028-02-29 12:00:00", map[string]want{
			"today":         {"2028-02-29", "2028-03-01"},
			"this_month":    {"2028-02-01", "2028-03-01"},
			"last_february": {"2027-02-01", "2027-03-01"},
			"last_year":     {"2027-01-01", "2028-01-01"},
			"last_winter":   {"2026-12-01", "2027-03-01"},
		}},
		{"1 March after a leap day", "2028-03-01 09:00:00", map[string]want{
			"yesterday":   {"2028-02-29", "2028-03-01"},
			"last_winter": {"2027-12-01", "2028-03-01"},
		}},
	}

	// The result must not depend on where the app runs or how asOf is written.
	normal := time.Local
	t.Cleanup(func() { time.Local = normal })
	for _, zone := range []string{"UTC", "America/Los_Angeles", "Asia/Tokyo"} {
		location, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		time.Local = location
		for _, tt := range tests {
			for name, want := range tt.periods {
				p, ok := findPeriod(name)
				if !ok {
					t.Fatalf("no period %q", name)
				}
				from, end := p.dates(at(t, tt.asOf).In(location))
				if !from.Equal(at(t, want.from+" 00:00:00")) || !end.Equal(at(t, want.end+" 00:00:00")) {
					t.Errorf("%s, computer in %s: %s = %s to %s, want %s to %s", tt.name, zone, name, from, end, want.from, want.end)
				}
			}
		}
	}
}

// Each month must be the right one, also those the table above leaves out.
func TestEveryNamedMonth(t *testing.T) {
	asOf := at(t, "2026-12-27 15:00:00")
	names := []string{"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november"}
	for i, name := range names {
		for _, form := range []string{name, "last_" + name} {
			p, ok := findPeriod(form)
			if !ok {
				t.Errorf("no period %q", form)
				continue
			}
			from, end := p.dates(asOf)
			if !from.Equal(at(t, fmt.Sprintf("2026-%02d-01 00:00:00", i+1))) || !end.Equal(at(t, fmt.Sprintf("2026-%02d-01 00:00:00", i+2))) {
				t.Errorf("%s = %s to %s", form, from, end)
			}
		}
	}
}

func TestPeriodsInWords(t *testing.T) {
	const december, march = "2026-12-27 15:00:00", "2028-03-01 09:00:00"
	tests := []struct {
		field, period, asOf, want string
	}{
		{"purchased", "last_month", december, "Ordered last month (1–30 November 2026)"},
		{"not_purchased", "this_year", december, "Did not order this year (1 January – 27 December 2026, so far)"},
		{"abandoned_cart", "last_week", december, "Added to the cart last week (14–20 December 2026) and ordered nothing since"},
		{"purchased", "this_month", december, "Ordered this month (1–27 December 2026, so far)"},
		{"purchased", "today", december, "Ordered today (27 December 2026, so far)"},
		{"purchased", "yesterday", december, "Ordered yesterday (26 December 2026)"},
		{"purchased", "november", december, "Ordered in November (1–30 November 2026)"},
		{"purchased", "last_december", december, "Ordered last December (1–31 December 2025)"},
		{"purchased", "summer", december, "Ordered in summer (1 June – 31 August 2026)"},
		{"purchased", "last_winter", december, "Ordered last winter (1 December 2025 – 28 February 2026)"},
		{"purchased", "last_month", march, "Ordered last month (1–29 February 2028)"},
	}
	for _, tt := range tests {
		rule, err := Parse([]byte(one(tt.field, "during", `{"period": "`+tt.period+`"}`)))
		if err != nil {
			t.Errorf("%s: %v", tt.period, err)
			continue
		}
		// In UTC, to show that the text uses Turkish dates.
		if got := rule.Describe(at(t, tt.asOf).UTC()); !slices.Equal(got, []string{tt.want}) {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}
