package migrations_test

import (
	"os"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"

	"insider-campaign/internal/testdb"
	"insider-campaign/migrations"
)

// The migrate service runs on every start, so a second run must be safe.
func TestUpTwice(t *testing.T) {
	pool := testdb.Pool(t) // Already migrated once.
	if err := migrations.Up(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	var users int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM users").Scan(&users); err != nil {
		t.Fatal(err)
	}
}

// Drafts from before there were texts must keep working.
func TestOldDraftsGetEmptyTexts(t *testing.T) {
	tx, err := testdb.Pool(t).Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	run := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	migrate := func(name string) {
		t.Helper()
		sql, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		run(string(sql))
	}

	run("CREATE SCHEMA before; SET LOCAL search_path TO before") // Next to the migrated tables.
	migrate("00002_campaigns.sql")
	run(`INSERT INTO campaigns (brief, as_of, rule, channels, channels_from_brief, unsupported, ai_source)
		VALUES ('named', now(), '{}', '{sms}', true, '[]', 'mock'), ('default', now(), '{}', '{email}', false, '[]', 'mock')`)
	migrate("00003_campaign_texts.sql")

	type row struct{ Brief, Source, Texts string }
	rows, err := tx.Query(t.Context(), `SELECT brief, channels_source, sms_text || email_subject || email_body || first_name_fallback
		FROM campaigns ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		t.Fatal(err)
	}
	if want := []row{{"named", "brief", ""}, {"default", "default", ""}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	migrate("00004_campaign_approval.sql")
	var drafts int
	if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM campaigns WHERE status = 'draft' AND approved_at IS NULL").Scan(&drafts); err != nil {
		t.Fatal(err)
	}
	if drafts != 2 {
		t.Errorf("%d of 2 old drafts are still drafts", drafts)
	}

	// Before Claude, every text that wasn't typed came from the mock AI.
	run("UPDATE campaigns SET email_body = 'a' WHERE brief = 'default'")
	migrate("00010_ai_fallback.sql")
	var named, written string
	if err := tx.QueryRow(t.Context(), `SELECT max(texts_source) FILTER (WHERE brief = 'named'), max(texts_source) FILTER (WHERE brief = 'default')
		FROM campaigns`).Scan(&named, &written); err != nil {
		t.Fatal(err)
	}
	if named != "" || written != "mock" {
		t.Errorf("texts from %q without a text and %q with one", named, written)
	}

	// Until now nobody could change a rule.
	migrate("00011_rule_edited.sql")
	var edited int
	if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM campaigns WHERE rule_edited").Scan(&edited); err != nil {
		t.Fatal(err)
	}
	if edited != 0 {
		t.Errorf("%d old rules count as edited", edited)
	}
}
