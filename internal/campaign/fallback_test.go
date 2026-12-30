package campaign

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"insider-campaign/internal/content"
)

// step is one call to an AI: what it answers, and how the call ends.
type step struct {
	answer string
	err    error
}

// steps is an AI that goes through its steps. After the last one it hangs.
type steps struct {
	list  []step
	calls int
}

func (s *steps) next(ctx context.Context) step {
	if s.calls++; s.calls > len(s.list) {
		<-ctx.Done()
		return step{err: ctx.Err()}
	}
	return s.list[s.calls-1]
}

func (s *steps) SuggestSegment(ctx context.Context, _ string, _ []string) ([]byte, error) {
	now := s.next(ctx)
	return []byte(now.answer), now.err
}

func (s *steps) WriteTexts(ctx context.Context, _ TextRequest, send func([]byte) error) error {
	now := s.next(ctx)
	for piece := range slices.Chunk([]byte(now.answer), 5) {
		if err := send(piece); err != nil {
			return err
		}
	}
	return now.err
}

const mockTexts = `{"sms": "Sahte", "email": {"subject": "Sahte konu", "body": "Sahte metin"}, "first_name_fallback": "sahte"}`

var (
	mocked  = content.Texts{SMS: "Sahte", Email: content.Email{Subject: "Sahte konu", Body: "Sahte metin"}, Fallback: "sahte"}
	busyErr = &CallError{FallbackBusy, errors.New("status 429")}
)

func byMock(reason FallbackReason) Author { return Author{SourceMock, reason} }

func TestTheMockReadsTheBriefWhenACallFails(t *testing.T) {
	invalid, unfinished := step{answer: "sorry"}, step{answer: goodAnswer, err: fmt.Errorf("%w: max_tokens", ErrUnfinished)}
	for _, tt := range []struct {
		name  string
		steps []step
		want  Author
		err   error // Then nothing takes over.
	}{
		{"it works", []step{{answer: goodAnswer}}, Author{Source: SourceClaude}, nil},
		{"invalid, then good", []step{invalid, {answer: goodAnswer}}, Author{Source: SourceClaude}, nil},
		{"unfinished, then good", []step{unfinished, {answer: goodAnswer}}, Author{Source: SourceClaude}, nil},

		{"key rejected", []step{{err: &CallError{FallbackKeyRejected, errors.New("status 401")}}}, byMock(FallbackKeyRejected), nil},
		{"busy", []step{{err: fmt.Errorf("ask: %w", busyErr)}}, byMock(FallbackBusy), nil},
		{"an unknown error", []step{{err: errors.New("surprise")}}, byMock(FallbackFailed), nil},
		{"invalid, then busy", []step{invalid, {err: busyErr}}, byMock(FallbackBusy), nil},

		{"refused", []step{{err: fmt.Errorf("%w: message 1", ErrRefused)}}, Author{}, ErrRefused},
		{"invalid, then refused", []step{invalid, {err: ErrRefused}}, Author{}, ErrRefused},
		{"invalid twice", []step{invalid, invalid}, Author{}, ErrInvalidOutput},
		{"unfinished twice", []step{unfinished, unfinished}, Author{}, ErrInvalidOutput},
	} {
		claude, mock, store := &steps{list: tt.steps}, &steps{list: []step{{answer: goodAnswer}}}, &fakeStore{}
		draft, err := NewDrafter(claude, SourceClaude, store).WithFallback(mock).Create(t.Context(), brief)
		if tt.err != nil {
			if !errors.Is(err, ErrAIFailed) || !errors.Is(err, tt.err) || mock.calls > 0 || len(store.saved) > 0 {
				t.Errorf("%s: err = %v, %d calls to the mock and %d drafts, want %v and none", tt.name, err, mock.calls, len(store.saved), tt.err)
			}
		} else if got := (Author{draft.Source, draft.Fallback}); err != nil || got != tt.want || mock.calls > 0 != (tt.want.Source == SourceMock) {
			t.Errorf("%s: read by %+v, %v after %d calls to the mock, want %+v", tt.name, got, err, mock.calls, tt.want)
		}
		if claude.calls != len(tt.steps) {
			t.Errorf("%s: %d calls to Claude, want %d", tt.name, claude.calls, len(tt.steps))
		}
	}
}

