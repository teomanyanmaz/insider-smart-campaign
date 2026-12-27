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
)

// fakeStore keeps drafts in memory. The database one is tested in internal/store.
type fakeStore struct {
	clockErr, saveErr error

	mu    sync.Mutex
	saved []NewDraft
}

func (f *fakeStore) Now(context.Context) (time.Time, error) { return time.Now(), f.clockErr }

func (f *fakeStore) SaveDraft(_ context.Context, draft NewDraft) (Draft, error) {
	if f.saveErr != nil {
		return Draft{}, f.saveErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved = append(f.saved, draft)
	return Draft{NewDraft: draft, ID: int64(len(f.saved)), Status: StatusDraft, Version: 1}, nil
}

// aiFunc is an AI that can wait, unlike fakeAI.
type aiFunc func(ctx context.Context) ([]byte, error)

func (f aiFunc) SuggestSegment(ctx context.Context, _ string, _ []string) ([]byte, error) {
	return f(ctx)
}

func instantAI(context.Context) ([]byte, error) { return []byte(goodAnswer), nil }

func TestCreateSavesTheDraft(t *testing.T) {
	store := &fakeStore{}
	ai := &fakeAI{answers: []string{answer(izmir, `"sms"`, `{"text": "kadın", "reason": "unknown_field"}, {"text": "yarın", "reason": "timing"}`)}}
	draft, err := NewDrafter(ai, SourceMock, store).Create(t.Context(), " \u200b"+brief+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(store.saved) != 1 || draft.ID != 1 {
		t.Fatalf("saved %d drafts and returned ID %d, want one", len(store.saved), draft.ID)
	}
	got := store.saved[0]
	if got.Brief != brief || ai.briefs[0] != brief {
		t.Errorf("saved the brief %q and asked about %q, want the cleaned %q", got.Brief, ai.briefs[0], brief)
	}
	if rule := got.Rule.Describe(got.AsOf); !slices.Equal(rule, []string{"Lives in İzmir"}) || got.Source != SourceMock {
		t.Errorf("rule = %q from %q", rule, got.Source)
	}
	want := []Item{{Unsupported{"kadın", ReasonUnknownField}, false}, {Unsupported{"yarın", ReasonTiming}, false}}
	if !slices.Equal(got.Unsupported, want) {
		t.Errorf("unsupported = %+v, want %+v, all still open", got.Unsupported, want)
	}
}

func TestChannelDefault(t *testing.T) {
	tests := []struct {
		named     string
		channels  []Channel
		fromBrief bool
	}{
		{``, []Channel{ChannelEmail}, false},
		{`"email"`, []Channel{ChannelEmail}, true},
		{`"sms"`, []Channel{ChannelSMS}, true},
		{`"sms", "email"`, []Channel{ChannelSMS, ChannelEmail}, true},
	}
	for _, tt := range tests {
		ai := &fakeAI{answers: []string{answer(izmir, tt.named, ``)}}
		got, err := NewDrafter(ai, SourceMock, &fakeStore{}).Create(t.Context(), brief)
		if err != nil || !slices.Equal(got.Channels, tt.channels) || got.ChannelsFromBrief != tt.fromBrief {
			t.Errorf("brief names [%s]: got %q, from the brief %v, %v; want %q, %v",
				tt.named, got.Channels, got.ChannelsFromBrief, err, tt.channels, tt.fromBrief)
		}
	}
}

func TestNothingIsSavedWithoutAUsableRule(t *testing.T) {
	down := errors.New("connection refused")
	noRule := answer(``, `"sms"`, `{"text": "kadın", "reason": "unknown_field"}`)
	tests := []struct {
		name, brief string
		ai          *fakeAI
		clockErr    error
		want        error
		calls       int
	}{
		{"empty brief", " \u200b\n", &fakeAI{}, nil, ErrEmptyBrief, 0},
		{"long brief", strings.Repeat("a", MaxBriefLength+1), &fakeAI{}, nil, ErrBriefTooLong, 0},
		{"no database clock", brief, &fakeAI{answers: []string{goodAnswer}}, down, down, 0},
		{"failed call", brief, &fakeAI{err: down}, nil, ErrAIFailed, 1},
		{"two invalid answers", brief, &fakeAI{answers: []string{"sorry", "no"}}, nil, ErrAIFailed, 2},
	}
	for _, tt := range tests {
		store := &fakeStore{clockErr: tt.clockErr}
		_, err := NewDrafter(tt.ai, SourceMock, store).Create(t.Context(), tt.brief)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
		if len(store.saved) > 0 || len(tt.ai.problems) != tt.calls {
			t.Errorf("%s: saved %d drafts after %d AI calls, want 0 after %d", tt.name, len(store.saved), len(tt.ai.problems), tt.calls)
		}
	}

	store := &fakeStore{}
	_, err := NewDrafter(&fakeAI{answers: []string{noRule}}, SourceMock, store).Create(t.Context(), brief)
	none, ok := errors.AsType[*NoAudienceError](err)
	if !ok || len(store.saved) > 0 {
		t.Fatalf("no usable rule: err = %v with %d drafts saved, want a NoAudienceError and none", err, len(store.saved))
	}
	if want := []Unsupported{{"kadın", ReasonUnknownField}}; !slices.Equal(none.Unsupported, want) {
		t.Errorf("no usable rule: unsupported = %q, want %q", none.Unsupported, want)
	}
}

// The marketer must not see a draft that doesn't exist, or blame the AI for it.
func TestAFailedSaveIsReported(t *testing.T) {
	down := errors.New("connection refused")
	draft, err := NewDrafter(&fakeAI{answers: []string{goodAnswer}}, SourceMock, &fakeStore{saveErr: down}).Create(t.Context(), brief)
	if !errors.Is(err, down) || errors.Is(err, ErrAIFailed) {
		t.Errorf("got draft %d, %v, want the database error", draft.ID, err)
	}
}

func TestAsOfIsReadBeforeTheAIIsCalled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		submitted := time.Now()
		slow := func(context.Context) ([]byte, error) {
			time.Sleep(10 * time.Second)
			return []byte(goodAnswer), nil
		}
		draft, err := NewDrafter(aiFunc(slow), SourceMock, &fakeStore{}).Create(t.Context(), brief)
		if err != nil || !draft.AsOf.Equal(submitted) {
			t.Errorf("as_of = %v, %v, want %v", draft.AsOf, err, submitted)
		}
	})
}

func TestHangingAIIsStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The first answer is invalid, so the limit has to cover the retry too.
		calls := 0
		ai := aiFunc(func(ctx context.Context) ([]byte, error) {
			if calls++; calls == 1 {
				time.Sleep(20 * time.Second)
				return []byte("sorry"), nil
			}
			<-ctx.Done()
			return nil, ctx.Err()
		})
		store, begin := &fakeStore{}, time.Now()
		_, err := NewDrafter(ai, SourceMock, store).Create(t.Context(), brief)
		if took := time.Since(begin); !errors.Is(err, ErrAIFailed) || took != 30*time.Second || calls != 2 || len(store.saved) > 0 {
			t.Errorf("err = %v after %s and %d calls, want ErrAIFailed after 30s and 2", err, took, calls)
		}
	})
}

func retryAfter(t *testing.T, err error) time.Duration {
	t.Helper()
	limited, ok := errors.AsType[*LimitError](err)
	if !ok {
		t.Fatalf("err = %v, want a LimitError", err)
	}
	return limited.RetryAfter
}

func TestTenBriefsPerMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := NewDrafter(aiFunc(instantAI), SourceMock, &fakeStore{})
		create := func() error {
			_, err := d.Create(t.Context(), brief)
			return err
		}
		for i := range 10 {
			if err := create(); err != nil {
				t.Fatalf("brief %d: %v", i+1, err)
			}
			// These never reach the AI, so they must not count.
			if _, err := d.Create(t.Context(), " "); !errors.Is(err, ErrEmptyBrief) {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
		}
		if got := retryAfter(t, create()); got != 50*time.Second {
			t.Errorf("retry after %s, want 50s, when the first brief is a minute old", got)
		}
		time.Sleep(50*time.Second - time.Nanosecond)
		if got := retryAfter(t, create()); got != time.Nanosecond {
			t.Errorf("retry after %s, want 1ns", got)
		}
		time.Sleep(time.Nanosecond)
		if err := create(); err != nil {
			t.Errorf("a minute after the first brief: %v", err)
		}
		// Only one place was free, not all ten.
		if got := retryAfter(t, create()); got != time.Second {
			t.Errorf("retry after %s, want 1s", got)
		}
	})
}

// Failed briefs also cost tokens.
func TestFailedBriefsCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := NewDrafter(&fakeAI{err: errors.New("overloaded")}, SourceMock, &fakeStore{})
		for range 10 {
			if _, err := d.Create(t.Context(), brief); !errors.Is(err, ErrAIFailed) {
				t.Fatal(err)
			}
		}
		_, err := d.Create(t.Context(), brief)
		retryAfter(t, err)
	})
}

func TestTwoBriefsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls, answers := 0, make(chan struct{})
		var mu sync.Mutex
		d := NewDrafter(aiFunc(func(ctx context.Context) ([]byte, error) {
			mu.Lock()
			calls++
			mu.Unlock()
			select {
			case <-answers:
				return []byte(goodAnswer), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}), SourceMock, &fakeStore{})

		first, cancel := context.WithCancel(t.Context())
		results := make(chan error, 20)
		send := func(ctx context.Context) {
			_, err := d.Create(ctx, brief)
			results <- err
		}
		go send(first)
		synctest.Wait()
		for range 19 {
			go send(t.Context())
		}
		synctest.Wait()
		if calls != 2 || len(results) != 18 {
			t.Fatalf("%d AI calls and %d answers, want 2 running and 18 refused", calls, len(results))
		}
		for range 18 {
			if got := retryAfter(t, <-results); got != 5*time.Second {
				t.Errorf("retry after %s, want 5s", got)
			}
		}

		// A browser that disconnects gives its place back.
		cancel()
		if err := <-results; !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
		go send(t.Context())
		synctest.Wait()
		if calls != 3 {
			t.Errorf("%d AI calls, want a third one in the free place", calls)
		}
		close(answers)
		for range 2 {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
		// The refused ones didn't count: 3 of 10 are used.
		for i := range 7 {
			if _, err := d.Create(t.Context(), brief); err != nil {
				t.Errorf("brief %d: %v", i+4, err)
			}
		}
	})
}
