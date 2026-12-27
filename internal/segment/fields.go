package segment

import "slices"

// Limits on the size of a rule.
const (
	MaxRuleBytes  = 64 << 10
	MaxConditions = 10
	maxDepth      = 4 // Rule, conditions, condition, value.
)

// Kind says what a condition's value looks like in JSON.
type Kind string

const (
	KindCities  Kind = "cities"   // ["İstanbul", "Ankara"]
	KindDaysAgo Kind = "days_ago" // {"days_ago": 30}
	KindPeriod  Kind = "period"   // {"period": "last_month"}
	KindNumber  Kind = "number"   // 3
	KindTrue    Kind = "true"     // true
)

// Operator is one way to compare a field. It decides the kind of value,
// because a date field can use a number of days or a period.
type Operator struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Kind  Kind   `json:"kind"`
}

// Field is something a rule can filter on. Min and Max limit the number in
// the value, for kinds that have one.
type Field struct {
	Name      string     `json:"name"`
	Label     string     `json:"label"`
	Unit      string     `json:"unit"`
	Operators []Operator `json:"operators"`
	Min       int64      `json:"min"`
	Max       int64      `json:"max"`
}

const (
	fieldCity          = "city"
	fieldAbandonedCart = "abandoned_cart"
	fieldPurchased     = "purchased"
	fieldNotPurchased  = "not_purchased"
	fieldOrderCount    = "order_count"
	fieldTotalSpent    = "total_spent"
	fieldAllUsers      = "all_users"
)

const (
	opIn     = "in"
	opNotIn  = "not_in"
	opSince  = "since"
	opDuring = "during"
	opGT     = "gt"
	opGTE    = "gte"
	opLT     = "lt"
	opLTE    = "lte"
	opIs     = "is"
)

var (
	when    = []Operator{{opSince, "in the last", KindDaysAgo}, {opDuring, "during", KindPeriod}}
	compare = []Operator{{opGT, "more than", KindNumber}, {opGTE, "at least", KindNumber},
		{opLT, "less than", KindNumber}, {opLTE, "at most", KindNumber}}
)

// Fields is everything a rule can use. Consent is left out on purpose: code
// adds it to every audience query, so no rule can remove it.
var Fields = []Field{
	{Name: fieldCity, Label: "City",
		Operators: []Operator{{opIn, "is one of", KindCities}, {opNotIn, "is not one of", KindCities}}},
	{Name: fieldAbandonedCart, Label: "Abandoned cart", Unit: "days", Operators: when, Min: 1, Max: 365},
	{Name: fieldPurchased, Label: "Ordered", Unit: "days", Operators: when, Min: 1, Max: 365},
	{Name: fieldNotPurchased, Label: "Did not order", Unit: "days", Operators: when, Min: 1, Max: 365},
	{Name: fieldOrderCount, Label: "Number of orders", Unit: "orders", Operators: compare, Max: 1000},
	{Name: fieldTotalSpent, Label: "Total spent", Unit: "TL", Operators: compare, Max: 1_000_000},
	{Name: fieldAllUsers, Label: "All users", Operators: []Operator{{opIs, "is", KindTrue}}},
}

func findField(name string) (Field, bool) {
	i := slices.IndexFunc(Fields, func(f Field) bool { return f.Name == name })
	if i < 0 {
		return Field{}, false
	}
	return Fields[i], true
}

func (f Field) findOperator(name string) (Operator, bool) {
	i := slices.IndexFunc(f.Operators, func(o Operator) bool { return o.Name == name })
	if i < 0 {
		return Operator{}, false
	}
	return f.Operators[i], true
}
