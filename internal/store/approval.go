package store

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
)

const (
	// approvalTimeout also covers waiting for a save or another approval. The
	// browser waits longer, so that it gets to see the answer.
	approvalTimeout = 10 * time.Second
	messagesPerPage = 50
)

// Approve saves the messages of a draft and makes it final, or changes nothing.
// Repeating it with the version that was approved returns the approved campaign,
// so a request whose answer got lost is safe. Otherwise it returns the reasons
// of campaign.Draft.Approve, or campaign.ErrApproved.
func (s *Store) Approve(ctx context.Context, id int64, approval campaign.Approval) (campaign.Draft, MeasuredAudience, error) {
	ctx, cancel := context.WithTimeout(ctx, approvalTimeout)
	defer cancel()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Saves and other approvals wait here until this one has ended.
		draft, err := scanCampaign(tx.QueryRow(ctx, "SELECT "+campaignColumns+" FROM campaigns WHERE id = $1 FOR UPDATE", id))
		if err != nil {
			return err
		}
		if draft.Status != campaign.StatusDraft {
			// The approval was the last change, and it raised the version by one.
			if int(approval.Version) == draft.Version-1 {
				return nil
			}
			return campaign.ErrApproved
		}
		// Approvals of the same brief wait for each other. Otherwise two at the same
		// moment would both miss the warning about the other one.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", draft.Brief); err != nil {
			return err
		}
		reach, err := s.readReach(ctx, tx, draft.Rule, draft.AsOf)
		if err != nil {
			return err
		}
		sameBrief, err := sameBriefApproved(ctx, tx, draft)
		if err != nil {
			return err
		}
		messages, err := draft.Approve(reach, sameBrief, approval)
		if err != nil {
			return err
		}
		if err := saveMessages(ctx, tx, id, messages); err != nil {
			return err
		}
		// A new version, so that a late answer about the draft can't look newer.
		_, err = tx.Exec(ctx, `
UPDATE campaigns SET status = 'approved', version = version + 1, approved_at = now(),
    approved_total_users = $2, approved_matched_users = $3
WHERE id = $1`, id, reach.TotalUsers, len(reach.People))
		return err
	})
	if err != nil {
		return campaign.Draft{}, MeasuredAudience{}, fmt.Errorf("approve campaign %d: %w", id, err)
	}
	return s.OpenCampaign(ctx, id)
}

func saveMessages(ctx context.Context, tx pgx.Tx, id int64, messages []campaign.Message) error {
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"messages"},
		[]string{"campaign_id", "user_id", "channel", "address", "subject", "body"},
		pgx.CopyFromSlice(len(messages), func(i int) ([]any, error) {
			m := messages[i]
			return []any{id, m.UserID, string(m.Channel), m.Address, orNull(m.Subject), m.Body}, nil
		}))
	if err != nil {
		return fmt.Errorf("save messages: %w", err)
	}
	return nil
}

// approvedAudience reads what an approved campaign sends. Counting again would
// give the people of today, and those are not the ones who get it.
func (s *Store) approvedAudience(ctx context.Context, draft campaign.Draft) (MeasuredAudience, error) {
	measured := MeasuredAudience{Audience: Audience{AsOf: draft.AsOf}}
	err := s.pool.QueryRow(ctx, "SELECT approved_at, approved_total_users, approved_matched_users FROM campaigns WHERE id = $1", draft.ID).
		Scan(&measured.ApprovedAt, &measured.TotalUsers, &measured.MatchedUsers)
	if err != nil {
		return MeasuredAudience{}, fmt.Errorf("read approved numbers: %w", err)
	}
	// A channel without messages keeps the text with the replacement for a missing name.
	measured.SMSLength, measured.SubjectLength = draft.Texts.Measure(nil)
	rows, err := s.pool.Query(ctx, `
SELECT channel, coalesce(subject, body) AS text, count(*)
FROM messages WHERE campaign_id = $1
GROUP BY channel, text ORDER BY channel, text`, draft.ID)
	if err != nil {
		return MeasuredAudience{}, fmt.Errorf("read messages: %w", err)
	}
	var (
		channel campaign.Channel
		text    string
		people  int
	)
	_, err = pgx.ForEachRow(rows, []any{&channel, &text, &people}, func() error {
		length := &measured.SubjectLength
		if channel == campaign.ChannelSMS {
			length = &measured.SMSLength
			measured.SMSParts = max(measured.SMSParts, content.SMSParts(text))
		}
		if length.Recipients == 0 || utf8.RuneCountInString(text) > utf8.RuneCountInString(length.Longest) {
			length.Longest = text
		}
		length.Recipients += people
		return nil
	})
	if err != nil {
		return MeasuredAudience{}, fmt.Errorf("read messages: %w", err)
	}
	measured.SMS, measured.Email = measured.SMSLength.Recipients, measured.SubjectLength.Recipients
	return measured, nil
}

// SavedMessage is a message of an approved campaign.
type SavedMessage struct {
	ID string
	campaign.Message
	Status string
}

// Messages returns one page of the messages of a campaign, in the order they
// were made, and whether there are more. after is the ID of the last message of
// the page before, or empty. A draft has no messages yet.
func (s *Store) Messages(ctx context.Context, id int64, after string) ([]SavedMessage, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	var exists bool
	if err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM campaigns WHERE id = $1)", id).Scan(&exists); err != nil {
		return nil, false, fmt.Errorf("read messages of campaign %d: %w", id, err)
	}
	if !exists {
		return nil, false, fmt.Errorf("read messages of campaign %d: %w", id, campaign.ErrNotFound)
	}
	// One more than a page shows whether there is a next one.
	rows, err := s.pool.Query(ctx, `
SELECT id::text, user_id, channel, address, coalesce(subject, ''), body, status
FROM messages
WHERE campaign_id = $1 AND ($2::uuid IS NULL OR id > $2)
ORDER BY id LIMIT $3`, id, orNull(after), messagesPerPage+1)
	if err != nil {
		return nil, false, fmt.Errorf("read messages of campaign %d: %w", id, err)
	}
	messages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (m SavedMessage, err error) {
		err = row.Scan(&m.ID, &m.UserID, &m.Channel, &m.Address, &m.Subject, &m.Body, &m.Status)
		return m, err
	})
	if err != nil {
		return nil, false, fmt.Errorf("read messages of campaign %d: %w", id, err)
	}
	if len(messages) > messagesPerPage {
		return messages[:messagesPerPage], true, nil
	}
	return messages, false, nil
}
