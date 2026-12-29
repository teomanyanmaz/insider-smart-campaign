package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
)

// Claim leases up to limit messages of a channel that are due, the oldest first.
// Messages that another worker is claiming are left out, not waited for. While the
// channel is paused there are none, so nobody holds a message during a pause.
func (s *Store) Claim(ctx context.Context, channel campaign.Channel, limit int, lease time.Duration) ([]dispatch.Message, error) {
	ctx, cancel := context.WithTimeout(ctx, dispatch.QueueTimeout)
	defer cancel()
	// Materialized, because PostgreSQL may run a normal subquery with a limit more
	// than once, and then lease more messages than asked for.
	rows, err := s.pool.Query(ctx, `
WITH due AS MATERIALIZED (
    SELECT id FROM messages
    WHERE channel = $1 AND status = 'queued' AND next_attempt_at <= now() AND (lease_until IS NULL OR lease_until <= now())
        AND NOT EXISTS (SELECT FROM channel_limits WHERE channel = $1 AND paused_until > now())
    ORDER BY id LIMIT $2
    FOR UPDATE SKIP LOCKED
)
UPDATE messages m SET lease = gen_random_uuid(), lease_until = now() + $3::interval
FROM due WHERE m.id = due.id
RETURNING m.id::text, m.lease::text, m.user_id, m.channel, m.address, coalesce(m.subject, ''), m.body,
    m.attempts, m.first_attempt_at, m.last_attempt_at, m.maybe_delivered`, channel, limit, lease)
	if err != nil {
		return nil, fmt.Errorf("claim messages: %w", err)
	}
	messages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (m dispatch.Message, err error) {
		err = row.Scan(&m.ID, &m.Lease, &m.UserID, &m.Channel, &m.Address, &m.Subject, &m.Body,
			&m.Attempts, &m.FirstAttemptAt, &m.LastAttemptAt, &m.MaybeDelivered)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("claim messages: %w", err)
	}
	// An update returns its rows in any order.
	slices.SortFunc(messages, func(a, b dispatch.Message) int { return cmp.Compare(a.ID, b.ID) })
	return messages, nil
}

// ReserveSlots books count slots in a row and returns how long after now the
// first one starts. Slots that nobody used are gone, so there is never a burst.
func (s *Store) ReserveSlots(ctx context.Context, channel campaign.Channel, count int, spacing time.Duration) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, dispatch.QueueTimeout)
	defer cancel()
	var wait time.Duration
	// One batch is one round trip. The time it takes is missing from the first slot,
	// and all workers wait for this row.
	batch := &pgx.Batch{}
	batch.Queue("BEGIN")
	// Doesn't wait for the disk. After a crash of the database, the lost slots are
	// over anyway.
	batch.Queue("SET LOCAL synchronous_commit = off")
	// Not now(), because that is from before waiting for another worker.
	batch.Queue(`
UPDATE channel_limits SET next_slot = greatest(next_slot, clock_timestamp()) + $2::interval
WHERE channel = $1
RETURNING next_slot - $2::interval - clock_timestamp()`, channel, time.Duration(count)*spacing).
		QueryRow(func(row pgx.Row) error { return row.Scan(&wait) })
	batch.Queue("COMMIT")
	if err := s.pool.SendBatch(ctx, batch).Close(); err != nil {
		return 0, fmt.Errorf("reserve send slots: %w", err)
	}
	return wait, nil
}

