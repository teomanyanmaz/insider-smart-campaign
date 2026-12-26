// Package store holds the PostgreSQL queries.
package store

import (
	"context"
	"fmt"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/seed"
)

// SeedUsers adds the fake users and their history if there are no users yet.
// It returns how many users were added.
func SeedUsers(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	added := 0
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var hasUsers bool
		var now time.Time
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users), now()").Scan(&hasUsers, &now); err != nil {
			return err
		}
		if hasUsers {
			return nil
		}
		users := seed.Users(now)
		added = len(users)
		return insertSeed(ctx, tx, users)
	})
	if err != nil {
		return 0, fmt.Errorf("seed users: %w", err)
	}
	return added, nil
}

func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func insertSeed(ctx context.Context, tx pgx.Tx, users []seed.User) error {
	var userRows, cartRows, orderRows [][]any
	for _, u := range users {
		userRows = append(userRows, []any{u.ID, u.FirstName, u.LastName, orNull(u.Email), orNull(u.Phone), u.City,
			u.SMSConsent, u.EmailConsent, u.CreatedAt})
		for _, at := range u.CartAdds {
			cartRows = append(cartRows, []any{u.ID, at})
		}
		for _, o := range u.Orders {
			total := pgtype.Numeric{Int: big.NewInt(o.TotalPrice), Exp: -2, Valid: true}
			orderRows = append(orderRows, []any{u.ID, total, o.OrderedAt})
		}
	}

	for _, t := range []struct {
		name    string
		columns []string
		rows    [][]any
	}{
		{"users", []string{"id", "first_name", "last_name", "email", "phone", "city",
			"sms_consent", "email_consent", "created_at"}, userRows},
		{"cart_events", []string{"user_id", "added_at"}, cartRows},
		{"orders", []string{"user_id", "total_price", "ordered_at"}, orderRows},
	} {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{t.name}, t.columns, pgx.CopyFromRows(t.rows)); err != nil {
			return fmt.Errorf("insert %s: %w", t.name, err)
		}
	}

	// The users came with their own IDs, so the ID counter has not moved.
	_, err := tx.Exec(ctx, "SELECT setval(pg_get_serial_sequence('users', 'id'), max(id)) FROM users")
	return err
}
