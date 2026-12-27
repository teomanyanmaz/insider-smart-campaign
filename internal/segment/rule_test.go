package segment

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func one(field, op, value string) string {
	return fmt.Sprintf(`{"conditions": [{"field": %q, "op": %q, "value": %s}]}`, field, op, value)
}

func TestParseAcceptsAndDescribes(t *testing.T) {
	tests := []struct {
		rule string
		want []string
	}{
		{`{"conditions": [
			{"field": "city", "op": "in", "value": ["İstanbul"]},
			{"field": "abandoned_cart", "op": "since", "value": {"days_ago": 30}}
		]}`, []string{"Lives in İstanbul", "Added to the cart in the last 30 days and ordered nothing since"}},
		{one("city", "in", `["İstanbul", "Ankara", "İzmir"]`), []string{"Lives in İstanbul, Ankara or İzmir"}},
		{one("city", "not_in", `["Muş", "Van"]`), []string{"Does not live in Muş or Van"}},
		{one("purchased", "since", `{"days_ago": 1}`), []string{"Ordered in the last 24 hours"}},
		{one("not_purchased", "since", `{"days_ago": 365}`), []string{"Did not order in the last 365 days"}},
		{one("order_count", "gt", `0`), []string{"Number of orders is more than 0"}},
		{one("order_count", "lte", `1000`), []string{"Number of orders is at most 1,000"}},
		{one("total_spent", "gte", `1000000`), []string{"Total spent is at least 1,000,000 TL"}},
		{one("total_spent", "lt", `1005`), []string{"Total spent is less than 1,005 TL"}},
		{one("all_users", "is", `true`), []string{"All users"}},
		{`{"conditions": [
			{"field": "order_count", "op": "gte", "value": 2},
			{"field": "order_count", "op": "lt", "value": 5}
		]}`, []string{"Number of orders is at least 2", "Number of orders is less than 5"}},
	}
	for _, tt := range tests {
		rule, err := Parse([]byte(tt.rule))
		if err != nil {
			t.Errorf("Parse(%s) = %v", tt.rule, err)
			continue
		}
		if got := rule.Describe(time.Now()); !slices.Equal(got, tt.want) {
			t.Errorf("Describe(%s) = %q, want %q", tt.rule, got, tt.want)
		}
	}
}

func TestParseRejectsTheWrongShape(t *testing.T) {
	tests := map[string]string{
		"empty input":       ``,
		"not JSON":          `everyone in İstanbul`,
		"SQL":               `SELECT * FROM users`,
		"a list":            `[]`,
		"text after rule":   one("all_users", "is", `true`) + ` DROP TABLE users`,
		"second rule":       one("all_users", "is", `true`) + one("all_users", "is", `true`),
		"extra key":         `{"conditions": [], "ignore_consent": true}`,
		"extra SQL key":     `{"conditions": [{"field": "all_users", "op": "is", "value": true, "sql": "1=1"}]}`,
		"other casing":      `{"Conditions": []}`,
		"repeated key":      `{"conditions": [{"field": "city", "field": "all_users", "op": "is", "value": true}]}`,
		"or group":          `{"or": [{"field": "all_users", "op": "is", "value": true}]}`,
		"nested conditions": `{"conditions": [{"conditions": [{"field": "all_users", "op": "is", "value": true}]}]}`,
		"field is a number": `{"conditions": [{"field": 1, "op": "is", "value": true}]}`,
		"too deep":          one("city", "in", `[["İstanbul"]]`),
		"two periods":       one("purchased", "during", `{"period": ["today", "yesterday"]}`),
		"very deep":         one("city", "in", strings.Repeat("[", 5000)+strings.Repeat("]", 5000)),
		"too large":         one("city", "in", `["`+strings.Repeat("a", MaxRuleBytes)+`"]`),
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(input)); !errors.Is(err, ErrMalformed) {
				t.Errorf("err = %v, want ErrMalformed", err)
			}
		})
	}
}