// Start is the last check before a request. In one step it looks at the pause, the
// lease, the retry limits, consent and address, and either saves the attempt or
// finishes the message. The limits are also checked in Finish, but a crash or
// stopped workers can use them up without a result.
func (s *Store) Start(ctx context.Context, m dispatch.Message, minLease time.Duration) (dispatch.Start, error) {
	ctx, cancel := context.WithTimeout(ctx, dispatch.QueueTimeout)
	defer cancel()
	var status dispatch.Status
	err := s.pool.QueryRow(ctx, `
WITH person AS (
    SELECT CASE m.channel WHEN 'sms' THEN u.sms_consent ELSE u.email_consent END AS consent,
        m.address IS NOT DISTINCT FROM CASE m.channel WHEN 'sms' THEN u.phone ELSE u.email END AS same_address,
        m.attempts < $4 AND coalesce(m.first_attempt_at > now() - $5::interval, true) AS may_try
    FROM messages m JOIN users u ON u.id = m.user_id
    WHERE m.id = $1
), checked AS (
    SELECT *, consent AND same_address AND may_try AS send FROM person
)
UPDATE messages m SET
    status = CASE
        WHEN send THEN 'queued'
        WHEN maybe_delivered THEN 'unknown'
        WHEN NOT consent THEN 'skipped_consent'
        WHEN NOT same_address THEN 'skipped_address'
        ELSE 'failed' END,
    attempts = CASE WHEN send THEN attempts + 1 ELSE attempts END,
    first_attempt_at = CASE WHEN send THEN coalesce(first_attempt_at, now()) ELSE first_attempt_at END,
    last_attempt_at = CASE WHEN send THEN now() ELSE last_attempt_at END,
    maybe_delivered = send OR maybe_delivered,
    lease = CASE WHEN send THEN lease END,
    lease_until = CASE WHEN send THEN lease_until END,
    finished_at = CASE WHEN NOT send THEN now() END
FROM checked
WHERE m.id = $1 AND m.lease = $2 AND m.lease_until >= now() + $3::interval
    AND NOT EXISTS (SELECT FROM channel_limits l WHERE l.channel = m.channel AND l.paused_until > now())
RETURNING m.status`, m.ID, m.Lease, minLease, dispatch.MaxAttempts, dispatch.MaxRetryTime).Scan(&status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dispatch.StartLost, nil
	case err != nil:
		return dispatch.StartLost, fmt.Errorf("start sending: %w", err)
	case status == dispatch.StatusQueued:
		return dispatch.StartSend, nil
	}
	return dispatch.StartSkipped, nil
}

// Finish saves what came out of an attempt, and ends the message if its next one
// would be too late. It also corrects the time of the attempt, because Start saves
// it before the message waits for its slot.
//
// Without the lease the message stays as it is, because another worker has it now.
// The request still happened, so it is listed and its pause counts. Only its listed
// time can then be wrong, because it is worked out from the message.
func (s *Store) Finish(ctx context.Context, m dispatch.Message, outcome dispatch.Outcome) error {
	ctx, cancel := context.WithTimeout(ctx, dispatch.QueueTimeout)
	defer cancel()
	// A pause only gets longer. Several answers can ask for one at the same time, and
	// a shorter one must not end it early.
	tag, err := s.pool.Exec(ctx, `
WITH pause AS (
    UPDATE channel_limits SET paused_until = greatest(paused_until, now() + $5::interval)
    WHERE $7 AND channel = $8
), attempt AS (
    INSERT INTO send_attempts (message_id, channel, started_at, result)
    SELECT id, channel, last_attempt_at + $6::interval, coalesce(nullif($9::text, ''), 'unexpected')
    FROM messages WHERE id = $1
), decided AS (
    SELECT id AS message_id, CASE
        WHEN $3::text <> 'queued' OR now() + $5::interval < first_attempt_at + $11::interval THEN $3::text
        WHEN $4 THEN 'unknown'
        ELSE 'failed' END AS new_status
    FROM messages WHERE id = $1
)
UPDATE messages SET status = new_status, maybe_delivered = $4, next_attempt_at = now() + $5::interval,
    attempts = CASE WHEN $7 THEN attempts - 1 ELSE attempts END,
    first_attempt_at = CASE WHEN $10 THEN first_attempt_at + $6::interval ELSE first_attempt_at END,
    last_attempt_at = last_attempt_at + $6::interval,
    finished_at = CASE WHEN new_status <> 'queued' THEN now() END, lease = NULL, lease_until = NULL
FROM decided
WHERE id = message_id AND lease = $2`,
		m.ID, m.Lease, string(outcome.Status), outcome.MaybeDelivered, outcome.RetryIn, outcome.SentAfter,
		outcome.Limited, m.Channel, outcome.Result, m.FirstAttemptAt == nil, dispatch.MaxRetryTime)
	if err != nil {
		return fmt.Errorf("save the result of sending: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errors.New("save the result of sending: the lease is lost")
	}
	return nil
}

// Release puts a message back as it was when it was claimed, because nothing was
// sent. Without the lease it changes nothing.
func (s *Store) Release(ctx context.Context, m dispatch.Message) error {
	ctx, cancel := context.WithTimeout(ctx, dispatch.QueueTimeout)
	defer cancel()
	_, err := s.pool.Exec(ctx, `
UPDATE messages SET attempts = $3, first_attempt_at = $4, last_attempt_at = $5, maybe_delivered = $6,
    lease = NULL, lease_until = NULL
WHERE id = $1 AND lease = $2`, m.ID, m.Lease, m.Attempts, m.FirstAttemptAt, m.LastAttemptAt, m.MaybeDelivered)
	if err != nil {
		return fmt.Errorf("release message: %w", err)
	}
	return nil
}
