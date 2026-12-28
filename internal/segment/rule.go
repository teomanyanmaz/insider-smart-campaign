package segment

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// Rule is a validated segment rule. Only Parse can fill it, so a query is
// never built from unchecked input.
type Rule struct {
	conditions []condition
}

// condition holds the value that belongs to its operator's kind. The other
// value fields stay empty.
type condition struct {
	field, op string
	cities    []string
	daysAgo   int64
	period    Period
	number    int64
}

// ErrMalformed means the input does not have the shape of a rule.
var ErrMalformed = errors.New("malformed rule")

// InvalidError lists what is wrong with a rule that has the right shape.
type InvalidError struct {
	Problems []Problem
}

// Problem describes one mistake. Condition is the position in the rule,
// starting at 0, or nil when the problem is about the whole rule.
type Problem struct {
	Condition *int   `json:"condition"`
	Message   string `json:"message"`
}

func (e *InvalidError) Error() string {
	messages := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		messages[i] = p.Message
		if p.Condition != nil {
			messages[i] = fmt.Sprintf("condition %d: %s", *p.Condition+1, p.Message)
		}
	}
	return "invalid rule: " + strings.Join(messages, "; ")
}

// Parse validates a JSON rule. Its source does not matter: Claude, the rule
// editor and stored campaigns are all untrusted. It returns ErrMalformed or an
// *InvalidError when the rule can't be used.
func Parse(data []byte) (Rule, error) {
	if len(data) > MaxRuleBytes {
		return Rule{}, fmt.Errorf("%w: larger than %d bytes", ErrMalformed, MaxRuleBytes)
	}
	if err := checkDepth(data); err != nil {
		return Rule{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	var input struct {
		Conditions []struct {
			Field string         `json:"field"`
			Op    string         `json:"op"`
			Value jsontext.Value `json:"value"`
		} `json:"conditions"`
	}
	if err := unmarshalStrict(data, &input); err != nil {
		return Rule{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}

	var problems []Problem
	ruleProblem := func(message string) { problems = append(problems, Problem{Message: message}) }
	switch n := len(input.Conditions); {
	case n == 0:
		// An empty rule must not turn into "everyone".
		ruleProblem("Add at least one condition.")
	case n > MaxConditions:
		return Rule{}, &InvalidError{[]Problem{{Message: fmt.Sprintf("Use at most %d conditions.", MaxConditions)}}}
	}

	rule := Rule{}
	seen := map[[2]string]bool{}
	for i, in := range input.Conditions {
		c, problem := parseCondition(in.Field, in.Op, in.Value)
		key := [2]string{in.Field, in.Op}
		if problem == "" && seen[key] {
			problem = "This field and comparison are already used. Change the first one instead."
		}
		if problem != "" {
			problems = append(problems, Problem{Condition: &i, Message: problem})
			continue
		}
		seen[key] = true
		rule.conditions = append(rule.conditions, c)
	}
	if len(input.Conditions) > 1 && slices.ContainsFunc(rule.conditions, func(c condition) bool { return c.field == fieldAllUsers }) {
		ruleProblem("\"All users\" can't be combined with other conditions.")
	}
	if len(problems) > 0 {
		return Rule{}, &InvalidError{problems}
	}
	return rule, nil
}

// Uses reports whether a condition of the rule is about this field.
func (r Rule) Uses(field string) bool {
	return slices.ContainsFunc(r.conditions, func(c condition) bool { return c.field == field })
}

// MarshalJSON writes the rule in the format that Parse reads. An unparsed rule
// is refused, so that it is never stored.
func (r Rule) MarshalJSON() ([]byte, error) {
	if len(r.conditions) == 0 {
		return nil, errors.New("write segment rule: no conditions")
	}
	type output struct {
		Field string `json:"field"`
		Op    string `json:"op"`
		Value any    `json:"value"`
	}
	conditions := make([]output, len(r.conditions))
	for i, c := range r.conditions {
		value, err := c.value()
		if err != nil {
			return nil, fmt.Errorf("write segment rule: %w", err)
		}
		conditions[i] = output{c.field, c.op, value}
	}
	return json.Marshal(map[string]any{"conditions": conditions})
}

func (c condition) value() (any, error) {
	field, _ := findField(c.field)
	operator, _ := field.findOperator(c.op)
	switch operator.Kind {
	case KindCities:
		return c.cities, nil
	case KindDaysAgo:
		return map[string]int64{"days_ago": c.daysAgo}, nil
	case KindPeriod:
		return map[string]string{"period": c.period.Name}, nil
	case KindNumber:
		return c.number, nil
	case KindTrue:
		return true, nil
	}
	return nil, fmt.Errorf("unknown condition %q %q", c.field, c.op)
}

// parseCondition returns the problem in words for the marketer, or "" if the
// condition is valid.
func parseCondition(fieldName, op string, value jsontext.Value) (condition, string) {
	field, ok := findField(fieldName)
	if !ok {
		return condition{}, fmt.Sprintf("Unknown field %s.", quote(fieldName))
	}
	operator, ok := field.findOperator(op)
	if !ok {
		return condition{}, fmt.Sprintf("%s can't be compared with %s.", field.Label, quote(op))
	}
	c := condition{field: fieldName, op: op}
	switch operator.Kind {
	case KindCities:
		if unmarshalStrict(value, &c.cities) != nil || len(c.cities) == 0 {
			return condition{}, "Choose at least one city."
		}
		return c, checkCities(c.cities)
	case KindDaysAgo:
		var v struct {
			DaysAgo *int64 `json:"days_ago"`
		}
		if unmarshalStrict(value, &v) != nil || v.DaysAgo == nil || !field.allows(*v.DaysAgo) {
			return condition{}, fmt.Sprintf("Enter a whole number of days from %d to %d.", field.Min, field.Max)
		}
		c.daysAgo = *v.DaysAgo
	case KindPeriod:
		var v struct {
			Period string `json:"period"`
		}
		if unmarshalStrict(value, &v) != nil {
			return condition{}, "Choose one period from the list."
		}
		if c.period, ok = findPeriod(v.Period); !ok {
			return condition{}, fmt.Sprintf("Unknown period %s. Choose one from the list.", quote(v.Period))
		}
	case KindNumber:
		var v *int64
		if unmarshalStrict(value, &v) != nil || v == nil || !field.allows(*v) {
			return condition{}, fmt.Sprintf("Enter a whole number from %s to %s.", thousands(field.Min), thousands(field.Max))
		}
		c.number = *v
	case KindTrue:
		var v bool
		if unmarshalStrict(value, &v) != nil || !v {
			return condition{}, fmt.Sprintf("%s must be true.", field.Label)
		}
	default:
		return condition{}, fmt.Sprintf("%s can't be used.", field.Label)
	}
	return c, ""
}

func checkCities(cities []string) string {
	seen := map[string]bool{}
	for _, city := range cities {
		if !slices.Contains(Cities, city) {
			return fmt.Sprintf("Unknown city %s.", quote(city))
		}
		if seen[city] {
			return fmt.Sprintf("%s is listed twice.", city)
		}
		seen[city] = true
	}
	return ""
}

func (f Field) allows(n int64) bool {
	return n >= f.Min && n <= f.Max
}

// unmarshalStrict also rejects repeated keys and different casing, which the
// library does by default.
func unmarshalStrict(data []byte, into any) error {
	return json.Unmarshal(data, into, json.RejectUnknownMembers(true))
}

func checkDepth(data []byte) error {
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		_, err := decoder.ReadToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if decoder.StackDepth() > maxDepth {
			return fmt.Errorf("nested deeper than %d levels", maxDepth)
		}
	}
}

// quote shortens untrusted text before it goes into a message.
func quote(s string) string {
	const limit = 40
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit]) + "…"
	}
	return fmt.Sprintf("%q", s)
}
