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
	sms_text, email_subject, email_body, first_name_fallback, ai_fallback, texts_source, texts_fallback, rule_edited`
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
INSERT INTO campaigns (brief, as_of, rule, channels, channels_source, unsupported, ai_source, ai_fallback)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING `+campaignColumns,
		draft.Brief, draft.AsOf, rule, draft.Channels, draft.ChannelsSource, unsupported, draft.Source, draft.Fallback))
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("save draft: %w", err)
	}
	return saved, nil
}

// ReadDraft returns a campaign without its audience.
func (s *Store) ReadDraft(ctx context.Context, id int64) (campaign.Draft, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	draft, err := scanCampaign(s.pool.QueryRow(ctx, "SELECT "+campaignColumns+" FROM campaigns WHERE id = $1", id))
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("read campaign %d: %w", id, err)
	}
	return draft, nil
}

// MeasuredAudience is an audience and how long the texts get for the people in it.
type MeasuredAudience struct {
	Audience
	SMSLength, SubjectLength content.Length
	SMSParts                 int       // The most parts anyone gets.
	ApprovedAt               time.Time // Zero for a draft.
	// Review is nil once the campaign is approved, because it only helps to decide that.
	Review *campaign.Review
}

// OpenCampaign returns a campaign and its audience. A draft is counted with the
// dates of the campaign and the names and consent of today. An approved campaign
// keeps the numbers of its approval.
func (s *Store) OpenCampaign(ctx context.Context, id int64) (campaign.Draft, MeasuredAudience, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout+2*s.audienceTimeout)
	defer cancel()
	draft, err := s.ReadDraft(ctx, id)
	if err != nil {
		return campaign.Draft{}, MeasuredAudience{}, err
	}
	if draft.Status != campaign.StatusDraft {
		approved, err := s.approvedAudience(ctx, draft)
		if err != nil {
			return campaign.Draft{}, MeasuredAudience{}, fmt.Errorf("campaign %d: %w", id, err)
		}
		return draft, approved, nil
	}
	reach, err := s.ReadReach(ctx, draft.Rule, draft.AsOf)
	if err != nil {
		return campaign.Draft{}, MeasuredAudience{}, fmt.Errorf("campaign %d: %w", id, err)
	}
	names := reach.Names()
	measured := MeasuredAudience{
		Audience: Audience{
			AsOf:         draft.AsOf,
			TotalUsers:   reach.TotalUsers,
			MatchedUsers: len(reach.People),
			SMS:          reach.Count(campaign.ChannelSMS),
			Email:        reach.Count(campaign.ChannelEmail),
		},
		SMSParts: draft.Texts.MostSMSParts(names),
	}
	measured.SMSLength, measured.SubjectLength = draft.Texts.Measure(names)
	sameBrief, err := sameBriefApproved(ctx, s.pool, draft)
	if err != nil {
		return campaign.Draft{}, MeasuredAudience{}, fmt.Errorf("campaign %d: %w", id, err)
	}
	review := draft.Review(reach, sameBrief)
	measured.Review = &review
	return draft, measured, nil
}

// sameBriefApproved returns the newest other campaign with the same brief that
// was approved in the last 7 days, or 0. db is the pool or a transaction.
func sameBriefApproved(ctx context.Context, db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, draft campaign.Draft) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, `
SELECT id FROM campaigns
WHERE status = 'approved' AND brief = $1 AND id <> $2 AND approved_at > now() - interval '7 days'
ORDER BY approved_at DESC, id DESC
LIMIT 1`, draft.Brief, draft.ID).Scan(&id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("look for the same brief: %w", err)
	}
	return id, nil
}

// SetIgnored saves whether the campaign goes on without an unsupported part of
// the brief. It changes only that one item in a single statement, so two tabs
// can't undo each other's choices. The version stays when nothing changes.
func (s *Store) SetIgnored(ctx context.Context, id int64, index int32, ignored bool) (campaign.Draft, error) {
	return s.updateDraft(ctx, id, campaign.ErrNotFound, `
    unsupported = jsonb_set(unsupported, ARRAY[($2::int)::text, 'ignored'], to_jsonb($3::boolean)),
    version = version + CASE WHEN unsupported->$2::int->'ignored' = to_jsonb($3::boolean) THEN 0 ELSE 1 END`,
		`$2::int BETWEEN 0 AND jsonb_array_length(unsupported) - 1`, index, ignored)
}

// SaveTexts replaces the texts of a draft. It returns campaign.ErrChanged when
// the draft is no longer at the version the marketer was editing. A draft that
// already has these texts is fine, so a request whose answer got lost can be
// repeated. Once no text is left, nobody wrote one.
func (s *Store) SaveTexts(ctx context.Context, id int64, version int32, texts content.Texts) (campaign.Draft, error) {
	texts, err := texts.Clean()
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("save texts: %w", err)
	}
	const (
		same   = `(sms_text, email_subject, email_body, first_name_fallback) = ($3, $4, $5, $6)`
		noText = `($3 = '' AND $4 = '' AND $5 = '')`
	)
	return s.updateDraft(ctx, id, campaign.ErrChanged, `
    sms_text = $3, email_subject = $4, email_body = $5, first_name_fallback = $6,
    texts_source = CASE WHEN `+noText+` THEN '' ELSE texts_source END,
    texts_fallback = CASE WHEN `+noText+` THEN '' ELSE texts_fallback END,
    version = version + CASE WHEN `+same+` THEN 0 ELSE 1 END`,
		`version = $2 OR `+same, version, texts.SMS, texts.Email.Subject, texts.Email.Body, texts.Fallback)
}

