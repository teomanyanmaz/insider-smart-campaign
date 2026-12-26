package migrations_test

import (
	"testing"

	"insider-campaign/internal/testdb"
	"insider-campaign/migrations"
)

// The migrate service runs on every start, so a second run must be safe.
func TestUpTwice(t *testing.T) {
	pool := testdb.Pool(t) // Already migrated once.
	if err := migrations.Up(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	var users int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM users").Scan(&users); err != nil {
		t.Fatal(err)
	}
}
