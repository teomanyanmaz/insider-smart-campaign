// Package testdb gives each Go test package its own database. Go tests packages
// in parallel, so a shared one would let them change each other's rows.
package testdb

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const createTimeout = 30 * time.Second

// Go runs every test package as its own process, so once per process means
// once per package.
var packageDatabase = sync.OnceValues(create)

// Pool connects to the database of the calling test package. Tests in one
// package share it. The pool closes when the test ends.
func Pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("TEST_DATABASE_URL is not set; make test sets it")
	}
	name, err := packageDatabase()
	if err != nil {
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// create makes an empty database and returns its name. It is never dropped,
// because the test server keeps its data in memory and is removed after a run.
func create() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), createTimeout)
	defer cancel()

	conn, err := pgx.Connect(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		return "", fmt.Errorf("connect to test server: %w", err)
	}
	defer conn.Close(ctx)

	// The package name helps when debugging. The random part keeps names unique.
	pkg := strings.TrimSuffix(filepath.Base(os.Args[0]), ".test")
	name := strings.ToLower(fmt.Sprintf("test_%s_%s", pkg, rand.Text()[:10]))
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		return "", fmt.Errorf("create test database: %w", err)
	}
	return name, nil
}