// FillTexts saves the texts the AI wrote, but keeps every text that somebody
// else saved in the meantime. Half an email counts as one, so that the two
// halves always belong together. It is a single statement, so nothing can be
// saved between the check and the write.
//
// Texts from two AIs are labelled as the mock's, because those need more care.
func (s *Store) FillTexts(ctx context.Context, id int64, texts content.Texts, by campaign.Author) (campaign.Draft, error) {
	texts, err := texts.Clean()
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("fill texts: %w", err)
	}
	const (
		newSMS   = `(sms_text = '' AND $2 <> '')`
		newEmail = `(email_subject = '' AND email_body = '' AND ($3 <> '' OR $4 <> ''))`
		newText  = `(` + newSMS + ` OR ` + newEmail + `)`
	)
	return s.updateDraft(ctx, id, campaign.ErrNotFound, `
    sms_text = CASE WHEN `+newSMS+` THEN $2 ELSE sms_text END,
    email_subject = CASE WHEN `+newEmail+` THEN $3 ELSE email_subject END,
    email_body = CASE WHEN `+newEmail+` THEN $4 ELSE email_body END,
    first_name_fallback = CASE WHEN `+newText+` AND first_name_fallback = '' THEN $5 ELSE first_name_fallback END,
    texts_source = CASE WHEN `+newText+` AND texts_source <> 'mock' THEN $6 ELSE texts_source END,
    texts_fallback = CASE WHEN `+newText+` AND $7 <> '' THEN $7 ELSE texts_fallback END,
    version = version + CASE WHEN `+newText+` THEN 1 ELSE 0 END`,
		`true`, texts.SMS, texts.Email.Subject, texts.Email.Body, texts.Fallback, by.Source, by.Fallback)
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
	return s.updateDraft(ctx, id, campaign.ErrChanged, `
    channels = CASE WHEN `+same+` THEN channels ELSE $3::text[] END,
    channels_source = CASE WHEN `+same+` THEN channels_source ELSE $4 END,
    version = version + CASE WHEN `+same+` THEN 0 ELSE 1 END`,
		`version = $2 OR `+same, version, channels, campaign.ChannelsMarketer)
}

// SetRule saves the audience the marketer built, like SaveTexts. The dates keep
// counting from the brief, so as_of stays. Saving the rule that is already there
// doesn't make it the marketer's.
func (s *Store) SetRule(ctx context.Context, id int64, version int32, rule segment.Rule) (campaign.Draft, error) {
	data, err := json.Marshal(rule)
	if err != nil {
		return campaign.Draft{}, fmt.Errorf("save rule: %w", err)
	}
	const same = `rule = $3::jsonb`
	return s.updateDraft(ctx, id, campaign.ErrChanged, `
    rule = $3::jsonb,
    rule_edited = rule_edited OR NOT (`+same+`),
    version = version + CASE WHEN `+same+` THEN 0 ELSE 1 END`,
		`version = $2 OR `+same, version, data)
}

// PreviewRule counts who a draft would reach with another rule. It counts from
// the date of the draft, so the numbers stay the same when the rule is saved.
func (s *Store) PreviewRule(ctx context.Context, id int64, rule segment.Rule) (Audience, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout+2*s.audienceTimeout)
	defer cancel()
	draft, err := s.ReadDraft(ctx, id)
	if err != nil {
		return Audience{}, err
	}
	if draft.Status != campaign.StatusDraft {
		return Audience{}, fmt.Errorf("preview campaign %d: %w", id, campaign.ErrApproved)
	}
	audience, err := s.CountAudience(ctx, rule, draft.AsOf)
	if err != nil {
		return Audience{}, fmt.Errorf("preview campaign %d: %w", id, err)
	}
	return audience, nil
}

// updateDraft changes a campaign if it is still a draft and the condition
// holds. Every change goes through here, so none can forget that an approved
// campaign is final. The values start at $2. When an existing draft doesn't
// meet the condition, it returns the refused error.
func (s *Store) updateDraft(ctx context.Context, id int64, refused error, set, condition string, values ...any) (campaign.Draft, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	// One statement: it waits for a running approval and then checks the status again.
	draft, err := scanCampaign(s.pool.QueryRow(ctx,
		"UPDATE campaigns SET "+set+" WHERE id = $1 AND status = 'draft' AND ("+condition+") RETURNING "+campaignColumns,
		append([]any{id}, values...)...))
	if errors.Is(err, campaign.ErrNotFound) {
		var status campaign.Status
		checkErr := s.pool.QueryRow(ctx, "SELECT status FROM campaigns WHERE id = $1", id).Scan(&status)
		switch {
		case errors.Is(checkErr, pgx.ErrNoRows): // There is no such campaign.
		case checkErr != nil:
			err = checkErr
		case status != campaign.StatusDraft:
			err = campaign.ErrApproved
		default:
			err = refused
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
		&d.Texts.SMS, &d.Texts.Email.Subject, &d.Texts.Email.Body, &d.Texts.Fallback,
		&d.Fallback, &d.TextsBy.Source, &d.TextsBy.Fallback, &d.RuleEdited)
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
