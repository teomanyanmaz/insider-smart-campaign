// Command mockprovider runs the fake SMS and email service.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/mockprovider"
	"insider-campaign/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("mock provider stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is not set")
	}
	faults, err := mockprovider.ReadFaults(os.Getenv)
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	delay := mockprovider.Delay{Min: 50 * time.Millisecond, Max: 150 * time.Millisecond}
	server := &http.Server{
		Addr:        ":8080",
		Handler:     mockprovider.NewFaulty(store.New(pool), delay, faults),
		ReadTimeout: 5 * time.Second,
		// Longer than the client keeps a connection, so that it is the one to close it.
		IdleTimeout: 2 * time.Minute,
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()
	slog.Info("mock provider listening", "addr", server.Addr, "faults", faults)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}