func TestParseRejectsInvalidConditions(t *testing.T) {
	tests := []struct {
		name, rule, message string
	}{
		{"unknown field", one("age", "gt", `18`), `Unknown field "age".`},
		{"SMS consent", one("sms_consent", "is", `false`), `Unknown field "sms_consent".`},
		{"email consent", one("email_consent", "is", `true`), `Unknown field "email_consent".`},
		{"no field", `{"conditions": [{}]}`, `Unknown field "".`},
		{"SQL as field", one("1=1; DROP TABLE users", "is", `true`), `Unknown field "1=1; DROP TABLE users".`},
		{"SQL as operator", one("order_count", ">= 0 OR 1=1 --", `1`), `Number of orders can't be compared with`},
		{"operator of another field", one("city", "gt", `["İstanbul"]`), `City can't be compared with "gt".`},
		{"SQL as city", one("city", "in", `["İstanbul'; DROP TABLE users; --"]`), `Unknown city`},
		{"unknown city", one("city", "in", `["İstanbul", "Paris"]`), `Unknown city "Paris".`},
		{"other spelling", one("city", "in", `["istanbul"]`), `Unknown city "istanbul".`},
		{"city twice", one("city", "in", `["Van", "Van"]`), `Van is listed twice.`},
		{"no cities", one("city", "in", `[]`), `Choose at least one city.`},
		{"null city list", one("city", "in", `null`), `Choose at least one city.`},
		{"null city", one("city", "in", `[null]`), `Unknown city "".`},
		{"city as text", one("city", "in", `"İstanbul"`), `Choose at least one city.`},
		{"0 days", one("purchased", "since", `{"days_ago": 0}`), `Enter a whole number of days from 1 to 365.`},
		{"366 days", one("purchased", "since", `{"days_ago": 366}`), `from 1 to 365.`},
		{"negative days", one("abandoned_cart", "since", `{"days_ago": -1}`), `from 1 to 365.`},
		{"half days", one("abandoned_cart", "since", `{"days_ago": 1.5}`), `from 1 to 365.`},
		{"days as text", one("abandoned_cart", "since", `{"days_ago": "30"}`), `from 1 to 365.`},
		{"null days", one("abandoned_cart", "since", `{"days_ago": null}`), `from 1 to 365.`},
		{"bare days", one("abandoned_cart", "since", `30`), `from 1 to 365.`},
		{"other unit", one("abandoned_cart", "since", `{"weeks_ago": 4}`), `from 1 to 365.`},
		{"two units", one("abandoned_cart", "since", `{"days_ago": 30, "weeks_ago": 4}`), `from 1 to 365.`},
		{"calendar date", one("purchased", "since", `"2026-12-01"`), `from 1 to 365.`},
		{"unknown period", one("purchased", "during", `{"period": "next_month"}`), `Unknown period "next_month".`},
		{"period in capitals", one("purchased", "during", `{"period": "November"}`), `Unknown period "November".`},
		{"calendar date as period", one("purchased", "during", `{"period": "2026-11"}`), `Unknown period "2026-11".`},
		{"SQL as period", one("not_purchased", "during", `{"period": "today'; DROP TABLE users; --"}`), `Unknown period`},
		{"null period", one("purchased", "during", `{"period": null}`), `Unknown period "".`},
		{"no period", one("purchased", "during", `{}`), `Unknown period "".`},
		{"period as a number", one("purchased", "during", `{"period": 11}`), `Choose one period`},
		{"bare period", one("purchased", "during", `"last_month"`), `Choose one period`},
		{"period with a year", one("purchased", "during", `{"period": "november", "year": 2025}`), `Choose one period`},
		{"period and days", one("purchased", "during", `{"period": "last_month", "days_ago": 30}`), `Choose one period`},
		{"days as a period", one("abandoned_cart", "during", `{"days_ago": 30}`), `Choose one period`},
		{"period as days", one("abandoned_cart", "since", `{"period": "last_month"}`), `from 1 to 365.`},
		{"period on another field", one("order_count", "during", `{"period": "last_month"}`), `can't be compared with "during".`},
		{"negative count", one("order_count", "gte", `-1`), `Enter a whole number from 0 to 1,000.`},
		{"count too high", one("order_count", "gte", `1001`), `from 0 to 1,000.`},
		{"overflow", one("total_spent", "gte", `99999999999999999999`), `from 0 to 1,000,000.`},
		{"fraction", one("total_spent", "gt", `99.5`), `from 0 to 1,000,000.`},
		{"null number", one("total_spent", "gt", `null`), `from 0 to 1,000,000.`},
		{"SQL as number", one("total_spent", "gt", `"0 OR 1=1"`), `from 0 to 1,000,000.`},
		{"not all users", one("all_users", "is", `false`), `All users must be true.`},
		{"no value", `{"conditions": [{"field": "all_users", "op": "is"}]}`, `All users must be true.`},
		{"same comparison twice", `{"conditions": [
			{"field": "order_count", "op": "gt", "value": 1},
			{"field": "order_count", "op": "gt", "value": 2}
		]}`, `already used`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.rule))
			invalid, ok := errors.AsType[*InvalidError](err)
			if !ok {
				t.Fatalf("err = %v, want an InvalidError", err)
			}
			last := invalid.Problems[len(invalid.Problems)-1]
			if last.Condition == nil || !strings.Contains(last.Message, tt.message) {
				t.Errorf("problem = %+v, want %q on a condition", last, tt.message)
			}
		})
	}
}

