package store

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/seed"
	"insider-campaign/internal/testdb"
)

var written = content.Texts{
	SMS:      "Merhaba {{first_name}}, 🛒 seni bekliyor",
	Email:    content.Email{Subject: `"Sepetin" \ '; DROP TABLE campaigns; --`, Body: "Merhaba,\n\n<b>görüşürüz</b>"},
	Fallback: "değerli müşterimiz",
}

func mustOpen(t *testing.T, db *Store, id int64) (campaign.Draft, MeasuredAudience) {
	t.Helper()
	draft, audience, err := db.OpenCampaign(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return draft, audience
}

func TestTextsAreSaved(t *testing.T) {
	db := New(testdb.Pool(t))
	draft := newDraft(t, rule("all_users", "is", "true"))
	saved, other := save(t, db, draft), save(t, db, draft)
	noSubject := written
	noSubject.Email.Subject = ""

	for i, step := range []struct {
		texts   content.Texts
		version int
	}{
		{content.Texts{}, 1}, // Nothing changes.
		{written, 2},
		{written, 2}, // A double click.
		{noSubject, 3},
		{content.Texts{}, 4}, // Emptied again.
	} {
		before, _ := mustOpen(t, db, saved.ID)
		got, err := db.SaveTexts(t.Context(), saved.ID, int32(before.Version), step.texts)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got.Texts != step.texts || got.Version != step.version {
			t.Errorf("step %d: got version %d with %+v, want %d with %+v", i, got.Version, got.Texts, step.version, step.texts)
		}
		if opened, _ := mustOpen(t, db, saved.ID); !reflect.DeepEqual(opened, got) {
			t.Errorf("step %d returned %+v, but stored %+v", i, got, opened)
		}
		got.Texts, got.Version = saved.Texts, saved.Version
		if !reflect.DeepEqual(got, saved) {
			t.Errorf("step %d changed more than the texts: %+v", i, got)
		}
	}
	if opened, _ := mustOpen(t, db, other.ID); !reflect.DeepEqual(opened, other) {
		t.Errorf("another campaign changed: %+v", opened)
	}
}

func TestTextsAreCleanedAndLimited(t *testing.T) {
	db := New(testdb.Pool(t))
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	got, err := db.SaveTexts(t.Context(), saved.ID, 1, content.Texts{
		SMS:      " Mer\u200bhaba\x00\r\n",
		Email:    content.Email{Subject: "Konu\nBcc: a", Body: "a\r\nb"},
		Fallback: "dost\num",
	})
	want := content.Texts{SMS: "Merhaba", Email: content.Email{Subject: "Konu Bcc: a", Body: "a\nb"}, Fallback: "dost um"}
	if err != nil || got.Texts != want {
		t.Fatalf("got %+v, %v, want %+v", got.Texts, err, want)
	}

	// Over 160 characters can be saved, because approval blocks it.
	longest := content.Texts{SMS: strings.Repeat("ş", content.MaxTextLength)}
	if got, err = db.SaveTexts(t.Context(), saved.ID, 2, longest); err != nil || got.Texts != longest {
		t.Errorf("a text of the maximum length was not saved: %v", err)
	}
	tooLong := content.Texts{SMS: longest.SMS + "ş"}
	if _, err := db.SaveTexts(t.Context(), saved.ID, 3, tooLong); !errors.Is(err, content.ErrTextTooLong) {
		t.Errorf("one character more: err = %v", err)
	}
	if opened, _ := mustOpen(t, db, saved.ID); opened.Texts != longest || opened.Version != 3 {
		t.Errorf("the refused text changed the campaign, version %d", opened.Version)
	}
}

func TestChannelsAreSaved(t *testing.T) {
	const sms, email = campaign.ChannelSMS, campaign.ChannelEmail
	db := New(testdb.Pool(t))
	draft := newDraft(t, rule("all_users", "is", "true"))
	draft.Channels, draft.ChannelsSource = []campaign.Channel{email, sms}, campaign.ChannelsFromBrief // The order of the AI.
	saved := save(t, db, draft)
	if _, err := db.SaveTexts(t.Context(), saved.ID, 1, written); err != nil {
		t.Fatal(err)
	}

	for i, step := range []struct {
		chosen, want []campaign.Channel
		source       campaign.ChannelsSource
		version      int
	}{
		{[]campaign.Channel{sms, email}, []campaign.Channel{email, sms}, campaign.ChannelsFromBrief, 2}, // Nothing changes.
		{[]campaign.Channel{sms}, []campaign.Channel{sms}, campaign.ChannelsMarketer, 3},
		{[]campaign.Channel{sms}, []campaign.Channel{sms}, campaign.ChannelsMarketer, 3},
		{[]campaign.Channel{email}, []campaign.Channel{email}, campaign.ChannelsMarketer, 4},
		{[]campaign.Channel{email, sms}, []campaign.Channel{sms, email}, campaign.ChannelsMarketer, 5},
	} {
		before, _ := mustOpen(t, db, saved.ID)
		got, err := db.SetChannels(t.Context(), saved.ID, int32(before.Version), step.chosen)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if !slices.Equal(got.Channels, step.want) || got.ChannelsSource != step.source || got.Version != step.version {
			t.Errorf("step %d: got %q from %q, version %d, want %q from %q, %d",
				i, got.Channels, got.ChannelsSource, got.Version, step.want, step.source, step.version)
		}
		if got.Texts != written {
			t.Errorf("step %d: removing a channel must keep its text, got %+v", i, got.Texts)
		}
		if opened, _ := mustOpen(t, db, saved.ID); !reflect.DeepEqual(opened, got) {
			t.Errorf("step %d returned %+v, but stored %+v", i, got, opened)
		}
	}

	for _, chosen := range [][]campaign.Channel{nil, {}, {"whatsapp"}, {sms, sms}} {
		if _, err := db.SetChannels(t.Context(), saved.ID, 5, chosen); !errors.Is(err, campaign.ErrInvalidChannels) {
			t.Errorf("%q: err = %v", chosen, err)
		}
	}
}

func TestAStaleSaveChangesNothing(t *testing.T) {
	db := New(testdb.Pool(t))
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	current, err := db.SaveTexts(t.Context(), saved.ID, 1, written)
	if err != nil {
		t.Fatal(err)
	}
	mine := content.Texts{SMS: "Başka"}
	sms := []campaign.Channel{campaign.ChannelSMS}

	for name, try := range map[string]struct {
		id      int64
		version int32
		want    error
	}{
		"the version before": {saved.ID, 1, campaign.ErrChanged},
		"a version to come":  {saved.ID, 3, campaign.ErrChanged},
		"unknown campaign":   {saved.ID + 1000, 1, campaign.ErrNotFound},
	} {
		if _, err := db.SaveTexts(t.Context(), try.id, try.version, mine); !errors.Is(err, try.want) {
			t.Errorf("texts, %s: err = %v, want %v", name, err, try.want)
		}
		if _, err := db.SetChannels(t.Context(), try.id, try.version, sms); !errors.Is(err, try.want) {
			t.Errorf("channels, %s: err = %v, want %v", name, err, try.want)
		}
	}
	// The answer to the first save got lost, so the browser sends it again.
	if again, err := db.SaveTexts(t.Context(), saved.ID, 1, written); err != nil || !reflect.DeepEqual(again, current) {
		t.Errorf("repeating a save: got %+v, %v", again, err)
	}
	if opened, _ := mustOpen(t, db, saved.ID); !reflect.DeepEqual(opened, current) {
		t.Errorf("the campaign changed: %+v", opened)
	}
	first, err := db.SetChannels(t.Context(), saved.ID, 2, sms)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := db.SetChannels(t.Context(), saved.ID, 2, sms); err != nil || !reflect.DeepEqual(again, first) {
		t.Errorf("repeating a channel choice: got %+v, %v", again, err)
	}
}

func TestOnlyOneOfManyTabsWins(t *testing.T) {
	db := New(testdb.Pool(t))
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	const tabs = 10
	errs := make([]error, tabs)
	var group sync.WaitGroup
	for i := range tabs {
		group.Go(func() {
			_, errs[i] = db.SaveTexts(t.Context(), saved.ID, 1, content.Texts{SMS: strings.Repeat("a", i+1)})
		})
	}
	group.Wait()

	opened, _ := mustOpen(t, db, saved.ID)
	winner := len(opened.Texts.SMS) - 1
	for i, err := range errs {
		if (i == winner) != (err == nil) || (err != nil && !errors.Is(err, campaign.ErrChanged)) {
			t.Errorf("tab %d: err = %v, but the text of tab %d is stored", i, err, winner)
		}
	}
	if opened.Version != 2 {
		t.Errorf("version = %d, want 2", opened.Version)
	}
}

var byMock = campaign.Author{Source: campaign.SourceMock}

func TestFillTextsKeepsWhatIsThere(t *testing.T) {
	db := New(testdb.Pool(t))
	ai := content.Texts{SMS: "ai sms", Email: content.Email{Subject: "ai subject", Body: "ai body"}, Fallback: "ai name"}
	onlyEmail := content.Texts{Email: ai.Email, Fallback: "ai name"}
	for _, tt := range []struct {
		name               string
		stored, fill, want content.Texts
		changed            bool
	}{
		{"nothing yet", content.Texts{}, ai, ai, true},
		{"SMS typed meanwhile", content.Texts{SMS: "mine"}, ai, content.Texts{SMS: "mine", Email: ai.Email, Fallback: "ai name"}, true},
		{"only a subject typed", content.Texts{Email: content.Email{Subject: "mine"}}, ai,
			content.Texts{SMS: "ai sms", Email: content.Email{Subject: "mine"}, Fallback: "ai name"}, true},
		{"only a body typed", content.Texts{Email: content.Email{Body: "mine"}}, ai,
			content.Texts{SMS: "ai sms", Email: content.Email{Body: "mine"}, Fallback: "ai name"}, true},
		{"email added later", content.Texts{SMS: "mine", Fallback: "my name"}, onlyEmail,
			content.Texts{SMS: "mine", Email: ai.Email, Fallback: "my name"}, true},
		{"everything typed meanwhile", written, ai, written, false},
		{"everything typed, without a replacement", content.Texts{SMS: "mine", Email: ai.Email}, ai, content.Texts{SMS: "mine", Email: ai.Email}, false},
		{"only SMS asked", content.Texts{}, content.Texts{SMS: "ai sms", Fallback: "ai name"}, content.Texts{SMS: "ai sms", Fallback: "ai name"}, true},
	} {
		saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
		before, err := db.SaveTexts(t.Context(), saved.ID, 1, tt.stored)
		if err != nil {
			t.Fatal(err)
		}
		got, err := db.FillTexts(t.Context(), saved.ID, tt.fill, byMock)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got.Texts != tt.want || (got.Version == before.Version+1) != tt.changed || got.Version > before.Version+1 {
			t.Errorf("%s: got version %d after %d with %+v\nwant %+v", tt.name, got.Version, before.Version, got.Texts, tt.want)
		}
		if opened, _ := mustOpen(t, db, saved.ID); !reflect.DeepEqual(opened, got) {
			t.Errorf("%s: returned %+v, but stored %+v", tt.name, got, opened)
		}
	}
}

func TestFillTextsChecksItsInput(t *testing.T) {
	db := New(testdb.Pool(t))
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	if _, err := db.FillTexts(t.Context(), saved.ID+1000, written, byMock); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("unknown campaign: err = %v", err)
	}
	if _, err := db.FillTexts(t.Context(), saved.ID, content.Texts{SMS: strings.Repeat("a", content.MaxTextLength+1)}, byMock); !errors.Is(err, content.ErrTextTooLong) {
		t.Errorf("huge text: err = %v", err)
	}
	for _, unknown := range []campaign.Author{{Source: "other"}, {Source: campaign.SourceMock, Fallback: "other"}} {
		if got, err := db.FillTexts(t.Context(), saved.ID, written, unknown); err == nil {
			t.Errorf("saved %+v for %+v", got.TextsBy, unknown)
		}
	}
	got, err := db.FillTexts(t.Context(), saved.ID, content.Texts{SMS: "a\u200bb\x00", Fallback: "c\nd"}, byMock)
	if want := (content.Texts{SMS: "ab", Fallback: "c d"}); err != nil || got.Texts != want {
		t.Errorf("got %+v, %v, want %+v", got.Texts, err, want)
	}
}

