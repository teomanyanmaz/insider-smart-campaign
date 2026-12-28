package store

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/segment"
)

const (
	campaignTimeout = 5 * time.Second
	campaignColumns = `id, brief, as_of, rule, channels, channels_source, unsupported, ai_source, status, version, created_at,
	sms_text, email_subject, email_body, first_name_fallback`
)

// storedItem is the JSON of an unsupported part of the brief.
type storedItem struct {
	Text    string          `json:"text"`
	Reason  campaign.Reason `json:"reason"`
	Ignored bool            `json:"ignored"`
}

// Now returns the time of the database clock.
func (s *Store) Now(ctx context.Context) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	var now time.Time
	if err := s.pool.QueryRow(ctx, "SELECT now()").Scan(&now); err != nil {
		return time.Time{}, fmt.Errorf("read database time: %w", err)
	}
	return now, nil
}

// SaveDraft adds a new campaign and returns it as it was stored.
func (s *Store) SaveDraft(ctx context.Context, draft campaign.NewDraft) (campaign.Draft, error) {
	rule, err := json.Marshal(draft.Rule)
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("save draft: %w", err)
	}
	items := make([]storedItem, len(draft.Unsupported))
	for i, item := range draft.Unsupported {
		items[i] = storedItem{item.Text, item.Reason, item.Ignored}
	}
	unsupported, err := json.Marshal(items)
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("save draft: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	saved, err := scanCampaign(s.pool.QueryRow(ctx, `
INSERT INTO campaigns (brief, as_of, rule, channels, channels_source, unsupported, ai_source)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING `+campaignColumns,
		draft.Brief, draft.AsOf, rule, draft.Channels, draft.ChannelsSource, unsupported, draft.Source))
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("save draft: %w", err)
	}
	return saved, nil
}

// MeasuredAudience is an audience and how long the texts get for the people in it.
type MeasuredAudience struct {
	Audience
	SMSLength, SubjectLength content.Length
	SMSParts                 int // The most parts anyone gets.
}

// OpenCampaign returns a campaign and its audience, with the dates of the
// campaign and the names and consent of today.
func (s *Store) OpenCampaign(ctx context.Context, id int64) (campaign.Draft, MeasuredAudience, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout+2*s.audienceTimeout)
	defer cancel()
	draft, err := scanCampaign(s.pool.QueryRow(ctx, "SELECT "+campaignColumns+" FROM campaigns WHERE id = $1", id))
	if err != nil {
		return campaign.Draft{}, MeasuredAudience{}, fmt.Errorf("read campaign %d: %w", id, err)
	}
	audience, err := s.CountAudience(ctx, draft.Rule, draft.AsOf)
	if err != nil {
		return campaign.Draft{}, MeasuredAudience{}, fmt.Errorf("campaign %d: %w", id, err)
	}
	names, err := s.RecipientNames(ctx, draft.Rule, draft.AsOf)
	if err != nil {
		return campaign.Draft{}, MeasuredAudience{}, fmt.Errorf("campaign %d: %w", id, err)
	}
	measured := MeasuredAudience{Audience: audience, SMSParts: draft.Texts.MostSMSParts(names)}
	measured.SMSLength, measured.SubjectLength = draft.Texts.Measure(names)
	return draft, measured, nil
}

// SetIgnored saves whether the campaign goes on without an unsupported part of
// the brief. It changes only that one item in a single statement, so two tabs
// can't undo each other's choices. The version stays when nothing changes.
func (s *Store) SetIgnored(ctx context.Context, id int64, index int32, ignored bool) (campaign.Draft, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	draft, err := scanCampaign(s.pool.QueryRow(ctx, `
UPDATE campaigns
SET unsupported = jsonb_set(unsupported, ARRAY[($2::int)::text, 'ignored'], to_jsonb($3::boolean)),
    version = version + CASE WHEN unsupported->$2::int->'ignored' = to_jsonb($3::boolean) THEN 0 ELSE 1 END
WHERE id = $1 AND $2::int BETWEEN 0 AND jsonb_array_length(unsupported) - 1
RETURNING `+campaignColumns, id, index, ignored))
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("change campaign %d: %w", id, err)
	}
	return draft, nil
}

// SaveTexts replaces the texts of a draft. It returns campaign.ErrChanged when
// the draft is no longer at the version the marketer was editing.
func (s *Store) SaveTexts(ctx context.Context, id int64, version int32, texts content.Texts) (campaign.Draft, error) {
	texts, err := texts.Clean()
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("save texts: %w", err)
	}
	return s.updateVersion(ctx, `
UPDATE campaigns
SET sms_text = $3, email_subject = $4, email_body = $5, first_name_fallback = $6,
    version = version + CASE WHEN (sms_text, email_subject, email_body, first_name_fallback) = ($3, $4, $5, $6) THEN 0 ELSE 1 END
WHERE id = $1 AND (version = $2 OR (sms_text, email_subject, email_body, first_name_fallback) = ($3, $4, $5, $6))
RETURNING `+campaignColumns, id, version, texts.SMS, texts.Email.Subject, texts.Email.Body, texts.Fallback)
}

// SetChannels saves which channels the marketer chose, like SaveTexts. Choosing
// what is already selected doesn't make it the marketer's choice.
func (s *Store) SetChannels(ctx context.Context, id int64, version int32, chosen []campaign.Channel) (campaign.Draft, error) {
	channels, err := campaign.OrderChannels(chosen)
	if err != nil {
		return campaign.Draft{}, err
	}
	// The AI may have named the same channels in another order.
	const same = `(channels @> $3::text[] AND channels <@ $3::text[])`
	return s.updateVersion(ctx, `
UPDATE campaigns
SET channels = CASE WHEN `+same+` THEN channels ELSE $3::text[] END,
    channels_source = CASE WHEN `+same+` THEN channels_source ELSE $4 END,
    version = version + CASE WHEN `+same+` THEN 0 ELSE 1 END
WHERE id = $1 AND (version = $2 OR `+same+`)
RETURNING `+campaignColumns, id, version, channels, campaign.ChannelsMarketer)
}

// updateVersion runs an update that only matches the version the marketer saw,
// or a campaign that already has the new values. So a request whose answer got
// lost can be repeated.
func (s *Store) updateVersion(ctx context.Context, update string, id int64, version int32, values ...any) (campaign.Draft, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	draft, err := scanCampaign(s.pool.QueryRow(ctx, update, append([]any{id, version}, values...)...))
	if errors.Is(err, campaign.ErrNotFound) {
		var exists bool
		checkErr := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM campaigns WHERE id = $1)", id).Scan(&exists)
		if checkErr != nil {
			err = checkErr
		} else if exists {
			err = campaign.ErrChanged
		}
	}
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("change campaign %d: %w", id, err)
	}
	return draft, nil
}

// scanCampaign checks stored AI output again, because the rows or the allowed
// fields may have changed since it was saved.
func scanCampaign(row pgx.Row) (campaign.Draft, error) {
	var d campaign.Draft
	var rule, unsupported []byte
	err := row.Scan(&d.ID, &d.Brief, &d.AsOf, &rule, &d.Channels, &d.ChannelsSource, &unsupported,
		&d.Source, &d.Status, &d.Version, &d.CreatedAt,
		&d.Texts.SMS, &d.Texts.Email.Subject, &d.Texts.Email.Body, &d.Texts.Fallback)
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.Draft{}, campaign.ErrNotFound
	}
	if err != nil {
		return campaign.Draft{}, err
	}
	if d.Rule, err = segment.Parse(rule); err != nil {
		return campaign.Draft{}, fmt.Errorf("%w: %w", campaign.ErrUnusable, err)
	}
	var items []storedItem
	if err := json.Unmarshal(unsupported, &items, json.RejectUnknownMembers(true)); err != nil {
		return campaign.Draft{}, fmt.Errorf("%w: unsupported items: %w", campaign.ErrUnusable, err)
	}
	for _, item := range items {
		if item.Reason.Explain() == "" {
			return campaign.Draft{}, fmt.Errorf("%w: unknown reason %q", campaign.ErrUnusable, item.Reason)
		}
		d.Unsupported = append(d.Unsupported, campaign.Item{
			Unsupported: campaign.Unsupported{Text: item.Text, Reason: item.Reason},
			Ignored:     item.Ignored,
		})
	}
	return d, nil
}
