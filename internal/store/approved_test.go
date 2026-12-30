package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/segment"
	"insider-campaign/internal/testdb"
)

const markApproved = `UPDATE campaigns
SET status = 'approved', version = version + 1, approved_at = now(), approved_total_users = 5, approved_matched_users = 3
WHERE id = $1`

// everySave is each way to change a campaign. The campaign has the written
// texts, the email channel and nothing ignored, at version 2.
var everySave = map[string]func(ctx context.Context, db *Store, id int64) (campaign.Draft, error){
	"texts": func(ctx context.Context, db *Store, id int64) (campaign.Draft, error) {
		return db.SaveTexts(ctx, id, 2, content.Texts{SMS: "new"})
	},
	"channels": func(ctx context.Context, db *Store, id int64) (campaign.Draft, error) {
		return db.SetChannels(ctx, id, 2, []campaign.Channel{campaign.ChannelSMS})
	},
	"continue without": func(ctx context.Context, db *Store, id int64) (campaign.Draft, error) {
		return db.SetIgnored(ctx, id, 0, true)
	},
	"rule": func(ctx context.Context, db *Store, id int64) (campaign.Draft, error) {
		rule, err := segment.Parse([]byte(inVan))
		if err != nil {
			return campaign.Draft{}, err
		}
		return db.SetRule(ctx, id, 2, rule)
	},
	"AI texts": func(ctx context.Context, db *Store, id int64) (campaign.Draft, error) {
		return db.FillTexts(ctx, id, content.Texts{SMS: "ai", Fallback: "ai"}, campaign.Author{Source: campaign.SourceMock})
	},
}

func saveWritten(t *testing.T, db *Store) campaign.Draft {
	t.Helper()
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	draft, err := db.SaveTexts(t.Context(), saved.ID, 1, written)
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func TestAnApprovedCampaignIsFinal(t *testing.T) {
	pool := testdb.Pool(t)
	db := New(pool)
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	onlyEmail := content.Texts{Email: written.Email}
	if _, err := db.SaveTexts(t.Context(), saved.ID, 1, onlyEmail); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), markApproved, saved.ID); err != nil {
		t.Fatal(err)
	}
	approved, _ := mustOpen(t, db, saved.ID)
	if approved.Status != campaign.StatusApproved || approved.Version != 3 {
		t.Fatalf("status %q, version %d", approved.Status, approved.Version)
	}

	tries := map[string]func() (campaign.Draft, error){
		"texts with the newest version": func() (campaign.Draft, error) {
			return db.SaveTexts(t.Context(), saved.ID, 3, written)
		},
		"the same texts": func() (campaign.Draft, error) {
			return db.SaveTexts(t.Context(), saved.ID, 3, onlyEmail)
		},
		"channels with the newest version": func() (campaign.Draft, error) {
			return db.SetChannels(t.Context(), saved.ID, 3, []campaign.Channel{campaign.ChannelSMS})
		},
		"the same channels": func() (campaign.Draft, error) {
			return db.SetChannels(t.Context(), saved.ID, 3, approved.Channels)
		},
		"a rule with the newest version": func() (campaign.Draft, error) {
			return db.SetRule(t.Context(), saved.ID, 3, parse(t, inVan))
		},
		"the same rule": func() (campaign.Draft, error) {
			return db.SetRule(t.Context(), saved.ID, 3, approved.Rule)
		},
		"a preview": func() (campaign.Draft, error) {
			_, err := db.PreviewRule(t.Context(), saved.ID, parse(t, inVan))
			return campaign.Draft{}, err
		},
		"the same choice": func() (campaign.Draft, error) {
			return db.SetIgnored(t.Context(), saved.ID, 0, false)
		},
		"an unknown item": func() (campaign.Draft, error) {
			return db.SetIgnored(t.Context(), saved.ID, 99, true)
		},
	}
	for name, change := range everySave { // These know an older version.
		tries[name] = func() (campaign.Draft, error) { return change(t.Context(), db, saved.ID) }
	}
	for name, try := range tries {
		if _, err := try(); !errors.Is(err, campaign.ErrApproved) {
			t.Errorf("%s: err = %v, want ErrApproved", name, err)
		}
		if opened, _ := mustOpen(t, db, saved.ID); !reflect.DeepEqual(opened, approved) {
			t.Errorf("%s changed the campaign: %+v", name, opened)
		}
	}
}

// waitForLock returns once a query of this database waits for another one.
func waitForLock(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for range 500 {
		var waiting bool
		if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the save did not wait for the approval")
}

// A save that arrives while an approval runs must see how the approval ended.
func TestASaveWaitsForARunningApproval(t *testing.T) {
	pool := testdb.Pool(t)
	db := New(pool)
	for name, change := range everySave {
		for _, approves := range []bool{true, false} {
			before := saveWritten(t, db)
			if name == "AI texts" { // Something must be empty, or there is nothing to fill.
				var err error
				if before, err = db.SaveTexts(t.Context(), before.ID, 2, content.Texts{Email: written.Email}); err != nil {
					t.Fatal(err)
				}
			}
			approval, err := pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			// Without this, a failure below would hang, because closing the pool waits for it.
			t.Cleanup(func() { _ = approval.Rollback(context.Background()) })
			if _, err := approval.Exec(t.Context(), markApproved, before.ID); err != nil {
				t.Fatal(err)
			}
			result := make(chan error, 1)
			go func() {
				_, err := change(t.Context(), db, before.ID)
				result <- err
			}()
			waitForLock(t, pool)

			if approves {
				err = approval.Commit(t.Context())
			} else {
				err = approval.Rollback(t.Context())
			}
			if err != nil {
				t.Fatal(err)
			}
			err = <-result
			after, _ := mustOpen(t, db, before.ID)
			if approves {
				if !errors.Is(err, campaign.ErrApproved) {
					t.Errorf("%s during an approval: err = %v, want ErrApproved", name, err)
				}
				before.Status, before.Version = campaign.StatusApproved, before.Version+1
				if !reflect.DeepEqual(after, before) {
					t.Errorf("%s changed the approved campaign: %+v", name, after)
				}
			} else if err != nil || after.Status != campaign.StatusDraft || after.Version != before.Version+1 {
				t.Errorf("%s after a failed approval: %v, status %q, version %d after %d",
					name, err, after.Status, after.Version, before.Version)
			}
		}
	}
}

func TestStatusAndApprovalNumbersBelongTogether(t *testing.T) {
	pool := testdb.Pool(t)
	saved := save(t, New(pool), newDraft(t, rule("all_users", "is", "true")))
	for _, change := range []string{
		"status = 'approved'",
		"status = 'approved', approved_at = now(), approved_total_users = 5",
		"approved_at = now()",
		"status = 'sent'",
	} {
		_, err := pool.Exec(t.Context(), "UPDATE campaigns SET "+change+" WHERE id = $1", saved.ID)
		if pgErr := (*pgconn.PgError)(nil); !errors.As(err, &pgErr) || pgErr.Code != "23514" { // check_violation
			t.Errorf("%s: err = %v, want a check violation", change, err)
		}
	}
}
