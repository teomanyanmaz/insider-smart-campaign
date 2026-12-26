package testdb

import (
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func databaseName(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var name string
	if err := pool.QueryRow(t.Context(), "SELECT current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestPoolIsSharedWithinAPackage(t *testing.T) {
	first, second := databaseName(t, Pool(t)), databaseName(t, Pool(t))
	if first != second {
		t.Errorf("one package got two databases: %q and %q", first, second)
	}
	if !strings.HasPrefix(first, "test_testdb_") {
		t.Errorf("database = %q, want one made for this package", first)
	}
}

// Each package calls create once, so two calls stand in for two packages.
func TestPackagesGetDifferentDatabases(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("TEST_DATABASE_URL is not set; make test sets it")
	}
	first, err := create()
	if err != nil {
		t.Fatal(err)
	}
	second, err := create()
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Errorf("both packages got %q", first)
	}
}