func TestTheAuthorOfTheTexts(t *testing.T) {
	db := New(testdb.Pool(t))
	claude := campaign.Author{Source: campaign.SourceClaude}
	slow := campaign.Author{Source: campaign.SourceMock, Fallback: campaign.FallbackTooSlow}
	busy := campaign.Author{Source: campaign.SourceMock, Fallback: campaign.FallbackBusy}
	sms := content.Texts{SMS: "ai sms", Fallback: "ai name"}
	email := content.Texts{Email: content.Email{Subject: "ai", Body: "ai"}, Fallback: "ai name"}
	for _, tt := range []struct {
		name                string
		first, second, want campaign.Author
		between             func(content.Texts) content.Texts // What the marketer does to the first text.
	}{
		{"both from Claude", claude, claude, claude, nil},
		{"the mock came second", claude, slow, slow, nil},
		{"the mock came first", slow, claude, slow, nil},
		{"the mock twice, the newest reason", slow, busy, busy, nil},
		{"the mock twice, once without a reason", slow, byMock, slow, nil},
		{"the mock's text was removed", slow, claude, claude, func(content.Texts) content.Texts { return content.Texts{} }},
		{"the mock's text was edited", slow, claude, slow, func(content.Texts) content.Texts { return content.Texts{SMS: "mine"} }},
		{"nothing left to write", claude, slow, claude, func(content.Texts) content.Texts { return content.Texts{SMS: "mine", Email: written.Email} }},
	} {
		saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
		got, err := db.FillTexts(t.Context(), saved.ID, sms, tt.first)
		if err != nil || got.TextsBy != tt.first {
			t.Fatalf("%s: after the first text: %+v, %v", tt.name, got.TextsBy, err)
		}
		if tt.between != nil {
			if _, err := db.SaveTexts(t.Context(), saved.ID, int32(got.Version), tt.between(got.Texts)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.FillTexts(t.Context(), saved.ID, email, tt.second); err != nil {
			t.Fatal(err)
		}
		if opened, _ := mustOpen(t, db, saved.ID); opened.TextsBy != tt.want {
			t.Errorf("%s: by %+v, want %+v", tt.name, opened.TextsBy, tt.want)
		}
	}
}

func TestTypedTextsHaveNoAuthor(t *testing.T) {
	db := New(testdb.Pool(t))
	if draft := saveWritten(t, db); draft.TextsBy != (campaign.Author{}) {
		t.Errorf("typed texts are by %+v", draft.TextsBy)
	}

	// Also after the texts of an AI were removed.
	draft := save(t, db, newDraft(t, rule("all_users", "is", "true")))
	draft, err := db.FillTexts(t.Context(), draft.ID, content.Texts{SMS: "ai"}, campaign.Author{Source: campaign.SourceMock, Fallback: campaign.FallbackBusy})
	if err != nil {
		t.Fatal(err)
	}
	for _, texts := range []content.Texts{{Fallback: "name"}, {SMS: "mine", Fallback: "name"}} {
		if draft, err = db.SaveTexts(t.Context(), draft.ID, int32(draft.Version), texts); err != nil || draft.TextsBy != (campaign.Author{}) {
			t.Errorf("%+v is by %+v, %v", texts, draft.TextsBy, err)
		}
	}
	claude := campaign.Author{Source: campaign.SourceClaude}
	if draft, err = db.FillTexts(t.Context(), draft.ID, content.Texts{Email: written.Email}, claude); err != nil || draft.TextsBy != claude {
		t.Errorf("the email is by %+v, %v", draft.TextsBy, err)
	}
}

// Whoever is first, an edit is never lost to the AI.
func TestAnEditDuringWritingWins(t *testing.T) {
	db := New(testdb.Pool(t))
	mine := content.Texts{SMS: "mine", Email: content.Email{Subject: "mine", Body: "mine"}, Fallback: "mine"}
	for range 20 {
		saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))
		var group sync.WaitGroup
		var editErr error
		group.Go(func() { _, editErr = db.SaveTexts(t.Context(), saved.ID, 1, mine) })
		group.Go(func() {
			if _, err := db.FillTexts(t.Context(), saved.ID, written, byMock); err != nil {
				t.Error(err)
			}
		})
		group.Wait()
		want := mine
		if editErr != nil { // The AI was first, so the marketer is told to look again.
			want = written
			if !errors.Is(editErr, campaign.ErrChanged) {
				t.Error(editErr)
			}
		}
		if opened, _ := mustOpen(t, db, saved.ID); opened.Texts != want || opened.Version != 2 {
			t.Errorf("stored %+v at version %d, want %+v", opened.Texts, opened.Version, want)
		}
	}
}

