package campaign

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"insider-campaign/internal/content"
)

const (
	goodTexts = `{"sms": "Merhaba {{first_name}}", "email": {"subject": "Konu", "body": "Metin 🛒"}, "first_name_fallback": "dostum"}`
	badLink   = `{"sms": "Bak: evil.com", "email": {"subject": "Konu", "body": "Metin"}, "first_name_fallback": "dostum"}`
)

var (
	written = content.Texts{SMS: "Merhaba {{first_name}}", Email: content.Email{Subject: "Konu", Body: "Metin 🛒"}, Fallback: "dostum"}
	linked  = content.Texts{SMS: "Bak: evil.com", Email: content.Email{Subject: "Konu", Body: "Metin"}, Fallback: "dostum"}
	both    = []Channel{ChannelSMS, ChannelEmail}
)

// fakeTexts keeps one campaign in memory. The database one is tested in internal/store.
type fakeTexts struct {
	mu               sync.Mutex
	draft            Draft
	readErr, saveErr error
	saved            []content.Texts
}

func (f *fakeTexts) ReadDraft(context.Context, int64) (Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.draft, f.readErr
}

func (f *fakeTexts) FillTexts(ctx context.Context, _ int64, texts content.Texts, by Author) (Draft, error) {
	if err := ctx.Err(); err != nil {
		return Draft{}, err
	}
	if f.saveErr != nil {
		return Draft{}, f.saveErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved = append(f.saved, texts)
	f.draft.Texts, f.draft.TextsBy = texts, by
	return f.draft, nil
}

func newFakeTexts() *fakeTexts {
	return &fakeTexts{draft: Draft{NewDraft: NewDraft{Brief: brief}, ID: 7}}
}

// scriptedAI gives the prepared answers in order, cut into small pieces.
type scriptedAI struct {
	answers  []string
	failAt   int // This call fails halfway. The first is 1.
	requests []TextRequest
}

func (a *scriptedAI) WriteTexts(_ context.Context, request TextRequest, send func([]byte) error) error {
	a.requests = append(a.requests, request)
	answer := []byte(a.answers[len(a.requests)-1])
	fails := len(a.requests) == a.failAt
	if fails {
		answer = answer[:len(answer)/2]
	}
	for piece := range slices.Chunk(answer, 5) {
		if err := send(piece); err != nil {
			return err
		}
	}
	if fails {
		return errors.New("overloaded")
	}
	return nil
}

type textAIFunc func(ctx context.Context, request TextRequest, send func([]byte) error) error

func (f textAIFunc) WriteTexts(ctx context.Context, request TextRequest, send func([]byte) error) error {
	return f(ctx, request, send)
}

// screen is what the page would show.
type screen struct {
	starts int
	texts  map[content.Field]string
	pieces int
	fail   func(pieces int) error
}

func (s *screen) Start() error {
	s.starts++
	s.texts = map[content.Field]string{}
	return nil
}

func (s *screen) Text(piece content.Piece) error {
	s.pieces++
	if s.fail != nil {
		if err := s.fail(s.pieces); err != nil {
			return err
		}
	}
	s.texts[piece.Field] += piece.Text
	return nil
}

func TestWriteShowsAndSavesTheTexts(t *testing.T) {
	store, ai, page := newFakeTexts(), &scriptedAI{answers: []string{goodTexts}}, &screen{}
	draft, err := NewWriter(ai, SourceMock, store).Write(t.Context(), 7, both, page)
	if err != nil || draft.Texts != written || !slices.Equal(store.saved, []content.Texts{written}) {
		t.Fatalf("got %+v, %v, saved %+v", draft.Texts, err, store.saved)
	}
	shown := content.Texts{
		SMS:      page.texts[content.FieldSMS],
		Email:    content.Email{Subject: page.texts[content.FieldSubject], Body: page.texts[content.FieldBody]},
		Fallback: page.texts[content.FieldFallback],
	}
	if shown != written || page.starts != 1 || page.pieces < 10 {
		t.Errorf("showed %+v in %d pieces after %d starts", shown, page.pieces, page.starts)
	}
	if got := ai.requests[0]; got.Brief != brief || got.Wanted != (content.Wanted{SMS: true, Email: true}) || got.Problems != nil {
		t.Errorf("asked for %+v", got)
	}
}

func TestOnlyTheAskedChannelIsWritten(t *testing.T) {
	const onlyEmail = `{"email": {"subject": "Konu", "body": "Metin"}, "first_name_fallback": "dostum"}`
	store, ai := newFakeTexts(), &scriptedAI{answers: []string{onlyEmail}}
	store.draft.Texts.SMS = "Elle yazıldı"
	if _, err := NewWriter(ai, SourceMock, store).Write(t.Context(), 7, []Channel{ChannelEmail}, &screen{}); err != nil {
		t.Fatal(err)
	}
	if want := (content.Wanted{Email: true}); ai.requests[0].Wanted != want {
		t.Errorf("asked for %+v, want %+v", ai.requests[0].Wanted, want)
	}
}

func TestOneRetry(t *testing.T) {
	const (
		broken  = `Here you go: {"sms": "Merhaba"}`
		noEmail = `{"sms": "Merhaba", "first_name_fallback": "dostum"}`
		noStart = `{"email": {}, "sms": "a", "first_name_fallback": "b"}`
	)
	tooLarge := `{"sms": "` + strings.Repeat("a", 2*content.MaxOutputBytes) + `"}`
	hugeSMS := `{"sms": "` + strings.Repeat("a", content.MaxTextLength+1) + `", "email": {"subject": "a", "body": "b"}, "first_name_fallback": "c"}`
	for _, tt := range []struct {
		name    string
		answers []string
		failAt  int
		calls   int
		want    content.Texts // Empty when nothing may be saved.
	}{
		{"good at once", []string{goodTexts}, 0, 1, written},
		{"broken, then good", []string{broken, goodTexts}, 0, 2, written},
		{"new link, then good", []string{badLink, goodTexts}, 0, 2, written},
		{"too large, then good", []string{tooLarge, goodTexts}, 0, 2, written},
		{"new link twice", []string{badLink, badLink}, 0, 2, linked},
		{"broken, then a new link", []string{broken, badLink}, 0, 2, linked},
		// The first answer is better than nothing.
		{"new link, then broken", []string{badLink, broken}, 0, 2, linked},
		{"new link, then the AI is down", []string{badLink, goodTexts}, 2, 2, linked},

		{"broken twice", []string{broken, broken}, 0, 2, content.Texts{}},
		{"no email twice", []string{noEmail, noEmail}, 0, 2, content.Texts{}},
		{"empty email twice", []string{noStart, noStart}, 0, 2, content.Texts{}},
		{"too large twice", []string{tooLarge, tooLarge}, 0, 2, content.Texts{}},
		{"a text over 5,000 twice", []string{hugeSMS, hugeSMS}, 0, 2, content.Texts{}},
		{"cut off twice", []string{goodTexts[:60], goodTexts[:60]}, 0, 2, content.Texts{}},
		{"the AI is down", []string{goodTexts}, 1, 1, content.Texts{}},
	} {
		store, ai, page := newFakeTexts(), &scriptedAI{answers: tt.answers, failAt: tt.failAt}, &screen{}
		_, err := NewWriter(ai, SourceMock, store).Write(t.Context(), 7, both, page)
		if tt.want == (content.Texts{}) {
			if !errors.Is(err, ErrWriteFailed) || len(store.saved) > 0 {
				t.Errorf("%s: err = %v and saved %+v, want ErrWriteFailed", tt.name, err, store.saved)
			}
		} else if err != nil || !slices.Equal(store.saved, []content.Texts{tt.want}) {
			t.Errorf("%s: saved %+v, %v, want %+v", tt.name, store.saved, err, tt.want)
		}
		if len(ai.requests) != tt.calls || page.starts != tt.calls {
			t.Errorf("%s: %d calls and %d starts, want %d", tt.name, len(ai.requests), page.starts, tt.calls)
		}
	}
}

// Without a limit while reading, an endless answer would fill the memory.
func TestReadingStopsAtTheLimit(t *testing.T) {
	calls, piece := 0, []byte(strings.Repeat("a", 1000))
	ai := textAIFunc(func(_ context.Context, _ TextRequest, send func([]byte) error) error {
		calls++
		for accepted := 0; accepted < 4*content.MaxOutputBytes; accepted += len(piece) {
			if err := send(piece); err != nil {
				return err
			}
			if accepted+len(piece) > content.MaxOutputBytes {
				t.Fatalf("read more than %d bytes", content.MaxOutputBytes)
			}
		}
		return nil
	})
	_, err := NewWriter(ai, SourceMock, newFakeTexts()).Write(t.Context(), 7, both, &screen{})
	if !errors.Is(err, ErrWriteFailed) || calls != 2 {
		t.Errorf("err = %v after %d calls", err, calls)
	}
}

func TestTheRetryKnowsWhatWasWrong(t *testing.T) {
	ai := &scriptedAI{answers: []string{badLink, goodTexts}}
	if _, err := NewWriter(ai, SourceMock, newFakeTexts()).Write(t.Context(), 7, both, &screen{}); err != nil {
		t.Fatal(err)
	}
	if got := ai.requests[1].Problems; len(got) != 1 || !strings.Contains(got[0], "evil.com") {
		t.Errorf("problems = %q", got)
	}

	// A made-up key ends up in the message, so its length must be limited.
	ai = &scriptedAI{answers: []string{`{"` + strings.Repeat("k", 10_000) + `": 1}`, goodTexts}}
	if _, err := NewWriter(ai, SourceMock, newFakeTexts()).Write(t.Context(), 7, both, &screen{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ai.requests[1].Problems, ""); len(got) > 1000 {
		t.Errorf("the problems are %d bytes long", len(got))
	}
}

func TestRefusedBeforeTheAIIsCalled(t *testing.T) {
	down := errors.New("connection refused")
	for _, tt := range []struct {
		name     string
		channels []Channel
		texts    content.Texts
		readErr  error
		want     error
	}{
		{"no channel", nil, content.Texts{}, nil, ErrInvalidChannels},
		{"unknown channel", []Channel{"fax"}, content.Texts{}, nil, ErrInvalidChannels},
		{"unknown campaign", both, content.Texts{}, ErrNotFound, ErrNotFound},
		{"database down", both, content.Texts{}, down, down},
		{"both written", both, written, nil, ErrWritten},
		{"one of them written", both, content.Texts{SMS: "a"}, nil, ErrWritten},
		{"only a subject typed", []Channel{ChannelEmail}, content.Texts{Email: content.Email{Subject: "a"}}, nil, ErrWritten},
	} {
		store, ai, page := newFakeTexts(), &scriptedAI{answers: []string{goodTexts}}, &screen{}
		store.draft.Texts, store.readErr = tt.texts, tt.readErr
		_, err := NewWriter(ai, SourceMock, store).Write(t.Context(), 7, tt.channels, page)
		if !errors.Is(err, tt.want) || len(ai.requests) > 0 || page.starts > 0 || len(store.saved) > 0 {
			t.Errorf("%s: err = %v after %d calls and %d starts, want %v before both", tt.name, err, len(ai.requests), page.starts, tt.want)
		}
	}
}

func TestAnApprovedCampaignCostsNoAICall(t *testing.T) {
	store, ai, page := newFakeTexts(), &scriptedAI{answers: []string{goodTexts}}, &screen{}
	store.draft.Status = StatusApproved // Without texts, so only the status can refuse it.
	_, err := NewWriter(ai, SourceMock, store).Write(t.Context(), 7, both, page)
	if !errors.Is(err, ErrApproved) || len(ai.requests) > 0 || page.starts > 0 || len(store.saved) > 0 {
		t.Errorf("err = %v after %d calls and %d starts", err, len(ai.requests), page.starts)
	}
}

func TestApprovedWhileTheAIWrites(t *testing.T) {
	store := newFakeTexts()
	store.saveErr = ErrApproved
	_, err := NewWriter(&scriptedAI{answers: []string{goodTexts}}, SourceMock, store).Write(t.Context(), 7, both, &screen{})
	if !errors.Is(err, ErrApproved) || errors.Is(err, ErrWriteFailed) {
		t.Errorf("err = %v, want ErrApproved", err)
	}
}

func TestAFailedSaveIsNotBlamedOnTheAI(t *testing.T) {
	store, down := newFakeTexts(), errors.New("connection refused")
	store.saveErr = down
	_, err := NewWriter(&scriptedAI{answers: []string{goodTexts}}, SourceMock, store).Write(t.Context(), 7, both, &screen{})
	if !errors.Is(err, down) || errors.Is(err, ErrWriteFailed) {
		t.Errorf("err = %v, want the database error", err)
	}
}

func TestClosingThePageStopsTheAI(t *testing.T) {
	gone := errors.New("broken pipe")
	for _, name := range []string{"sending fails", "sending fails, but the AI ignores it", "the request is cancelled", "cancelled after the last piece"} {
		ctx, cancel := context.WithCancel(t.Context())
		store, page, sent := newFakeTexts(), &screen{}, 0
		ai := textAIFunc(func(ctx context.Context, _ TextRequest, send func([]byte) error) error {
			for piece := range slices.Chunk([]byte(goodTexts), 5) {
				sent++
				if err := send(piece); err != nil && name != "sending fails, but the AI ignores it" {
					return err
				}
			}
			if name == "cancelled after the last piece" {
				cancel()
			}
			return nil
		})
		page.fail = func(pieces int) error {
			if pieces == 3 && strings.HasPrefix(name, "sending fails") {
				return gone
			}
			if pieces == 3 && name == "the request is cancelled" {
				cancel()
			}
			return nil
		}
		_, err := NewWriter(ai, SourceMock, store).Write(ctx, 7, both, page)
		if err == nil || errors.Is(err, ErrWriteFailed) || len(store.saved) > 0 || page.starts != 1 {
			t.Errorf("%s: err = %v, saved %+v after %d starts", name, err, store.saved, page.starts)
		}
		if name != "cancelled after the last piece" && page.pieces != 3 {
			t.Errorf("%s: %d pieces were shown", name, page.pieces)
		}
		cancel()
	}
}

func TestWritingTakesAtMostAMinute(t *testing.T) {
	for name, first := range map[string]string{"nothing usable": "sorry", "a usable first answer": badLink} {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			ai := textAIFunc(func(ctx context.Context, _ TextRequest, send func([]byte) error) error {
				if calls++; calls == 1 {
					time.Sleep(40 * time.Second)
					return send([]byte(first))
				}
				<-ctx.Done()
				return ctx.Err()
			})
			store, begin := newFakeTexts(), time.Now()
			_, err := NewWriter(ai, SourceMock, store).Write(t.Context(), 7, both, &screen{})
			if took := time.Since(begin); took != time.Minute || calls != 2 {
				t.Errorf("%s: took %s and %d calls, want 1m and 2", name, took, calls)
			}
			if first == badLink {
				if err != nil || !slices.Equal(store.saved, []content.Texts{linked}) {
					t.Errorf("%s: saved %+v, %v", name, store.saved, err)
				}
			} else if !errors.Is(err, ErrWriteFailed) || len(store.saved) > 0 {
				t.Errorf("%s: err = %v, saved %+v", name, err, store.saved)
			}
		})
	}
}

func TestACampaignIsWrittenOnceAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, calls := newFakeTexts(), 0
		finish := make(chan struct{})
		w := NewWriter(textAIFunc(func(_ context.Context, _ TextRequest, send func([]byte) error) error {
			calls++
			<-finish
			return send([]byte(goodTexts))
		}), SourceMock, store)

		first := make(chan error, 1)
		go func() {
			_, err := w.Write(t.Context(), 7, both, &screen{})
			first <- err
		}()
		synctest.Wait()
		// Also for the other channel, because the campaign has one replacement for both.
		for _, channels := range [][]Channel{both, {ChannelEmail}} {
			if _, err := w.Write(t.Context(), 7, channels, &screen{}); !errors.Is(err, ErrWriting) {
				t.Errorf("a second tab: err = %v, want ErrWriting", err)
			}
		}
		close(finish)
		if err := <-first; err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(t.Context(), 7, both, &screen{}); !errors.Is(err, ErrWritten) || calls != 1 {
			t.Errorf("afterwards: err = %v after %d calls, want ErrWritten after 1", err, calls)
		}
	})
}

func TestAFailureDoesntBlockTheCampaign(t *testing.T) {
	ai := &scriptedAI{answers: []string{goodTexts, goodTexts}, failAt: 1}
	w := NewWriter(ai, SourceMock, newFakeTexts())
	if _, err := w.Write(t.Context(), 7, both, &screen{}); !errors.Is(err, ErrWriteFailed) {
		t.Fatal(err)
	}
	if _, err := w.Write(t.Context(), 7, both, &screen{}); err != nil {
		t.Errorf("trying again: %v", err)
	}
}

func TestTextsHaveTheirOwnLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fail := errors.New("overloaded")
		store := newFakeTexts()
		w := NewWriter(textAIFunc(func(context.Context, TextRequest, func([]byte) error) error { return fail }), SourceMock, store)
		for i := range 10 {
			if _, err := w.Write(t.Context(), int64(i), both, &screen{}); !errors.Is(err, fail) {
				t.Fatalf("call %d: %v", i+1, err)
			}
		}
		page := &screen{}
		_, err := w.Write(t.Context(), 11, both, page)
		if got := retryAfter(t, err); got != time.Minute || page.starts > 0 {
			t.Errorf("retry after %s with %d starts, want 1m and none", got, page.starts)
		}

		// Two at once, each for its own campaign.
		time.Sleep(time.Minute)
		finish := make(chan struct{})
		w = NewWriter(textAIFunc(func(context.Context, TextRequest, func([]byte) error) error { <-finish; return fail }), SourceMock, store)
		var group sync.WaitGroup
		for i := range 2 {
			group.Go(func() { _, _ = w.Write(t.Context(), int64(i), both, &screen{}) })
		}
		synctest.Wait()
		_, err = w.Write(t.Context(), 3, both, page)
		retryAfter(t, err)
		close(finish)
		group.Wait()
	})
}
