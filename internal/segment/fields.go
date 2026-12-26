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
	KindNumber  Kind = "number"   // 3
	KindTrue    Kind = "true"     // true
)

// Operator is one way to compare a field.
type Operator struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// Field is something a rule can filter on. Min and Max limit the number in
// the value, for kinds that have one.
type Field struct {
	Name      string     `json:"name"`
	Label     string     `json:"label"`
	Kind      Kind       `json:"kind"`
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
	opIn    = "in"
	opNotIn = "not_in"
	opSince = "since"
	opGT    = "gt"
	opGTE   = "gte"
	opLT    = "lt"
	opLTE   = "lte"
	opIs    = "is"
)

var (
	since   = []Operator{{opSince, "in the last"}}
	compare = []Operator{{opGT, "more than"}, {opGTE, "at least"}, {opLT, "less than"}, {opLTE, "at most"}}
)

// Fields is everything a rule can use. Consent is left out on purpose: code
// adds it to every audience query, so no rule can remove it.
var Fields = []Field{
	{Name: fieldCity, Label: "City", Kind: KindCities,
		Operators: []Operator{{opIn, "is one of"}, {opNotIn, "is not one of"}}},
	{Name: fieldAbandonedCart, Label: "Abandoned cart", Kind: KindDaysAgo, Unit: "days", Operators: since, Min: 1, Max: 365},
	{Name: fieldPurchased, Label: "Ordered", Kind: KindDaysAgo, Unit: "days", Operators: since, Min: 1, Max: 365},
	{Name: fieldNotPurchased, Label: "Did not order", Kind: KindDaysAgo, Unit: "days", Operators: since, Min: 1, Max: 365},
	{Name: fieldOrderCount, Label: "Number of orders", Kind: KindNumber, Unit: "orders", Operators: compare, Max: 1000},
	{Name: fieldTotalSpent, Label: "Total spent", Kind: KindNumber, Unit: "TL", Operators: compare, Max: 1_000_000},
	{Name: fieldAllUsers, Label: "All users", Kind: KindTrue, Operators: []Operator{{opIs, "is"}}},
}

func findField(name string) (Field, bool) {
	i := slices.IndexFunc(Fields, func(f Field) bool { return f.Name == name })
	if i < 0 {
		return Field{}, false
	}
	return Fields[i], true
}

func (f Field) hasOperator(name string) bool {
	return slices.ContainsFunc(f.Operators, func(o Operator) bool { return o.Name == name })
}