func TestLengthsFollowNamesAndConsent(t *testing.T) {
	member := func(id int64, name string) seed.User {
		return customer(id, func(u *seed.User) { u.CreatedAt, u.FirstName = draftDate.Add(-day), name })
	}
	pool := addUsers(t, []seed.User{member(1, "Ali"), member(2, "Abdurrahman"), member(3, "")})
	db := New(pool)
	saved := save(t, db, newDraft(t, rule("all_users", "is", "true")))

	if _, got := mustOpen(t, db, saved.ID); got.SMSLength != (content.Length{Limit: 160, Recipients: 3}) || got.SMSParts != 0 {
		t.Errorf("without texts: %+v, %d parts", got.SMSLength, got.SMSParts)
	}

	sms, subject := strings.Repeat("a", 153), strings.Repeat("b", 75)
	if _, err := db.SaveTexts(t.Context(), saved.ID, 1, content.Texts{
		SMS: sms + "{{first_name}}", Email: content.Email{Subject: subject + "{{first_name}}", Body: "c"}, Fallback: "dostum",
	}); err != nil {
		t.Fatal(err)
	}
	check := func(when string, wantSMS, wantSubject content.Length, wantParts int) {
		t.Helper()
		if _, got := mustOpen(t, db, saved.ID); got.SMSLength != wantSMS || got.SubjectLength != wantSubject || got.SMSParts != wantParts {
			t.Errorf("%s: got %+v, %+v, %d parts\nwant %+v, %+v, %d",
				when, got.SMSLength, got.SubjectLength, got.SMSParts, wantSMS, wantSubject, wantParts)
		}
	}
	check("everyone",
		content.Length{Limit: 160, Recipients: 3, TooLong: 1, Longest: sms + "Abdurrahman"},
		content.Length{Limit: 80, Recipients: 3, TooLong: 2, Longest: subject + "Abdurrahman"}, 2)

	if _, err := pool.Exec(t.Context(), "UPDATE users SET sms_consent = false WHERE id = 2"); err != nil {
		t.Fatal(err)
	}
	check("the long name withdrew SMS consent",
		content.Length{Limit: 160, Recipients: 2, Longest: sms + "dostum"},
		content.Length{Limit: 80, Recipients: 3, TooLong: 2, Longest: subject + "Abdurrahman"}, 1)

	if _, err := pool.Exec(t.Context(), "UPDATE users SET first_name = 'Ayşegül' WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	check("someone changed their name",
		content.Length{Limit: 160, Recipients: 2, Longest: sms + "Ayşegül"},
		content.Length{Limit: 80, Recipients: 3, TooLong: 3, Longest: subject + "Abdurrahman"}, 3)
}
