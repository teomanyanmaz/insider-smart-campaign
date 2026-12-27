package segment

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Describe explains the rule in plain words, one line per condition. A user
// must match every line. asOf must be the one the rule is compiled with, so
// that the text shows the dates that are really used.
func (r Rule) Describe(asOf time.Time) []string {
	lines := make([]string, len(r.conditions))
	for i, c := range r.conditions {
		lines[i] = c.describe(asOf)
	}
	return lines
}

func (c condition) describe(asOf time.Time) string {
	switch c.field {
	case fieldCity:
		if c.op == opNotIn {
			return "Does not live in " + joinOr(c.cities)
		}
		return "Lives in " + joinOr(c.cities)
	case fieldAbandonedCart:
		return "Added to the cart " + c.when(asOf) + " and ordered nothing since"
	case fieldPurchased:
		return "Ordered " + c.when(asOf)
	case fieldNotPurchased:
		return "Did not order " + c.when(asOf)
	case fieldOrderCount:
		return fmt.Sprintf("Number of orders is %s %s", operatorLabel(c.op), thousands(c.number))
	case fieldTotalSpent:
		return fmt.Sprintf("Total spent is %s %s TL", operatorLabel(c.op), thousands(c.number))
	default:
		return "All users"
	}
}

func (c condition) when(asOf time.Time) string {
	if c.op == opDuring {
		return c.period.describe(asOf)
	}
	return "in the last " + days(c.daysAgo)
}

func operatorLabel(name string) string {
	for _, o := range compare {
		if o.Name == name {
			return o.Label
		}
	}
	return name
}

func days(n int64) string {
	if n == 1 {
		return "24 hours"
	}
	return fmt.Sprintf("%d days", n)
}

func joinOr(items []string) string {
	last := len(items) - 1
	if last == 0 {
		return items[0]
	}
	return strings.Join(items[:last], ", ") + " or " + items[last]
}

func thousands(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	return fmt.Sprintf("%s,%03d", thousands(n/1000), n%1000)
}