// Claude may have understood this brief, so the marketer must know who read it.
func TestNoAudienceSaysWhyTheMockReadIt(t *testing.T) {
	mock := &steps{list: []step{{answer: answer(``, ``, ``)}}}
	_, err := NewDrafter(&steps{list: []step{{err: busyErr}}}, SourceClaude, &fakeStore{}).WithFallback(mock).Create(t.Context(), brief)
	if none, ok := errors.AsType[*NoAudienceError](err); !ok || none.Fallback != FallbackBusy {
		t.Errorf("err = %#v", err)
	}
}

func TestEveryBriefTriesTheFirstAIAgainAndCountsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		claude, mock := &steps{}, &steps{}
		for range 10 {
			claude.list = append(claude.list, step{err: busyErr})
			mock.list = append(mock.list, step{answer: goodAnswer})
		}
		claude.list[9] = step{answer: goodAnswer} // It works again.
		d := NewDrafter(claude, SourceClaude, &fakeStore{}).WithFallback(mock)
		for i := range 10 {
			draft, err := d.Create(t.Context(), brief)
			if err != nil || (draft.Source == SourceClaude) != (i == 9) {
				t.Fatalf("brief %d: read by %q, %v", i+1, draft.Source, err)
			}
		}
		_, err := d.Create(t.Context(), brief)
		retryAfter(t, err)
	})
}

func TestAHangingFirstAILeavesTimeForTheMock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()
		mock := &steps{list: []step{{answer: goodAnswer}}}
		draft, err := NewDrafter(&steps{}, SourceClaude, &fakeStore{}).WithFallback(mock).Create(t.Context(), brief)
		if took := time.Since(begin); err != nil || draft.Fallback != FallbackTooSlow || took != 20*time.Second {
			t.Errorf("reading: %q after %s, %v, want too_slow after 20s", draft.Fallback, took, err)
		}

		begin = time.Now()
		mock = &steps{list: []step{{answer: mockTexts}}}
		draft, err = NewWriter(&steps{}, SourceClaude, newFakeTexts()).WithFallback(mock).Write(t.Context(), 7, both, &screen{})
		if took := time.Since(begin); err != nil || draft.TextsBy != byMock(FallbackTooSlow) || draft.Texts != mocked || took != 45*time.Second {
			t.Errorf("writing: %+v by %+v after %s, %v, want the mock's after 45s", draft.Texts, draft.TextsBy, took, err)
		}

		// Both together still end in time.
		begin = time.Now()
		_, err = NewDrafter(&steps{}, SourceClaude, &fakeStore{}).WithFallback(&steps{}).Create(t.Context(), brief)
		if took := time.Since(begin); !errors.Is(err, ErrAIFailed) || took != 30*time.Second {
			t.Errorf("both hang: %v after %s, want ErrAIFailed after 30s", err, took)
		}
	})
}

