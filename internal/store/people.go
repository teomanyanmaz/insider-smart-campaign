package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"insider-campaign/internal/campaign"
)

const peoplePerPage = 10

// ErrNoPerson means that there is no user with this ID.
var ErrNoPerson = errors.New("person not found")

// Person is a user in the consent list.
type Person struct {
	ID         int64
	Name       string
	SMS, Email Consent
}

// Consent is about one channel.
type Consent struct {
	Address string // Empty when unknown.
	Allowed bool
	Waiting bool // A message on this channel is still in the queue.
}

const readPeople = `
WITH waiting AS (
    SELECT user_id, max(id::text COLLATE "C") AS last, bool_or(channel = 'sms') AS sms, bool_or(channel = 'email') AS email
    FROM messages WHERE status = 'queued' GROUP BY user_id
)
SELECT u.id, trim(u.first_name || ' ' || u.last_name),
    coalesce(u.phone, ''), u.sms_consent, coalesce(w.sms, false),
    coalesce(u.email, ''), u.email_consent, coalesce(w.email, false)
FROM users u LEFT JOIN waiting w ON w.user_id = u.id `

func (s *Store) people(ctx context.Context, where string, args ...any) ([]Person, error) {
	rows, err := s.pool.Query(ctx, readPeople+where, args...)
	if err != nil {
		return nil, fmt.Errorf("read people: %w", err)
	}
	people, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Person, err error) {
		err = row.Scan(&p.ID, &p.Name, &p.SMS.Address, &p.SMS.Allowed, &p.SMS.Waiting, &p.Email.Address, &p.Email.Allowed, &p.Email.Waiting)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("read people: %w", err)
	}
	return people, nil
}

// WaitingPeople returns some of the people whose message is still in the queue. The
// last ones come first, because there is the most time left to change something.
func (s *Store) WaitingPeople(ctx context.Context) ([]Person, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	return s.people(ctx, "WHERE w.user_id IS NOT NULL ORDER BY w.last DESC LIMIT $1", peoplePerPage)
}

// People returns one page of all users, and whether there are more. after is the ID
// of the last person of the page before, or 0.
func (s *Store) People(ctx context.Context, after int64) (people []Person, more bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	// One more than a page shows whether there is a next one.
	people, err = s.people(ctx, "WHERE u.id > $1 ORDER BY u.id LIMIT $2", after, peoplePerPage+1)
	if err != nil || len(people) <= peoplePerPage {
		return people, false, err
	}
	return people[:peoplePerPage], true, nil
}

// SetConsent saves whether a person wants messages on a channel. It counts for every
// message whose last check comes later, also in campaigns that were already approved.
func (s *Store) SetConsent(ctx context.Context, id int64, channel campaign.Channel, allowed bool) (Person, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignTimeout)
	defer cancel()
	_, err := s.pool.Exec(ctx, `
UPDATE users SET sms_consent = CASE WHEN $2 = 'sms' THEN $3 ELSE sms_consent END,
    email_consent = CASE WHEN $2 = 'email' THEN $3 ELSE email_consent END
WHERE id = $1`, id, string(channel), allowed)
	if err != nil {
		return Person{}, fmt.Errorf("save consent: %w", err)
	}
	people, err := s.people(ctx, "WHERE u.id = $1", id)
	if err != nil {
		return Person{}, err
	}
	if len(people) == 0 {
		return Person{}, fmt.Errorf("save consent: %w", ErrNoPerson)
	}
	return people[0], nil
}
