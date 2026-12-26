package segment

import (
	"fmt"
	"strconv"
	"strings"
)

// Describe explains the rule in plain words, one line per condition. A user
// must match every line.
func (r Rule) Describe() []string {
	lines := make([]string, len(r.conditions))
	for i, c := range r.conditions {
		lines[i] = c.describe()
	}
	return lines
}

func (c condition) describe() string {
	switch c.field {
	case fieldCity:
		if c.op == opNotIn {
			return "Does not live in " + joinOr(c.cities)
		}
		return "Lives in " + joinOr(c.cities)
	case fieldAbandonedCart:
		return fmt.Sprintf("Added to the cart in the last %s and ordered nothing since", days(c.daysAgo))
	case fieldPurchased:
		return "Ordered in the last " + days(c.daysAgo)
	case fieldNotPurchased:
		return "Did not order in the last " + days(c.daysAgo)
	case fieldOrderCount:
		return fmt.Sprintf("Number of orders is %s %s", operatorLabel(c.op), thousands(c.number))
	case fieldTotalSpent:
		return fmt.Sprintf("Total spent is %s %s TL", operatorLabel(c.op), thousands(c.number))
	default:
		return "All users"
	}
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
