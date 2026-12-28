package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/segment"
)

// ErrTooSlow means an audience query hit its time limit.
var ErrTooSlow = errors.New("audience query took too long")

const (
	audienceTimeout = 3 * time.Second
	queryCanceled   = "57014"
)

// Who can be reached on each channel. This is the only place that decides it,
// and every audience query uses it. Consent is always the current value.
const (
	reachableBySMS   = "u.sms_consent AND u.phone IS NOT NULL"
	reachableByEmail = "u.email_consent AND u.email IS NOT NULL"
)

// Store runs queries on the campaign database.
type Store struct {
	pool            *pgxpool.Pool
	audienceTimeout time.Duration
}

// New returns a Store that uses pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, audienceTimeout: audienceTimeout}
}

// Audience is how many users a rule matches, and how many of those can get a
// message on each channel.
type Audience struct {
	AsOf         time.Time
	TotalUsers   int
	MatchedUsers int
	SMS, Email   int
}

// PreviewAudience counts the audience with the current database time as as_of.
func (s *Store) PreviewAudience(ctx context.Context, rule segment.Rule) (Audience, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*s.audienceTimeout)
	defer cancel()
	asOf, err := s.Now(ctx)
	if err != nil {
		return Audience{}, err
	}
	return s.CountAudience(ctx, rule, asOf)
}

// CountAudience counts the audience of a rule whose dates start from asOf.
func (s *Store) CountAudience(ctx context.Context, rule segment.Rule, asOf time.Time) (Audience, error) {
	where, args, err := rule.Compile(asOf)
	if err != nil {
		return Audience{}, err
	}
	audience := Audience{AsOf: asOf}
	err = s.readAudience(ctx, s.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
SELECT (SELECT count(*) FROM users WHERE created_at <= $1),
       count(*),
       count(*) FILTER (WHERE `+reachableBySMS+`),
       count(*) FILTER (WHERE `+reachableByEmail+`)
FROM users u
WHERE `+where, args...).Scan(&audience.TotalUsers, &audience.MatchedUsers, &audience.SMS, &audience.Email)
	})
	if err != nil {
		return Audience{}, fmt.Errorf("count audience: %w", err)
	}
	return audience, nil
}

// ReadReach returns everyone who matches the rule, with their addresses. Go
// fills the names into the texts and counts the characters, because PostgreSQL
// could count some of them differently. It is one query, so orders and consent
// can't change between its numbers.
func (s *Store) ReadReach(ctx context.Context, rule segment.Rule, asOf time.Time) (campaign.Reach, error) {
	return s.readReach(ctx, s.pool, rule, asOf)
}

func (s *Store) readReach(ctx context.Context, db beginner, rule segment.Rule, asOf time.Time) (campaign.Reach, error) {
	where, args, err := rule.Compile(asOf)
	if err != nil {
		return campaign.Reach{}, err
	}
	var reach campaign.Reach
	err = s.readAudience(ctx, db, func(tx pgx.Tx) error {
		// An address without consent isn't read, so nothing can use it by mistake.
		// The join gives a row with the total also when nobody matches.
		rows, err := tx.Query(ctx, `
WITH people AS (
    SELECT u.id, u.first_name,
           CASE WHEN `+reachableBySMS+` THEN u.phone END AS phone,
           CASE WHEN `+reachableByEmail+` THEN u.email END AS email
    FROM users u
    WHERE `+where+`
)
SELECT now(), (SELECT count(*) FROM users WHERE created_at <= $1),
       p.id, coalesce(p.first_name, ''), coalesce(p.phone, ''), coalesce(p.email, '')
FROM (SELECT) AS always LEFT JOIN people p ON true
ORDER BY p.id`, args...)
		if err != nil {
			return err
		}
		var id *int64
		var person campaign.Person
		_, err = pgx.ForEachRow(rows, []any{&reach.CountedAt, &reach.TotalUsers, &id, &person.FirstName, &person.Phone, &person.Email}, func() error {
			if id != nil {
				person.UserID = *id
				reach.People = append(reach.People, person)
			}
			return nil
		})
		return err
	})
	if err != nil {
		return campaign.Reach{}, fmt.Errorf("read audience: %w", err)
	}
	return reach, nil
}

// beginner is a pool, or a transaction that is already open.
type beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// readAudience runs an audience query that can't change data and is stopped
// when it takes too long. Both also hold inside the approval, which writes:
// there it is a savepoint, and going back to it ends the two limits.
func (s *Store) readAudience(ctx context.Context, db beginner, query func(pgx.Tx) error) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	limit := strconv.FormatInt(s.audienceTimeout.Milliseconds(), 10)
	_, err = tx.Exec(ctx, "SELECT set_config('transaction_read_only', 'on', true), set_config('statement_timeout', $1, true)", limit)
	if err == nil {
		err = query(tx)
	}
	// There is nothing to save, so it always goes back.
	if rollbackErr := tx.Rollback(ctx); err == nil {
		err = rollbackErr
	}
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == queryCanceled {
		return ErrTooSlow
	}
	return err
}
