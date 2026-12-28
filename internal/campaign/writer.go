package campaign

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"insider-campaign/internal/content"
	"insider-campaign/internal/segment"
)

// writeTimeout covers both attempts, like readTimeout. Texts take longer.
const writeTimeout = 60 * time.Second

var (
	// ErrWriteFailed means the AI wrote nothing that can be used.
	ErrWriteFailed = errors.New("the AI could not write the texts")
	// ErrWritten means that a text already exists. The AI never replaces one.
	ErrWritten = errors.New("this text is already written")
	// ErrWriting means that the AI is still busy with this campaign.
	ErrWriting = errors.New("the texts of this campaign are being written")
)

var errAnswerTooLarge = errors.New("the answer is too large")

// TextRequest is what the AI needs to know to write the texts. It has nothing
// from the first AI call except the checked rule.
type TextRequest struct {
	Brief  string
	Rule   segment.Rule
	AsOf   time.Time
	Wanted content.Wanted
	// Problems of the previous answer when the AI is asked again.
	Problems []string
}

// TextAI writes texts in the JSON that content.Parse reads. It is untrusted.
type TextAI interface {
	// WriteTexts hands over the answer in pieces, while it is being written. It
	// must stop when send returns an error. An answer that ended too early is
	// not an error, because it fails the checks and is asked for again.
	WriteTexts(ctx context.Context, request TextRequest, send func(piece []byte) error) error
}

// TextStore reads campaigns and saves the AI's texts.
type TextStore interface {
	ReadDraft(ctx context.Context, id int64) (Draft, error)
	// FillTexts only writes texts that are still empty.
	FillTexts(ctx context.Context, id int64, texts content.Texts) (Draft, error)
}

// Progress shows the texts while they are written.
type Progress interface {
	// Start is called before every attempt. What was shown before is no longer valid.
	Start() error
	Text(piece content.Piece) error
}

// Writer lets the AI write the texts of campaigns. Its limits only work if the
// whole app shares one Writer.
type Writer struct {
	ai    TextAI
	store TextStore
	limit callLimit

	mu      sync.Mutex
	writing map[int64]bool
}

// NewWriter returns a Writer that writes with ai.
func NewWriter(ai TextAI, store TextStore) *Writer {
	return &Writer{ai: ai, store: store, writing: map[int64]bool{}}
}

// Write asks the AI for the texts of these channels, shows them while they
// arrive and saves the checked result. Before the first call to progress it
// can return ErrInvalidChannels, ErrNotFound, ErrApproved, ErrWriting,
// ErrWritten or a *LimitError. Later it can return ErrWriteFailed, or
// ErrApproved when the campaign was approved while the AI was writing.
func (w *Writer) Write(ctx context.Context, id int64, channels []Channel, progress Progress) (Draft, error) {
	channels, err := OrderChannels(channels)
	if err != nil {
		return Draft{}, err
	}
	// Taken before the campaign is read. Otherwise another request could finish
	// in between, and its texts would be written a second time.
	if !w.take(id) {
		return Draft{}, ErrWriting
	}
	defer w.release(id)

	draft, err := w.store.ReadDraft(ctx, id)
	if err != nil {
		return Draft{}, err
	}
	if draft.Status == StatusApproved {
		return Draft{}, ErrApproved // The store would refuse the texts, but only after the AI was paid.
	}
	wanted := content.Wanted{SMS: slices.Contains(channels, ChannelSMS), Email: slices.Contains(channels, ChannelEmail)}
	if wanted.SMS && draft.Texts.HasSMS() || wanted.Email && draft.Texts.HasEmail() {
		return Draft{}, ErrWritten
	}
	finish, err := w.limit.start()
	if err != nil {
		return Draft{}, err
	}
	defer finish()

	texts, err := w.ask(ctx, TextRequest{Brief: draft.Brief, Rule: draft.Rule, AsOf: draft.AsOf, Wanted: wanted}, progress)
	if err != nil {
		return Draft{}, err
	}
	return w.store.FillTexts(ctx, id, texts)
}

func (w *Writer) take(id int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.writing[id] {
		return false
	}
	w.writing[id] = true
	return true
}

func (w *Writer) release(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.writing, id)
}

// ask gives the AI one more try when there is a problem. If the marketer can fix
// what is still wrong, the texts are returned with their problems, because
// losing them would be worse.
func (w *Writer) ask(ctx context.Context, request TextRequest, progress Progress) (content.Texts, error) {
	aiCtx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()

	var usable content.Texts
	var failure error
	for range maxAttempts {
		answer, shown, err := w.receive(aiCtx, request, progress)
		if !shown || ctx.Err() != nil {
			return content.Texts{}, fmt.Errorf("show the texts: %w", errors.Join(err, ctx.Err()))
		}
		if err != nil {
			failure = err
			break // The client decides which failed calls are worth repeating.
		}
		texts, problems := content.Parse(answer, request.Wanted, request.Brief)
		if texts != (content.Texts{}) {
			usable = texts
		}
		if len(problems) == 0 {
			return texts, nil
		}
		request.Problems = nil
		for _, problem := range problems {
			request.Problems = append(request.Problems, shorten(problem))
		}
		failure = fmt.Errorf("%w: %s", ErrInvalidOutput, strings.Join(request.Problems, "; "))
	}
	if usable != (content.Texts{}) {
		return usable, nil
	}
	return content.Texts{}, fmt.Errorf("%w: %w", ErrWriteFailed, failure)
}

// receive collects one answer while showing it. shown is false when nobody is
// watching any more.
func (w *Writer) receive(ctx context.Context, request TextRequest, progress Progress) (answer []byte, shown bool, err error) {
	if err := progress.Start(); err != nil {
		return nil, false, err
	}
	var reader content.StreamReader
	var stop error // Kept, because the AI could forget to return it.
	shown = true
	err = w.ai.WriteTexts(ctx, request, func(piece []byte) error {
		if stop != nil {
			return stop
		}
		answer = append(answer, piece...)
		if len(answer) > content.MaxOutputBytes {
			stop = errAnswerTooLarge
			return stop
		}
		for _, text := range reader.Read(piece) {
			if stop = progress.Text(text); stop != nil {
				shown = false
				return stop
			}
		}
		return ctx.Err()
	})
	switch {
	case !shown:
		return nil, false, stop
	case errors.Is(stop, errAnswerTooLarge):
		// Not a failed call: Parse refuses the answer and the AI gets another try.
		return answer, true, nil
	case err != nil:
		return nil, true, fmt.Errorf("ask the AI for the texts: %w", err)
	}
	return answer, true, nil
}