func TestTheMockWritesTheTextsWhenACallFails(t *testing.T) {
	const broken = `{"sms": "Merhaba"}`
	claude := Author{Source: SourceClaude}
	for _, tt := range []struct {
		name   string
		steps  []step
		want   content.Texts
		by     Author
		err    error // Then nothing takes over and nothing is saved.
		starts int
	}{
		{"it works", []step{{answer: goodTexts}}, written, claude, nil, 1},
		{"unfinished, then good", []step{{goodTexts[:60], ErrUnfinished}, {answer: goodTexts}}, written, claude, nil, 2},
		// A complete answer can also be one that must be thrown away.
		{"complete but unfinished, then good", []step{{badLink, ErrUnfinished}, {answer: goodTexts}}, written, claude, nil, 2},
		{"new link, then the call fails", []step{{answer: badLink}, {err: busyErr}}, linked, claude, nil, 2},
		{"new link, then unfinished", []step{{answer: badLink}, {goodTexts, ErrUnfinished}}, linked, claude, nil, 2},

		{"fails at once", []step{{err: busyErr}}, mocked, byMock(FallbackBusy), nil, 2},
		{"fails in the middle of a text", []step{{goodTexts[:80], busyErr}}, mocked, byMock(FallbackBusy), nil, 2},
		{"broken, then the call fails", []step{{answer: broken}, {err: busyErr}}, mocked, byMock(FallbackBusy), nil, 3},

		{"refused", []step{{err: ErrRefused}}, content.Texts{}, Author{}, ErrRefused, 1},
		{"refused in the middle of a text", []step{{goodTexts[:80], ErrRefused}}, content.Texts{}, Author{}, ErrRefused, 1},
		{"new link, then refused", []step{{answer: badLink}, {err: ErrRefused}}, content.Texts{}, Author{}, ErrRefused, 2},
		{"broken twice", []step{{answer: broken}, {answer: broken}}, content.Texts{}, Author{}, ErrInvalidOutput, 2},
		{"unfinished twice", []step{{goodTexts, ErrUnfinished}, {goodTexts, ErrUnfinished}}, content.Texts{}, Author{}, ErrInvalidOutput, 2},
	} {
		first, mock, store, page := &steps{list: tt.steps}, &steps{list: []step{{answer: mockTexts}}}, newFakeTexts(), &screen{}
		draft, err := NewWriter(first, SourceClaude, store).WithFallback(mock).Write(t.Context(), 7, both, page)
		if tt.err != nil {
			if !errors.Is(err, ErrWriteFailed) || !errors.Is(err, tt.err) || mock.calls > 0 || len(store.saved) > 0 {
				t.Errorf("%s: err = %v, %d calls to the mock and saved %+v, want %v and nothing", tt.name, err, mock.calls, store.saved, tt.err)
			}
		} else if err != nil || !slices.Equal(store.saved, []content.Texts{tt.want}) || draft.TextsBy != tt.by {
			t.Errorf("%s: saved %+v by %+v, %v\nwant %+v by %+v", tt.name, store.saved, draft.TextsBy, err, tt.want, tt.by)
		}
		if page.starts != tt.starts || first.calls != len(tt.steps) {
			t.Errorf("%s: %d starts and %d calls to Claude, want %d and %d", tt.name, page.starts, first.calls, tt.starts, len(tt.steps))
		}
		// Nothing of the first AI may stay on the page next to the mock's text.
		if tt.by.Source == SourceMock && page.texts[content.FieldSMS] != mocked.SMS {
			t.Errorf("%s: the page shows %q", tt.name, page.texts)
		}
	}
}

func TestTheMockDoesNotTakeOverForNobody(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	leaves := aiFunc(func(ctx context.Context) ([]byte, error) {
		cancel()
		return nil, busyErr
	})
	mock, store := &steps{list: []step{{answer: goodAnswer}}}, &fakeStore{}
	if _, err := NewDrafter(leaves, SourceClaude, store).WithFallback(mock).Create(ctx, brief); err == nil || mock.calls > 0 || len(store.saved) > 0 {
		t.Errorf("reading: err = %v after %d calls to the mock", err, mock.calls)
	}

	page := &screen{fail: func(int) error { return errors.New("broken pipe") }}
	mock, texts := &steps{list: []step{{answer: mockTexts}}}, newFakeTexts()
	_, err := NewWriter(&steps{list: []step{{answer: goodTexts}}}, SourceClaude, texts).WithFallback(mock).Write(t.Context(), 7, both, page)
	if err == nil || errors.Is(err, ErrWriteFailed) || mock.calls > 0 || len(texts.saved) > 0 {
		t.Errorf("writing: err = %v after %d calls to the mock", err, mock.calls)
	}
}

func TestEveryFallbackReasonIsExplained(t *testing.T) {
	seen := map[string]bool{"": true}
	for _, reason := range []FallbackReason{FallbackKeyRejected, FallbackNoCredit, FallbackBusy, FallbackUnreachable, FallbackTooSlow, FallbackFailed} {
		if message := reason.Explain(); seen[message] {
			t.Errorf("%q has no message of its own: %q", reason, message)
		} else {
			seen[message] = true
		}
	}
	if got := FallbackReason("").Explain(); got != "" {
		t.Errorf("no fallback is explained as %q", got)
	}
}
