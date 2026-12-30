// Command api serves the HTTP API and the built Vue app.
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

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/httpapi"
	"insider-campaign/internal/llm"
	"insider-campaign/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("api stopped", "error", err)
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
	webDir := os.Getenv("WEB_DIR")
	if webDir == "" {
		webDir = "web/dist"
	}

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	db := store.New(pool)
	// The key is never logged, not even a part of it.
	drafter, writer, source := llm.Choose(os.Getenv("ANTHROPIC_API_KEY"), db)
	if source == campaign.SourceClaude {
		slog.Info("using Claude, and the mock AI when a call to it fails")
	} else {
		slog.Info("using the mock AI, because ANTHROPIC_API_KEY is empty")
	}
	campaigns := httpapi.Campaigns{
		Drafter: drafter,
		Writer:  writer,
		Store:   db,
		Live:    httpapi.Live{Store: db, Stopping: ctx.Done()},
		People:  db,
	}
	server := &http.Server{
		Addr:              ":8080",
		Handler:           httpapi.New(pool, db, campaigns, os.DirFS(webDir)),
		ReadHeaderTimeout: 5 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()
	slog.Info("api listening", "addr", server.Addr)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}
