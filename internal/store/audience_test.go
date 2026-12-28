package store

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/content"
	"insider-campaign/internal/seed"
	"insider-campaign/internal/segment"
)

var asOf = time.Date(2026, 12, 26, 9, 30, 0, 0, time.UTC)

const day = 24 * time.Hour

func parse(t *testing.T, rule string) segment.Rule {
	t.Helper()
	parsed, err := segment.Parse([]byte(rule))
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func rule(field, op, value string) string {
	return fmt.Sprintf(`{"conditions": [{"field": %q, "op": %q, "value": %s}]}`, field, op, value)
}

// addUsers fills an empty database with exactly these users.
func addUsers(t *testing.T, users []seed.User) *pgxpool.Pool {
	t.Helper()
	pool := emptyDatabase(t)
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error { return insertSeed(t.Context(), tx, users) })
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

// The expected side of the seed test is written without looking at the SQL.
func orderedSince(u seed.User, from time.Time) bool {
	return slices.ContainsFunc(u.Orders, func(o seed.Order) bool { return !o.OrderedAt.Before(from) })
}

func abandoned(u seed.User, daysAgo int) bool {
	if len(u.CartAdds) == 0 {
		return false
	}
	last := slices.MaxFunc(u.CartAdds, time.Time.Compare)
	return !last.Before(asOf.Add(-time.Duration(daysAgo)*day)) && !orderedSince(u, last)
}

// midnight is the start of a day in Turkey.
func midnight(date string) time.Time {
	parsed, err := time.Parse(time.RFC3339, date+"T00:00:00+03:00")
	if err != nil {
		panic(err)
	}
	return parsed
}

func between(at time.Time, first, end string) bool {
	return !at.Before(midnight(first)) && at.Before(midnight(end))
}

func orderedBetween(u seed.User, first, end string) bool {
	return slices.ContainsFunc(u.Orders, func(o seed.Order) bool { return between(o.OrderedAt, first, end) })
}

func abandonedBetween(u seed.User, first, end string) bool {
	return slices.ContainsFunc(u.CartAdds, func(at time.Time) bool { return between(at, first, end) && !orderedSince(u, at) })
}

func during(field, period string) string {
	return rule(field, "during", `{"period": "`+period+`"}`)
}

func spent(u seed.User) (total int64) {
	for _, o := range u.Orders {
		total += o.TotalPrice
	}
	return total
}

func TestCountAudienceOnTheFullSeed(t *testing.T) {
	users := seed.Users(asOf)
	db := New(addUsers(t, users))
	tests := []struct {
		rule    string
		matches func(seed.User) bool
	}{
		{rule("all_users", "is", `true`), func(seed.User) bool { return true }},
		{rule("city", "in", `["İstanbul"]`), func(u seed.User) bool { return u.City == "İstanbul" }},
		{rule("city", "in", `["Muş", "İzmir"]`), func(u seed.User) bool { return u.City == "Muş" || u.City == "İzmir" }},
		{rule("city", "not_in", `["İstanbul", "Ankara"]`), func(u seed.User) bool { return u.City != "İstanbul" && u.City != "Ankara" }},
		{rule("abandoned_cart", "since", `{"days_ago": 30}`), func(u seed.User) bool { return abandoned(u, 30) }},
		{rule("abandoned_cart", "since", `{"days_ago": 7}`), func(u seed.User) bool { return abandoned(u, 7) }},
		{rule("purchased", "since", `{"days_ago": 90}`), func(u seed.User) bool { return orderedSince(u, asOf.Add(-90*day)) }},
		{rule("not_purchased", "since", `{"days_ago": 90}`), func(u seed.User) bool { return !orderedSince(u, asOf.Add(-90*day)) }},
		{rule("order_count", "gt", `3`), func(u seed.User) bool { return len(u.Orders) > 3 }},
		{rule("order_count", "gte", `3`), func(u seed.User) bool { return len(u.Orders) >= 3 }},
		{rule("order_count", "lt", `1`), func(u seed.User) bool { return len(u.Orders) == 0 }},
		{rule("order_count", "lte", `3`), func(u seed.User) bool { return len(u.Orders) <= 3 }},
		{rule("total_spent", "gt", `5000`), func(u seed.User) bool { return spent(u) > 500000 }},
		{rule("total_spent", "gte", `5000`), func(u seed.User) bool { return spent(u) >= 500000 }},
		{rule("total_spent", "lt", `5000`), func(u seed.User) bool { return spent(u) < 500000 }},
		{rule("total_spent", "lte", `0`), func(u seed.User) bool { return spent(u) == 0 }},
		{`{"conditions": [
			{"field": "city", "op": "in", "value": ["İstanbul"]},
			{"field": "abandoned_cart", "op": "since", "value": {"days_ago": 30}}
		]}`, func(u seed.User) bool { return u.City == "İstanbul" && abandoned(u, 30) }},
		{`{"conditions": [
			{"field": "order_count", "op": "gte", "value": 2},
			{"field": "order_count", "op": "lt", "value": 5},
			{"field": "not_purchased", "op": "since", "value": {"days_ago": 60}},
			{"field": "city", "op": "not_in", "value": ["İzmir"]}
		]}`, func(u seed.User) bool {
			return len(u.Orders) >= 2 && len(u.Orders) < 5 && !orderedSince(u, asOf.Add(-60*day)) && u.City != "İzmir"
		}},

		// asOf is Saturday 26 December 2026, 12:30 in Turkey.
		{during("purchased", "today"), func(u seed.User) bool { return orderedBetween(u, "2026-12-26", "2026-12-27") }},
		{during("abandoned_cart", "yesterday"), func(u seed.User) bool { return abandonedBetween(u, "2026-12-25", "2026-12-26") }},
		{during("abandoned_cart", "this_week"), func(u seed.User) bool { return abandonedBetween(u, "2026-12-21", "2026-12-28") }},
		{during("purchased", "last_week"), func(u seed.User) bool { return orderedBetween(u, "2026-12-14", "2026-12-21") }},
		{during("not_purchased", "this_month"), func(u seed.User) bool { return !orderedBetween(u, "2026-12-01", "2027-01-01") }},
		{during("purchased", "last_month"), func(u seed.User) bool { return orderedBetween(u, "2026-11-01", "2026-12-01") }},
		{during("not_purchased", "last_month"), func(u seed.User) bool { return !orderedBetween(u, "2026-11-01", "2026-12-01") }},
		{during("abandoned_cart", "last_month"), func(u seed.User) bool { return abandonedBetween(u, "2026-11-01", "2026-12-01") }},
		{during("purchased", "last_december"), func(u seed.User) bool { return orderedBetween(u, "2025-12-01", "2026-01-01") }},
		{during("purchased", "summer"), func(u seed.User) bool { return orderedBetween(u, "2026-06-01", "2026-09-01") }},
		{during("purchased", "last_winter"), func(u seed.User) bool { return orderedBetween(u, "2025-12-01", "2026-03-01") }},
		{`{"conditions": [
			{"field": "purchased", "op": "during", "value": {"period": "last_year"}},
			{"field": "not_purchased", "op": "during", "value": {"period": "this_year"}}
		]}`, func(u seed.User) bool {
			return orderedBetween(u, "2025-01-01", "2026-01-01") && !orderedBetween(u, "2026-01-01", "2027-01-01")
		}},
	}
	for _, tt := range tests {
		want := Audience{AsOf: asOf, TotalUsers: len(users)}
		for _, u := range users {
			if !tt.matches(u) {
				continue
			}
			want.MatchedUsers++
			if u.SMSConsent && u.Phone != "" {
				want.SMS++
			}
			if u.EmailConsent && u.Email != "" {
				want.Email++
			}
		}
		if want.MatchedUsers == 0 {
			t.Errorf("%s matches nobody, so it proves nothing", tt.rule)
		}
		got, err := db.CountAudience(t.Context(), parse(t, tt.rule), asOf)
		if err != nil || got != want {
			t.Errorf("%s\n got %+v, %v\nwant %+v", tt.rule, got, err, want)
		}
	}
}

func customer(id int64, change func(*seed.User)) seed.User {
	u := seed.User{ID: id, FirstName: "Ada", LastName: "Test", City: "Van",
		Email: fmt.Sprintf("%d@example.com", id), Phone: fmt.Sprintf("+90500%07d", id),
		SMSConsent: true, EmailConsent: true, CreatedAt: asOf.Add(-1000 * day)}
	if change != nil {
		change(&u)
	}
	return u
}

func order(at time.Time, totalPrice int64) seed.Order {
	return seed.Order{OrderedAt: at, TotalPrice: totalPrice}
}

// Each case has one user, and says if the rule matches them.
func TestDatesAndLaterActivity(t *testing.T) {
	const (
		cart30     = `{"field": "abandoned_cart", "op": "since", "value": {"days_ago": 30}}`
		bought30   = `{"field": "purchased", "op": "since", "value": {"days_ago": 30}}`
		notBought  = `{"field": "not_purchased", "op": "since", "value": {"days_ago": 30}}`
		everyone   = `{"field": "all_users", "op": "is", "value": true}`
		spentGT    = `{"field": "total_spent", "op": "gt", "value": 1000}`
		spentGTE   = `{"field": "total_spent", "op": "gte", "value": 1000}`
		spentLT    = `{"field": "total_spent", "op": "lt", "value": 1000}`
		spentLTE   = `{"field": "total_spent", "op": "lte", "value": 1000}`
		oneOrMore  = `{"field": "order_count", "op": "gte", "value": 1}`
		overZero   = `{"field": "order_count", "op": "gt", "value": 0}`
		noOrders   = `{"field": "order_count", "op": "lte", "value": 0}`
		underOne   = `{"field": "order_count", "op": "lt", "value": 1}`
		exactlyOne = oneOrMore + `, {"field": "order_count", "op": "lte", "value": 1}`

		cartNov      = `{"field": "abandoned_cart", "op": "during", "value": {"period": "last_month"}}`
		cartDec      = `{"field": "abandoned_cart", "op": "during", "value": {"period": "this_month"}}`
		boughtNov    = `{"field": "purchased", "op": "during", "value": {"period": "last_month"}}`
		boughtDec    = `{"field": "purchased", "op": "during", "value": {"period": "this_month"}}`
		notBoughtNov = `{"field": "not_purchased", "op": "during", "value": {"period": "last_month"}}`
		notBoughtDec = `{"field": "not_purchased", "op": "during", "value": {"period": "this_month"}}`
	)
	edge, later := asOf.Add(-30*day), asOf.Add(5*day)
	november, december, january := midnight("2026-11-01"), midnight("2026-12-01"), midnight("2027-01-01")
	const instant = time.Microsecond // The smallest step the database stores.
	carts := func(at ...time.Time) func(*seed.User) { return func(u *seed.User) { u.CartAdds = at } }
	orders := func(all ...seed.Order) func(*seed.User) { return func(u *seed.User) { u.Orders = all } }
	cartAndOrder := func(cart, ordered time.Time) func(*seed.User) {
		return func(u *seed.User) { u.CartAdds, u.Orders = []time.Time{cart}, []seed.Order{order(ordered, 100)} }
	}
	created := func(at time.Time) func(*seed.User) { return func(u *seed.User) { u.CreatedAt = at } }

	tests := []struct {
		name       string
		conditions string
		user       func(*seed.User)
		matches    bool
	}{
		{"cart exactly 30 days ago", cart30, carts(edge), true},
		{"cart just over 30 days ago", cart30, carts(edge.Add(-time.Second)), false},
		{"cart at as_of", cart30, carts(asOf), true},
		{"cart after as_of", cart30, carts(asOf.Add(time.Second)), false},
		{"old cart and a cart after as_of", cart30, carts(edge.Add(-day), later), false},
		{"order before the cart", cart30, cartAndOrder(asOf.Add(-day), asOf.Add(-2*day)), true},
		{"order at the same moment as the cart", cart30, cartAndOrder(asOf.Add(-day), asOf.Add(-day)), false},
		{"order after the cart", cart30, cartAndOrder(asOf.Add(-2*day), asOf.Add(-day)), false},
		{"cart, then order after as_of", cart30, cartAndOrder(asOf.Add(-day), later), false},

		{"order exactly 30 days ago", bought30, orders(order(edge, 100)), true},
		{"order just over 30 days ago", bought30, orders(order(edge.Add(-time.Second), 100)), false},
		{"order at as_of", bought30, orders(order(asOf, 100)), true},
		{"order just after as_of", bought30, orders(order(asOf.Add(time.Second), 100)), false},
		{"order at as_of, at least 1", oneOrMore, orders(order(asOf, 100)), true},
		{"order just after as_of, at least 1", oneOrMore, orders(order(asOf.Add(time.Second), 100)), false},
		{"only order is after as_of", bought30, orders(order(later, 100)), false},
		{"not bought, order exactly 30 days ago", notBought, orders(order(edge, 100)), false},
		{"not bought, order just over 30 days ago", notBought, orders(order(edge.Add(-time.Second), 100)), true},
		{"not bought, order after as_of", notBought, orders(order(later, 100)), false},

		{"first order after as_of, at least 1", oneOrMore, orders(order(later, 100)), false},
		{"first order after as_of, more than 0", overZero, orders(order(later, 100)), false},
		{"first order after as_of, at most 0", noOrders, orders(order(later, 100)), false},
		{"first order after as_of, less than 1", underOne, orders(order(later, 100)), false},
		{"second order after as_of, exactly 1", exactlyOne, orders(order(edge, 100), order(later, 100)), false},
		{"one order, exactly 1", exactlyOne, orders(order(edge, 100)), true},

		{"exactly 1,000 TL, more than", spentGT, orders(order(edge, 100000)), false},
		{"1,000.01 TL, more than", spentGT, orders(order(edge, 100001)), true},
		{"exactly 1,000 TL, at least", spentGTE, orders(order(edge, 100000)), true},
		{"exactly 1,000 TL, less than", spentLT, orders(order(edge, 100000)), false},
		{"exactly 1,000 TL, at most", spentLTE, orders(order(edge, 100000)), true},
		{"passes 1,000 TL after as_of, more than", spentGT, orders(order(edge, 90000), order(later, 90000)), false},
		{"passes 1,000 TL after as_of, at least", spentGTE, orders(order(edge, 90000), order(later, 90000)), false},
		{"passes 1,000 TL after as_of, less than", spentLT, orders(order(edge, 90000), order(later, 90000)), false},
		{"passes 1,000 TL after as_of, at most", spentLTE, orders(order(edge, 90000), order(later, 90000)), false},

		{"last month, order just before it", boughtNov, orders(order(november.Add(-instant), 100)), false},
		{"last month, order in its first moment", boughtNov, orders(order(november, 100)), true},
		{"last month, order in its last moment", boughtNov, orders(order(december.Add(-instant), 100)), true},
		{"last month, order just after it", boughtNov, orders(order(december, 100)), false},
		{"this month, order just before it", boughtDec, orders(order(december.Add(-instant), 100)), false},
		{"this month, order in its first moment", boughtDec, orders(order(december, 100)), true},
		{"this month, order at as_of", boughtDec, orders(order(asOf, 100)), true},
		{"this month, order after as_of", boughtDec, orders(order(later, 100)), false},

		{"not last month, order just before it", notBoughtNov, orders(order(november.Add(-instant), 100)), true},
		{"not last month, order in its first moment", notBoughtNov, orders(order(november, 100)), false},
		{"not last month, order in its last moment", notBoughtNov, orders(order(december.Add(-instant), 100)), false},
		{"not last month, order just after it", notBoughtNov, orders(order(december, 100)), true},
		{"not last month, order after as_of", notBoughtNov, orders(order(later, 100)), true},
		{"not this month, order just before it", notBoughtDec, orders(order(december.Add(-instant), 100)), true},
		{"not this month, order after as_of", notBoughtDec, orders(order(later, 100)), false},
		{"not this month, order after as_of in the next month", notBoughtDec, orders(order(january.Add(day), 100)), false},

		{"last month, cart just before it", cartNov, carts(november.Add(-instant)), false},
		{"last month, cart in its first moment", cartNov, carts(november), true},
		{"last month, cart in its last moment", cartNov, carts(december.Add(-instant)), true},
		{"last month, cart just after it", cartNov, carts(december), false},
		{"last month, cart then and again this month", cartNov, carts(november.Add(day), december.Add(day)), true},
		{"last month, cart then and order this month", cartNov, cartAndOrder(november.Add(day), december.Add(day)), false},
		{"last month, cart then and order after as_of", cartNov, cartAndOrder(november.Add(day), later), false},
		{"this month, cart after as_of", cartDec, carts(later), false},

		{"user created at as_of", everyone, created(asOf), true},
		{"user created after as_of", everyone, created(asOf.Add(time.Second)), false},
	}
	var users []seed.User
	for i, tt := range tests {
		users = append(users, customer(int64(i+1), tt.user))
	}
	pool := addUsers(t, users)
	for i, tt := range tests {
		where, args, err := parse(t, `{"conditions": [`+tt.conditions+`]}`).Compile(asOf)
		if err != nil {
			t.Fatal(err)
		}
		var got bool
		query := fmt.Sprintf("SELECT EXISTS (SELECT FROM users u WHERE u.id = %d AND %s)", i+1, where)
		if err := pool.QueryRow(t.Context(), query, args...).Scan(&got); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got != tt.matches {
			t.Errorf("%s: matches = %v, want %v", tt.name, got, tt.matches)
		}
	}
}

func TestAWaitingDraftKeepsItsAudience(t *testing.T) {
	users := []seed.User{
		customer(1, func(u *seed.User) { u.CartAdds = []time.Time{asOf.Add(-29 * day)} }),
		customer(2, func(u *seed.User) { u.CartAdds = []time.Time{asOf.Add(-day)} }),
	}
	pool := addUsers(t, users)
	db := New(pool)
	draft := parse(t, rule("abandoned_cart", "since", `{"days_ago": 30}`))
	check := func(when string, want int) {
		t.Helper()
		got, err := db.CountAudience(t.Context(), draft, asOf)
		if err != nil || got.MatchedUsers != want {
			t.Errorf("%s: %d users match, %v, want %d", when, got.MatchedUsers, err, want)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	check("at first", 2)

	exec("INSERT INTO cart_events (user_id, added_at) VALUES (1, $1)", asOf.Add(3*day))
	exec(`INSERT INTO users (first_name, last_name, city, sms_consent, email_consent, created_at)
	      VALUES ('New', 'User', 'Van', true, true, $1)`, asOf.Add(3*day))
	check("after new carts and users", 2)

	exec("INSERT INTO orders (user_id, total_price, ordered_at) VALUES (2, 50, $1)", asOf.Add(4*day))
	check("after one of them bought", 1)
}

func TestReachNeedsConsentAndAnAddress(t *testing.T) {
	pool := addUsers(t, []seed.User{
		customer(1, nil),
		customer(2, func(u *seed.User) { u.SMSConsent = false }),
		customer(3, func(u *seed.User) { u.EmailConsent = false }),
		customer(4, func(u *seed.User) { u.Phone = "" }),
		customer(5, func(u *seed.User) { u.Email = "" }),
	})
	db := New(pool)
	everyone := parse(t, rule("all_users", "is", `true`))
	check := func(when string, want Audience) {
		t.Helper()
		if got, err := db.CountAudience(t.Context(), everyone, asOf); err != nil || got != want {
			t.Errorf("%s: got %+v, %v, want %+v", when, got, err, want)
		}
	}
	check("at first", Audience{AsOf: asOf, TotalUsers: 5, MatchedUsers: 5, SMS: 3, Email: 3})

	if _, err := pool.Exec(t.Context(), "UPDATE users SET sms_consent = false WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	check("after consent is withdrawn", Audience{AsOf: asOf, TotalUsers: 5, MatchedUsers: 5, SMS: 2, Email: 3})
}

func TestRecipientNames(t *testing.T) {
	named := func(name, city string, sms, email bool) func(*seed.User) {
		return func(u *seed.User) { u.FirstName, u.City, u.SMSConsent, u.EmailConsent = name, city, sms, email }
	}
	db := New(addUsers(t, []seed.User{
		customer(1, named("Can", "Van", true, true)),
		customer(2, named("Can", "Van", false, true)),
		customer(3, named("", "Van", true, false)),
		customer(4, named("No consent", "Van", false, false)),
		customer(5, named("Other city", "İzmir", true, true)),
		customer(6, func(u *seed.User) { u.FirstName, u.Phone, u.Email = "No address", "", "" }),
		customer(7, func(u *seed.User) { u.FirstName, u.CreatedAt = "Too new", asOf.Add(time.Second) }),
	}))
	reach, err := db.ReadReach(t.Context(), parse(t, rule("city", "in", `["Van"]`)), asOf)
	got := reach.Names()
	want := []content.Name{{FirstName: "", SMS: 1}, {FirstName: "Can", SMS: 1, Email: 2}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}

// The case example on the full seed, compared with a separate calculation in Go.
func TestLengthsOnTheFullSeed(t *testing.T) {
	users := seed.Users(asOf)
	db := New(addUsers(t, users))
	texts := content.Texts{SMS: content.Variable + strings.Repeat("ş", 154), Email: content.Email{Subject: content.Variable}, Fallback: "değerli müşterimiz"}
	for _, tt := range []struct {
		rule    string
		matches func(seed.User) bool
	}{
		{`{"conditions": [{"field": "city", "op": "in", "value": ["İstanbul"]}, {"field": "abandoned_cart", "op": "since", "value": {"days_ago": 30}}]}`,
			func(u seed.User) bool { return u.City == "İstanbul" && abandoned(u, 30) }},
		{rule("city", "in", `["Ankara"]`), func(u seed.User) bool { return u.City == "Ankara" }},
	} {
		var recipients, tooLong, emails int
		for _, u := range users {
			if !tt.matches(u) {
				continue
			}
			if u.EmailConsent && u.Email != "" {
				emails++
			}
			if u.SMSConsent && u.Phone != "" {
				recipients++
				if name := cmp.Or(u.FirstName, texts.Fallback); 154+len([]rune(name)) > content.MaxSMSLength {
					tooLong++
				}
			}
		}
		if tooLong == 0 || tooLong == recipients {
			t.Fatalf("%s: %d of %d are too long, which proves nothing", tt.rule, tooLong, recipients)
		}
		reach, err := db.ReadReach(t.Context(), parse(t, tt.rule), asOf)
		if err != nil {
			t.Fatal(err)
		}
		sms, subject := texts.Measure(reach.Names())
		if sms.Recipients != recipients || sms.TooLong != tooLong || subject.Recipients != emails {
			t.Errorf("%s: %d of %d SMS too long and %d emails, want %d of %d and %d",
				tt.rule, sms.TooLong, sms.Recipients, subject.Recipients, tooLong, recipients, emails)
		}
		audience, err := db.CountAudience(t.Context(), parse(t, tt.rule), asOf)
		if err != nil || audience.SMS != sms.Recipients || audience.Email != subject.Recipients {
			t.Errorf("%s: the names don't add up to the audience %+v, %v", tt.rule, audience, err)
		}
	}
}

func TestPreviewUsesTheDatabaseTime(t *testing.T) {
	pool := addUsers(t, []seed.User{customer(1, func(u *seed.User) { u.CreatedAt = time.Now().Add(-day) })})
	var before, after time.Time
	if err := pool.QueryRow(t.Context(), "SELECT now()").Scan(&before); err != nil {
		t.Fatal(err)
	}
	got, err := New(pool).PreviewAudience(t.Context(), parse(t, rule("all_users", "is", `true`)))
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), "SELECT now()").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if got.AsOf.Before(before) || got.AsOf.After(after) || got.MatchedUsers != 1 {
		t.Errorf("got %+v, want 1 user as of %s to %s", got, before, after)
	}
}

func TestSlowCountIsStopped(t *testing.T) {
	pool := addUsers(t, []seed.User{customer(1, nil)})
	db := New(pool)
	db.audienceTimeout = 100 * time.Millisecond
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), "LOCK TABLE users"); err != nil {
			return err
		}
		if _, err := db.ReadReach(t.Context(), parse(t, rule("all_users", "is", `true`)), asOf); !errors.Is(err, ErrTooSlow) {
			t.Errorf("people: err = %v, want ErrTooSlow", err)
		}
		_, err := db.CountAudience(t.Context(), parse(t, rule("all_users", "is", `true`)), asOf)
		return err
	})
	if !errors.Is(err, ErrTooSlow) {
		t.Errorf("err = %v, want ErrTooSlow", err)
	}
}