func TestParseRejectsWholeRule(t *testing.T) {
	var many []string
	for range MaxConditions + 1 {
		many = append(many, `{"field": "order_count", "op": "gt", "value": 1}`)
	}
	tests := []struct {
		name, rule, message string
	}{
		{"empty object", `{}`, "Add at least one condition."},
		{"null", `null`, "Add at least one condition."},
		{"no conditions", `{"conditions": []}`, "Add at least one condition."},
		{"null conditions", `{"conditions": null}`, "Add at least one condition."},
		{"too many", `{"conditions": [` + strings.Join(many, ",") + `]}`, "Use at most 10 conditions."},
		{"all users with a filter", `{"conditions": [
			{"field": "all_users", "op": "is", "value": true},
			{"field": "city", "op": "in", "value": ["Van"]}
		]}`, "can't be combined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.rule))
			invalid, ok := errors.AsType[*InvalidError](err)
			if !ok {
				t.Fatalf("err = %v, want an InvalidError", err)
			}
			if p := invalid.Problems[0]; p.Condition != nil || !strings.Contains(p.Message, tt.message) {
				t.Errorf("problem = %+v, want %q on the whole rule", p, tt.message)
			}
		})
	}
}

func TestParseReportsEveryProblem(t *testing.T) {
	_, err := Parse([]byte(`{"conditions": [
		{"field": "age", "op": "gt", "value": 18},
		{"field": "all_users", "op": "is", "value": true},
		{"field": "city", "op": "in", "value": []}
	]}`))
	invalid, ok := errors.AsType[*InvalidError](err)
	if !ok || len(invalid.Problems) != 3 {
		t.Fatalf("err = %v, want 3 problems", err)
	}
	if *invalid.Problems[0].Condition != 0 || *invalid.Problems[1].Condition != 2 || invalid.Problems[2].Condition != nil {
		t.Errorf("problems point at the wrong conditions: %v", err)
	}
}

func TestLongInputIsShortenedInMessages(t *testing.T) {
	_, err := Parse([]byte(one(strings.Repeat("ş", 10000), "is", `true`)))
	if err == nil || len(err.Error()) > 200 {
		t.Errorf("message is %d bytes long", len(err.Error()))
	}
}

// The field list goes to the rule editor and to Claude.
func TestFieldListDoesNotMentionConsent(t *testing.T) {
	list, err := json.Marshal(Fields)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(list)), "consent") {
		t.Errorf("field list mentions consent: %s", list)
	}
}

// Campaigns store rules as JSON, so nothing may change on the way.
func TestRulesSurviveBeingStored(t *testing.T) {
	values := map[Kind][]string{
		KindCities:  {`["İstanbul"]`, `["Van", "Ağrı", "Muş"]`},
		KindDaysAgo: {`{"days_ago": 1}`, `{"days_ago": 365}`},
		KindNumber:  {`0`, `7`, `1000`},
		KindTrue:    {`true`},
	}
	for _, p := range Periods {
		values[KindPeriod] = append(values[KindPeriod], fmt.Sprintf(`{"period": %q}`, p.Name))
	}
	rules := []string{`{"conditions": [
		{"field": "total_spent", "op": "lt", "value": 1000000},
		{"field": "city", "op": "not_in", "value": ["İzmir"]},
		{"field": "purchased", "op": "during", "value": {"period": "last_year"}},
		{"field": "purchased", "op": "since", "value": {"days_ago": 30}},
		{"field": "total_spent", "op": "gte", "value": 5}
	]}`}
	for _, field := range Fields {
		for _, op := range field.Operators {
			if len(values[op.Kind]) == 0 {
				t.Errorf("no test value for kind %q", op.Kind)
			}
			for _, value := range values[op.Kind] {
				rules = append(rules, one(field.Name, op.Name, value))
			}
		}
	}
	for _, input := range rules {
		rule, err := Parse([]byte(input))
		if err != nil {
			t.Fatalf("Parse(%s) = %v", input, err)
		}
		stored, err := json.Marshal(rule)
		if err != nil {
			t.Errorf("Marshal(%s) = %v", input, err)
			continue
		}
		if again, err := Parse(stored); err != nil || !reflect.DeepEqual(again, rule) {
			t.Errorf("%s was stored as %s and read as %+v, %v", input, stored, again, err)
		}
	}
}

func TestAnUnparsedRuleIsNotStored(t *testing.T) {
	if stored, err := json.Marshal(Rule{}); err == nil {
		t.Errorf("an empty rule was stored as %s", stored)
	}
}

func TestCompilePassesValuesAsArguments(t *testing.T) {
	asOf := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	rule, err := Parse([]byte(`{"conditions": [
		{"field": "city", "op": "in", "value": ["İstanbul"]},
		{"field": "abandoned_cart", "op": "since", "value": {"days_ago": 33}},
		{"field": "total_spent", "op": "gt", "value": 7777}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	where, args, err := rule.Compile(asOf)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"İstanbul", "33", "7777", "2026"} {
		if strings.Contains(where, value) {
			t.Errorf("SQL contains the value %s:\n%s", value, where)
		}
	}
	if len(args) != 4 || args[0] != asOf || args[2] != asOf.Add(-33*24*time.Hour) || args[3] != int64(7777) {
		t.Errorf("args = %v", args)
	}
}

func TestCompileRefusesAnUnparsedRule(t *testing.T) {
	if where, _, err := (Rule{}).Compile(time.Now()); err == nil {
		t.Errorf("an empty rule compiled to %q", where)
	}
}
