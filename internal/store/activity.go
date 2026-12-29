package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
)

// recentFailures is how many failed requests the dashboard shows.
const recentFailures = 8

func (s *Store) activity(ctx context.Context) (map[campaign.Channel]dispatch.Activity, error) {
	metrics, err := s.Metrics(ctx)
	if err != nil {
		return nil, err
	}
	activity := map[campaign.Channel]dispatch.Activity{}
	for _, m := range metrics {
		activity[m.Channel] = dispatch.Activity{Metrics: m}
	}
	// Seconds of the clock, so that a request stays in the same bar of the graph. The
	// last whole one is left out, because many answers aren't there yet.
	rows, err := s.pool.Query(ctx, `
SELECT channel, extract(epoch FROM date_trunc('second', now()) - date_trunc('second', started_at))::int AS ago,
    count(*), count(*) FILTER (WHERE result <> 'accepted')
FROM send_attempts
WHERE started_at >= date_trunc('second', now()) - $1::interval AND started_at < date_trunc('second', now()) - interval '1 second'
GROUP BY channel, ago`, (dispatch.GraphSeconds+1)*time.Second)
	if err != nil {
		return nil, fmt.Errorf("read the last requests: %w", err)
	}
	var (
		channel campaign.Channel
		ago     int // From 2 to GraphSeconds+1.
		second  dispatch.Second
	)
	_, err = pgx.ForEachRow(rows, []any{&channel, &ago, &second.Requests, &second.Failed}, func() error {
		a := activity[channel]
		a.Seconds[placeInGraph(ago)] = second
		activity[channel] = a
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the last requests: %w", err)
	}
	return activity, nil
}

// placeInGraph puts the newest second, which is 2 seconds ago, at the end.
func placeInGraph(ago int) int { return dispatch.GraphSeconds + 1 - ago }

func (s *Store) failures(ctx context.Context) ([]dispatch.Failure, error) {
	rows, err := s.pool.Query(ctx, `
SELECT a.id, a.started_at, m.campaign_id, a.channel, m.address, a.result, m.status
FROM send_attempts a JOIN messages m ON m.id = a.message_id
WHERE a.result NOT IN ('accepted', 'limited')
ORDER BY a.started_at DESC, a.id DESC LIMIT $1`, recentFailures)
	if err != nil {
		return nil, fmt.Errorf("read the last failures: %w", err)
	}
	failures, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (f dispatch.Failure, err error) {
		err = row.Scan(&f.ID, &f.At, &f.CampaignID, &f.Channel, &f.Address, &f.Reason, &f.Status)
		return f, err
	})
	if err != nil {
		return nil, fmt.Errorf("read the last failures: %w", err)
	}
	return failures, nil
}
