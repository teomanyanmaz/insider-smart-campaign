package store

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/seed"
	"insider-campaign/internal/testdb"
)

type totals struct {
	users, carts, orders int
	spent                int64 // In hundredths of a TL.
	sms, email           int   // Users with consent and an address.
	noPhone, noEmail     int
	noFirstName          int
}

func readTotals(t *testing.T, pool *pgxpool.Pool) totals {
	t.Helper()
	var got totals
	err := pool.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM cart_events),
		       (SELECT count(*) FROM orders), (SELECT (coalesce(sum(total_price), 0) * 100)::bigint FROM orders),
		       count(*) FILTER (WHERE sms_consent AND phone IS NOT NULL),
		       count(*) FILTER (WHERE email_consent AND email IS NOT NULL),
		       count(*) FILTER (WHERE phone IS NULL), count(*) FILTER (WHERE email IS NULL),
		       count(*) FILTER (WHERE first_name = '')
		FROM users`,
	).Scan(&got.users, &got.carts, &got.orders, &got.spent, &got.sms, &got.email, &got.noPhone, &got.noEmail, &got.noFirstName)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func emptyDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.Pool(t)
	if _, err := pool.Exec(t.Context(), "TRUNCATE users, cart_events, orders, messages RESTART IDENTITY"); err != nil {
		t.Fatal(err)
	}
	return pool
}

func addUser(t *testing.T, pool *pgxpool.Pool) (id int64) {
	t.Helper()
	err := pool.QueryRow(t.Context(), `
		INSERT INTO users (first_name, last_name, email, phone, city, sms_consent, email_consent, created_at)
		VALUES ('Ada', 'Test', 'ada@example.com', '+905009999999', 'İzmir', true, true, now())
		RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSeedUsers(t *testing.T) {
	pool := emptyDatabase(t)
	added, err := SeedUsers(t.Context(), pool)
	if err != nil || added != seed.UserCount {
		t.Fatalf("SeedUsers = %d, %v, want %d users", added, err, seed.UserCount)
	}

	var want totals
	users := seed.Users(time.Now())
	for _, u := range users {
		want.users++
		want.carts += len(u.CartAdds)
		want.orders += len(u.Orders)
		if u.SMSConsent && u.Phone != "" {
			want.sms++
		}
		if u.EmailConsent && u.Email != "" {
			want.email++
		}
		if u.Phone == "" {
			want.noPhone++
		}
		if u.Email == "" {
			want.noEmail++
		}
		if u.FirstName == "" {
			want.noFirstName++
		}
		for _, o := range u.Orders {
			want.spent += o.TotalPrice
		}
	}
	first := readTotals(t, pool)
	if first != want {
		t.Errorf("stored %+v, want %+v", first, want)
	}

	var name, city string
	last := users[len(users)-1]
	if err := pool.QueryRow(t.Context(), "SELECT first_name, city FROM users WHERE id = $1", last.ID).Scan(&name, &city); err != nil {
		t.Fatal(err)
	}
	if name != last.FirstName || city != last.City {
		t.Errorf("last user is %s from %s, want %s from %s", name, city, last.FirstName, last.City)
	}

	added, err = SeedUsers(t.Context(), pool)
	if err != nil || added != 0 {
		t.Errorf("second SeedUsers = %d, %v, want nothing added", added, err)
	}
	if second := readTotals(t, pool); second != first {
		t.Errorf("second run changed %+v to %+v", first, second)
	}

	if id := addUser(t, pool); id != seed.UserCount+1 {
		t.Errorf("next user got ID %d, want %d", id, seed.UserCount+1)
	}
}

func TestSeedUsersKeepsExistingData(t *testing.T) {
	pool := emptyDatabase(t)
	addUser(t, pool)
	added, err := SeedUsers(t.Context(), pool)
	if err != nil || added != 0 {
		t.Errorf("SeedUsers = %d, %v, want nothing added", added, err)
	}
	if got := readTotals(t, pool); got.users != 1 {
		t.Errorf("got %d users, want 1", got.users)
	}
}
