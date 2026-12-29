package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
)

// Metrics returns the state of both channels, SMS first.
func (s *Store) Metrics(ctx context.Context) ([]dispatch.Metrics, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	metrics := []dispatch.Metrics{dispatch.NewMetrics(campaign.ChannelSMS), dispatch.NewMetrics(campaign.ChannelEmail)}
	of := func(channel campaign.Channel) *dispatch.Metrics {
		if channel == campaign.ChannelSMS {
			return &metrics[0]
		}
		return &metrics[1]
	}

	// A message with a lease is being sent right now, so it isn't waiting.
	rows, err := s.pool.Query(ctx, `
SELECT channel, status, count(*),
    count(*) FILTER (WHERE status = 'queued' AND first_attempt_at IS NOT NULL AND (lease_until IS NULL OR lease_until <= now()))
FROM messages GROUP BY channel, status`)
	if err != nil {
		return nil, fmt.Errorf("count messages: %w", err)
	}
	var (
		channel         campaign.Channel
		status          dispatch.Status
		result          string
		count, retrying int
		paused          time.Duration
	)
	_, err = pgx.ForEachRow(rows, []any{&channel, &status, &count, &retrying}, func() error {
		m := of(channel)
		m.Messages[status] = count
		m.Retrying += retrying
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("count messages: %w", err)
	}

	rows, err = s.pool.Query(ctx, "SELECT channel, result, count(*) FROM send_attempts GROUP BY channel, result")
	if err != nil {
		return nil, fmt.Errorf("count requests: %w", err)
	}
	_, err = pgx.ForEachRow(rows, []any{&channel, &result, &count}, func() error {
		of(channel).Requests[result] = count
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("count requests: %w", err)
	}

	rows, err = s.pool.Query(ctx, "SELECT channel, paused_until - now() FROM channel_limits WHERE paused_until > now()")
	if err != nil {
		return nil, fmt.Errorf("read pauses: %w", err)
	}
	_, err = pgx.ForEachRow(rows, []any{&channel, &paused}, func() error {
		of(channel).Paused = paused
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read pauses: %w", err)
	}
	return metrics, nil
}
