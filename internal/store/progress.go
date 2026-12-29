package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
)

const campaignsPerPage = 20

// CampaignSummary is a campaign in the list of the dashboard.
type CampaignSummary struct {
	ID         int64
	Brief      string
	Channels   []campaign.Channel
	CreatedAt  time.Time
	ApprovedAt *time.Time         // Nil for a draft.
	Progress   *dispatch.Progress // Nil for a draft.
}

// Campaigns returns one page of all campaigns, the newest first, and whether there
// are more. before is the ID of the last campaign of the page before, or 0.
func (s *Store) Campaigns(ctx context.Context, before int64) ([]CampaignSummary, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	// Only the columns of the list, so that one broken draft doesn't hide all others.
	// One more than a page shows whether there is a next one.
	rows, err := s.pool.Query(ctx, `
SELECT id, brief, channels, created_at, approved_at FROM campaigns
WHERE $1::bigint = 0 OR id < $1
ORDER BY id DESC LIMIT $2`, before, campaignsPerPage+1)
	if err != nil {
		return nil, false, fmt.Errorf("list campaigns: %w", err)
	}
	campaigns, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c CampaignSummary, err error) {
		err = row.Scan(&c.ID, &c.Brief, &c.Channels, &c.CreatedAt, &c.ApprovedAt)
		return c, err
	})
	if err != nil {
		return nil, false, fmt.Errorf("list campaigns: %w", err)
	}
	more := len(campaigns) > campaignsPerPage
	if more {
		campaigns = campaigns[:campaignsPerPage]
	}

	var approved []int64
	for _, c := range campaigns {
		if c.ApprovedAt != nil {
			approved = append(approved, c.ID)
		}
	}
	progress, err := s.progressOf(ctx, approved)
	if err != nil {
		return nil, false, err
	}
	for i, c := range campaigns {
		if c.ApprovedAt != nil {
			p := progress[c.ID]
			campaigns[i].Progress = &p
		}
	}
	return campaigns, more, nil
}

// Progress returns how far the sending of a campaign is. A draft gives
// campaign.ErrNotApproved.
func (s *Store) Progress(ctx context.Context, id int64) (dispatch.Progress, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	var status campaign.Status
	err := s.pool.QueryRow(ctx, "SELECT status FROM campaigns WHERE id = $1", id).Scan(&status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dispatch.Progress{}, fmt.Errorf("read progress of campaign %d: %w", id, campaign.ErrNotFound)
	case err != nil:
		return dispatch.Progress{}, fmt.Errorf("read progress of campaign %d: %w", id, err)
	case status == campaign.StatusDraft:
		return dispatch.Progress{}, fmt.Errorf("read progress of campaign %d: %w", id, campaign.ErrNotApproved)
	}
	progress, err := s.progressOf(ctx, []int64{id})
	return progress[id], err
}

// Overview returns what is being sent right now.
func (s *Store) Overview(ctx context.Context) (dispatch.Overview, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	overview := dispatch.Overview{PerSecond: map[campaign.Channel]int{campaign.ChannelSMS: 0, campaign.ChannelEmail: 0}}
	if err := s.pool.QueryRow(ctx, "SELECT max(approved_at) FROM campaigns").Scan(&overview.LastApprovedAt); err != nil {
		return dispatch.Overview{}, fmt.Errorf("read overview: %w", err)
	}

	// The second before the last one, because the answers to the newest requests
	// aren't there yet.
	rows, err := s.pool.Query(ctx, `
SELECT channel, count(*) FROM messages
WHERE status = 'sent' AND last_attempt_at >= now() - interval '2 seconds' AND last_attempt_at < now() - interval '1 second'
GROUP BY channel`)
	if err != nil {
		return dispatch.Overview{}, fmt.Errorf("read send rate: %w", err)
	}
	var channel campaign.Channel
	var count int
	_, err = pgx.ForEachRow(rows, []any{&channel, &count}, func() error {
		overview.PerSecond[channel] = count
		return nil
	})
	if err != nil {
		return dispatch.Overview{}, fmt.Errorf("read send rate: %w", err)
	}

	rows, err = s.pool.Query(ctx, "SELECT DISTINCT campaign_id FROM messages WHERE status = 'queued' ORDER BY campaign_id DESC")
	if err != nil {
		return dispatch.Overview{}, fmt.Errorf("find unfinished campaigns: %w", err)
	}
	sending, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return dispatch.Overview{}, fmt.Errorf("find unfinished campaigns: %w", err)
	}
	progress, err := s.progressOf(ctx, sending)
	if err != nil {
		return dispatch.Overview{}, err
	}
	for _, id := range sending {
		// The last messages can be finished since the query before.
		if p := progress[id]; !p.Finished() {
			overview.Sending = append(overview.Sending, dispatch.CampaignProgress{CampaignID: id, Progress: p})
		}
	}
	if overview.Channels, err = s.activity(ctx); err != nil {
		return dispatch.Overview{}, err
	}
	if overview.Failures, err = s.failures(ctx); err != nil {
		return dispatch.Overview{}, err
	}
	return overview, nil
}

// progressOf counts the messages of these campaigns.
func (s *Store) progressOf(ctx context.Context, ids []int64) (map[int64]dispatch.Progress, error) {
	progress := make(map[int64]dispatch.Progress, len(ids))
	if len(ids) == 0 {
		return progress, nil
	}
	// Messages that were skipped without a request don't count for the time. The number
	// of attempts doesn't tell, because a limited one isn't counted.
	rows, err := s.pool.Query(ctx, `
SELECT campaign_id, channel,
    count(*) FILTER (WHERE status = 'queued'), count(*) FILTER (WHERE status = 'sent'),
    count(*) FILTER (WHERE status = 'failed'), count(*) FILTER (WHERE status = 'unknown'),
    count(*) FILTER (WHERE status = 'skipped_consent'), count(*) FILTER (WHERE status = 'skipped_address'),
    coalesce(max(finished_at) FILTER (WHERE first_attempt_at IS NOT NULL) - min(first_attempt_at), interval '0')
FROM messages WHERE campaign_id = ANY($1)
GROUP BY campaign_id, channel`, ids)
	if err != nil {
		return nil, fmt.Errorf("count messages: %w", err)
	}
	var (
		id      int64
		channel campaign.Channel
		c       dispatch.Counts
	)
	_, err = pgx.ForEachRow(rows, []any{
		&id, &channel, &c.Queued, &c.Sent, &c.Failed, &c.Unknown, &c.SkippedConsent, &c.SkippedAddress, &c.Took,
	}, func() error {
		p := progress[id]
		if channel == campaign.ChannelSMS {
			p.SMS = c
		} else {
			p.Email = c
		}
		progress[id] = p
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("count messages: %w", err)
	}
	return progress, nil
}
