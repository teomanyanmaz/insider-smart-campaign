package segment

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var sqlComparison = map[string]string{opGT: ">", opGTE: ">=", opLT: "<", opLTE: "<="}

// Compile turns the rule into a condition on the users table, aliased as u.
// asOf is always $1. Values are only ever passed as arguments.
//
// Everything counts up to asOf, so the audience stays the same while a draft
// waits. The exception is a later order: it can remove someone, never add them.
//
// The condition does not cover consent. internal/store adds that.
func (r Rule) Compile(asOf time.Time) (where string, args []any, err error) {
	if len(r.conditions) == 0 {
		return "", nil, errors.New("compile segment rule: no conditions")
	}
	args = []any{asOf}
	param := func(value any) string {
		args = append(args, value)
		return fmt.Sprintf("$%d", len(args))
	}

	parts := []string{"u.created_at <= $1"}
	for _, c := range r.conditions {
		part, err := c.compile(asOf, param)
		if err != nil {
			return "", nil, fmt.Errorf("compile segment rule: %w", err)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "\n  AND "), args, nil
}

func (c condition) compile(asOf time.Time, param func(any) string) (string, error) {
	switch c.field {
	case fieldCity:
		if c.op == opNotIn {
			return "u.city <> ALL(" + param(c.cities) + ")", nil
		}
		return "u.city = ANY(" + param(c.cities) + ")", nil

	case fieldAbandonedCart:
		return `EXISTS (SELECT FROM cart_events c WHERE c.user_id = u.id
      AND ` + c.window("c.added_at", asOf, param) + ` AND c.added_at <= $1
      AND NOT EXISTS (SELECT FROM orders o WHERE o.user_id = u.id AND o.ordered_at >= c.added_at))`, nil

	case fieldPurchased:
		return `EXISTS (SELECT FROM orders o WHERE o.user_id = u.id
      AND ` + c.window("o.ordered_at", asOf, param) + ` AND o.ordered_at <= $1)`, nil

	case fieldNotPurchased:
		return `NOT EXISTS (SELECT FROM orders o WHERE o.user_id = u.id
      AND ` + c.window("o.ordered_at", asOf, param) + `)`, nil

	case fieldOrderCount:
		return c.compileTotal("count(*)", param)

	case fieldTotalSpent:
		return c.compileTotal("coalesce(sum(o.total_price), 0)", param)

	case fieldAllUsers:
		return "true", nil
	}
	return "", fmt.Errorf("unknown field %q", c.field)
}

// window limits a column to the dates of the condition. It has no end when the
// dates run up to asOf, so that "did not order" can also see later orders. A
// period that has ended can't change anymore.
func (c condition) window(column string, asOf time.Time, param func(any) string) string {
	if c.op != opDuring {
		return column + " >= " + param(asOf.Add(-time.Duration(c.daysAgo)*24*time.Hour))
	}
	from, end := c.period.dates(asOf)
	sql := column + " >= " + param(from)
	if !end.After(asOf) {
		sql += " AND " + column + " < " + param(end)
	}
	return sql
}

func (c condition) compileTotal(total string, param func(any) string) (string, error) {
	comparison, ok := sqlComparison[c.op]
	if !ok {
		return "", fmt.Errorf("unknown comparison %q", c.op)
	}
	// Later orders could lift someone over a lower limit, so those ignore them.
	until := ""
	if c.op == opGT || c.op == opGTE {
		until = " AND o.ordered_at <= $1"
	}
	return fmt.Sprintf("(SELECT %s FROM orders o WHERE o.user_id = u.id%s) %s %s::bigint",
		total, until, comparison, param(c.number)), nil
}
