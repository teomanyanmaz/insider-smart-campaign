package segment

import (
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // The app's container has no time zone data.
)

// turkishTime decides when a day, week or month starts. It is the same for
// everyone, so a brief reaches the same people wherever the app runs.
var turkishTime = func() *time.Location {
	location, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		panic(err) // Can't happen, because the data is built in.
	}
	return location
}()

// Period is a calendar period a date field can use. The AI and the browser only
// send its name. The dates are always worked out here.
type Period struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Group string `json:"group"`

	unit unit
	// last means the most recent one that has ended. Otherwise it is the most
	// recent one that has started, even if it is still running.
	last   bool
	phrase string // How it reads in a sentence.
}

// unit is a kind of period, such as a week, or a named one, such as November.
// Its length is in days or in months.
type unit struct {
	days, months int
	firstMonth   time.Month // Only for months and seasons that have a name.
}

// Periods is every calendar period a rule can use.
var Periods = periods()

func periods() []Period {
	const general, months, seasons = "Days to years", "Months", "Seasons"
	day, week, month, year := unit{days: 1}, unit{days: 7}, unit{months: 1}, unit{months: 12}
	all := []Period{
		{Name: "today", Label: "Today", Group: general, unit: day},
		{Name: "yesterday", Label: "Yesterday", Group: general, unit: day, last: true},
		{Name: "this_week", Label: "This week", Group: general, unit: week},
		{Name: "last_week", Label: "Last week", Group: general, unit: week, last: true},
		{Name: "this_month", Label: "This month", Group: general, unit: month},
		{Name: "last_month", Label: "Last month", Group: general, unit: month, last: true},
		{Name: "this_year", Label: "This year", Group: general, unit: year},
		{Name: "last_year", Label: "Last year", Group: general, unit: year, last: true},
	}
	for i := range all {
		all[i].phrase = strings.ToLower(all[i].Label)
	}
	add := func(group, label string, u unit, last bool) {
		word := label
		if group == seasons {
			word = strings.ToLower(label) // English writes only months with a capital.
		}
		p := Period{Name: strings.ToLower(label), Label: label, Group: group, unit: u, last: last, phrase: "in " + word}
		if last {
			p.Name, p.Label, p.phrase = "last_"+p.Name, "Last "+word, "last "+word
		}
		all = append(all, p)
	}
	// Both forms are needed. In December, "December" and "last December" are a
	// year apart.
	for _, last := range []bool{false, true} {
		for m := time.January; m <= time.December; m++ {
			add(months, m.String(), unit{months: 1, firstMonth: m}, last)
		}
	}
	for _, last := range []bool{false, true} {
		add(seasons, "Spring", unit{months: 3, firstMonth: time.March}, last)
		add(seasons, "Summer", unit{months: 3, firstMonth: time.June}, last)
		add(seasons, "Autumn", unit{months: 3, firstMonth: time.September}, last)
		add(seasons, "Winter", unit{months: 3, firstMonth: time.December}, last)
	}
	return all
}

func findPeriod(name string) (Period, bool) {
	i := slices.IndexFunc(Periods, func(p Period) bool { return p.Name == name })
	if i < 0 {
		return Period{}, false
	}
	return Periods[i], true
}

// dates returns the first moment of the period and the first moment after it.
// The end can be later than asOf, when the period is still running.
func (p Period) dates(asOf time.Time) (from, end time.Time) {
	from = p.unit.latestStart(asOf.In(turkishTime))
	end = from.AddDate(0, p.unit.months, p.unit.days)
	if !p.last || !end.After(asOf) {
		return from, end
	}
	// Named periods come back once a year, the others right after each other.
	if p.unit.firstMonth != 0 {
		return from.AddDate(-1, 0, 0), end.AddDate(-1, 0, 0)
	}
	return from.AddDate(0, -p.unit.months, -p.unit.days), from
}

func (u unit) latestStart(now time.Time) time.Time {
	year, month, day := now.Date()
	switch {
	case u.firstMonth != 0:
		if month < u.firstMonth {
			year--
		}
		month, day = u.firstMonth, 1
	case u.months == 12:
		month, day = time.January, 1
	case u.months == 1:
		day = 1
	case u.days == 7:
		// Weeks start on Monday, but Go counts from Sunday.
		day -= (int(now.Weekday()) + 6) % 7
	}
	return time.Date(year, month, day, 0, 0, 0, 0, turkishTime)
}

// describe shows the marketer which dates the name stands for.
func (p Period) describe(asOf time.Time) string {
	from, end := p.dates(asOf)
	if end.After(asOf) {
		return fmt.Sprintf("%s (%s, so far)", p.phrase, dateRange(from, asOf.In(turkishTime)))
	}
	return fmt.Sprintf("%s (%s)", p.phrase, dateRange(from, end.AddDate(0, 0, -1)))
}

// dateRange includes both days and doesn't repeat a month or year.
func dateRange(first, last time.Time) string {
	const full = "2 January 2006"
	switch {
	case first.Year() != last.Year():
		return first.Format(full) + " – " + last.Format(full)
	case first.Month() != last.Month():
		return first.Format("2 January") + " – " + last.Format(full)
	case first.Day() != last.Day():
		return first.Format("2") + "–" + last.Format(full)
	}
	return last.Format(full)
}
