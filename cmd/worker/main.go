// Command worker sends the messages of approved campaigns. Several can run at once.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/provider"
	"insider-campaign/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	databaseURL, providerURL := os.Getenv("DATABASE_URL"), os.Getenv("PROVIDER_URL")
	if databaseURL == "" || providerURL == "" {
		return errors.New("DATABASE_URL and PROVIDER_URL must be set")
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return err
	}
	// Waiting for a free connection would make messages miss their slot.
	config.MaxConns = 10
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return err
	}
	defer pool.Close()

	const channels = 2 // They share the client.
	slog.Info("worker started")
	dispatch.New(store.New(pool), provider.New(providerURL, channels*dispatch.Parallel)).Run(ctx)
	return nil
}
