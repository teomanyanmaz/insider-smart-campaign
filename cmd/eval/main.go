// Command eval asks the AI about every brief in evals/ and writes a report to
// standard output. It needs a database of its own.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/evals"
	"insider-campaign/internal/campaign"
	"insider-campaign/internal/eval"
	"insider-campaign/internal/llm"
	"insider-campaign/internal/store"
	"insider-campaign/migrations"
)

const maxRuns = 10 // Every run costs money.

func main() {
	passed, err := run()
	if err != nil {
		slog.Error("eval failed", "error", err)
	}
	if err != nil || !passed {
		os.Exit(1)
	}
}

func run() (passed bool, err error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return false, errors.New("DATABASE_URL is not set")
	}
	runs := 1
	if text := os.Getenv("RUNS"); text != "" {
		if runs, err = strconv.Atoi(text); err != nil || runs < 1 || runs > maxRuns {
			return false, fmt.Errorf("RUNS has to be a number from 1 to %d", maxRuns)
		}
	}
	briefs, err := eval.Parse(evals.Briefs)
	if err != nil {
		return false, err
	}

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return false, err
	}
	defer pool.Close()
	if err := migrations.Up(ctx, pool); err != nil {
		return false, err
	}
	if _, err := store.SeedUsers(ctx, pool); err != nil {
		return false, err
	}

	report := eval.Report{Date: time.Now(), Runs: runs}
	source, newAI := campaign.SourceMock, eval.NewAI(func(func(llm.Usage)) eval.AI { return llm.Mock{} })
	// Never logged, not even a part of it.
	if key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")); key != "" {
		report.Model, source = llm.ClaudeModel, campaign.SourceClaude
		newAI = func(use func(llm.Usage)) eval.AI { return llm.NewClaude(key).WithUsage(use) }
	}
	slog.Info("evals start", "briefs", len(briefs), "runs", runs, "ai", source)
	if report.Attempts, err = eval.Run(ctx, store.New(pool), briefs, runs, source, newAI); err != nil {
		return false, err
	}
	if err := report.Useless(); err != nil {
		return false, err
	}
	if err := report.Write(os.Stdout); err != nil {
		return false, err
	}
	// The mock AI isn't what is tested, so its mistakes are no failure.
	return report.Passed() || source == campaign.SourceMock, nil
}
