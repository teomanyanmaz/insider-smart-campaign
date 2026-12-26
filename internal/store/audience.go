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
	var asOf time.Time
	if err := s.pool.QueryRow(ctx, "SELECT now()").Scan(&asOf); err != nil {
		return Audience{}, fmt.Errorf("read database time: %w", err)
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
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		limit := strconv.FormatInt(s.audienceTimeout.Milliseconds(), 10)
		if _, err := tx.Exec(ctx, "SELECT set_config('statement_timeout', $1, true)", limit); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
SELECT (SELECT count(*) FROM users WHERE created_at <= $1),
       count(*),
       count(*) FILTER (WHERE `+reachableBySMS+`),
       count(*) FILTER (WHERE `+reachableByEmail+`)
FROM users u
WHERE `+where, args...).Scan(&audience.TotalUsers, &audience.MatchedUsers, &audience.SMS, &audience.Email)
	})
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == queryCanceled {
		return Audience{}, ErrTooSlow
	}
	if err != nil {
		return Audience{}, fmt.Errorf("count audience: %w", err)
	}
	return audience, nil
}
