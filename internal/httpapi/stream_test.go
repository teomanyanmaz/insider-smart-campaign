package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/llm"
	"insider-campaign/internal/store"
	"insider-campaign/internal/testdb"
)

type writerFunc func(ctx context.Context, progress campaign.Progress) (campaign.Draft, error)

func (f writerFunc) Write(ctx context.Context, _ int64, _ []campaign.Channel, progress campaign.Progress) (campaign.Draft, error) {
	return f(ctx, progress)
}

func post(writer TextWriter) *httptest.ResponseRecorder {
	return sendTo(Campaigns{Writer: writer}, "POST", "/api/campaigns/7/content", `{"channels": ["sms", "email"]}`)
}

func show(t *testing.T, progress campaign.Progress, steps ...any) {
	t.Helper()
	for _, step := range steps {
		err := error(nil)
		if piece, ok := step.(content.Piece); ok {
			err = progress.Text(piece)
		} else {
			err = progress.Start()
		}
		if err != nil {
			t.Error(err)
		}
	}
}

const restart = "restart"

func TestTextsAreStreamedAsEvents(t *testing.T) {
	rec := post(writerFunc(func(_ context.Context, progress campaign.Progress) (campaign.Draft, error) {
		show(t, progress, restart, content.Piece{Field: content.FieldSMS, Text: "a\n\nevent: done\ndata: {}\n\n"},
			restart, content.Piece{Field: content.FieldBody, Text: "ş<b>🛒"})
		return campaign.Draft{ID: 7, NewDraft: campaign.NewDraft{Channels: []campaign.Channel{campaign.ChannelSMS}}}, nil
	}))
	stream, done, ok := strings.Cut(rec.Body.String(), "event: done\ndata: ")
	// A text that looks like an event must stay a text.
	want := "event: start\ndata: {}\n\n" +
		"event: text\ndata: {\"field\":\"sms\",\"text\":\"a\\n\\nevent: done\\ndata: {}\\n\\n\"}\n\n" +
		"event: start\ndata: {}\n\n" +
		"event: text\ndata: {\"field\":\"body\",\"text\":\"ş\\u003cb\\u003e🛒\"}\n\n"
	if !ok || stream != want {
		t.Errorf("got %s\nwant %s", rec.Body, want)
	}
	var saved campaignResponse
	if err := json.Unmarshal([]byte(done), &saved); err != nil || saved.ID != 7 || len(saved.Problems) != 1 || !strings.HasSuffix(done, "}\n\n") {
		t.Errorf("done with %s, %v", done, err)
	}
	if got := rec.Header(); rec.Code != 200 || got.Get("Content-Type") != "text/event-stream" || got.Get("Cache-Control") != "no-store" {
		t.Errorf("status %d with headers %v", rec.Code, got)
	}
}

func TestAnErrorAfterTheStartIsAnEvent(t *testing.T) {
	secret := errors.New("secret-host refused")
	for err, want := range map[error]string{
		fmt.Errorf("%w: %w", campaign.ErrWriteFailed, secret):                   "the AI could not write the texts, try again",
		fmt.Errorf("%w: %w", campaign.ErrWriteFailed, context.DeadlineExceeded): "the AI could not write the texts, try again",
		secret:                   "something went wrong, try again",
		context.DeadlineExceeded: "the database took too long, try again",
		campaign.ErrNotFound:     "campaign or item not found",
	} {
		rec := post(writerFunc(func(_ context.Context, progress campaign.Progress) (campaign.Draft, error) {
			show(t, progress, restart)
			return campaign.Draft{}, err
		}))
		if want := "event: start\ndata: {}\n\nevent: error\ndata: {\"error\":\"" + want + "\"}\n\n"; rec.Body.String() != want {
			t.Errorf("%v: got %s\nwant %s", err, rec.Body, want)
		}
	}
}

func TestARefusalToWriteIsExplained(t *testing.T) {
	rec := post(writerFunc(func(_ context.Context, progress campaign.Progress) (campaign.Draft, error) {
		show(t, progress, restart)
		return campaign.Draft{}, fmt.Errorf("%w: %w", campaign.ErrWriteFailed, campaign.ErrRefused)
	}))
	want := "event: start\ndata: {}\n\nevent: error\n" +
		`data: {"error":"the AI refused to write about this brief, write the texts yourself or edit the brief","code":"refused"}` + "\n\n"
	if rec.Body.String() != want {
		t.Errorf("got %s\nwant %s", rec.Body, want)
	}
}

func TestAnApprovalDuringTheWritingHasACode(t *testing.T) {
	rec := post(writerFunc(func(_ context.Context, progress campaign.Progress) (campaign.Draft, error) {
		show(t, progress, restart)
		return campaign.Draft{}, fmt.Errorf("change campaign 7: %w", campaign.ErrApproved)
	}))
	want := "event: start\ndata: {}\n\nevent: error\n" +
		`data: {"error":"this campaign is already approved","code":"approved"}` + "\n\n"
	if rec.Body.String() != want {
		t.Errorf("got %s\nwant %s", rec.Body, want)
	}
}

func TestWrongMethodOnTheContent(t *testing.T) {
	rec := sendTo(Campaigns{}, "DELETE", "/api/campaigns/7/content", "")
	if rec.Code != 405 || rec.Header().Get("Allow") != "POST, PUT" {
		t.Errorf("got %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

// Each AI call costs money, so another website must not be able to start one.
func TestAnotherWebsiteCantStartWriting(t *testing.T) {
	fake := &fakeCampaigns{}
	req := httptest.NewRequest("POST", "/api/campaigns/7/content", strings.NewReader(`{"channels": ["sms"]}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	New(fakeDB{}, nil, Campaigns{Drafter: fake, Writer: fake, Store: fake}, fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != 403 || len(fake.calls) > 0 {
		t.Errorf("got %d after %q", rec.Code, fake.calls)
	}
}

// deadlineRecorder remembers the write deadlines, which a real connection has.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (r *deadlineRecorder) SetWriteDeadline(at time.Time) error {
	r.deadlines = append(r.deadlines, at)
	return nil
}

func TestABrowserThatStopsReadingIsLetGo(t *testing.T) {
	rec, begin := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}, time.Now()
	writer := writerFunc(func(_ context.Context, progress campaign.Progress) (campaign.Draft, error) {
		show(t, progress, restart, content.Piece{Field: content.FieldSMS, Text: "a"})
		return campaign.Draft{}, nil
	})
	New(fakeDB{}, nil, Campaigns{Writer: writer}, fstest.MapFS{}).ServeHTTP(rec,
		httptest.NewRequest("POST", "/api/campaigns/7/content", strings.NewReader(`{"channels": ["sms"]}`)))
	if len(rec.deadlines) != 4 {
		t.Fatalf("got %d deadlines, want one for each of 3 events and a reset", len(rec.deadlines))
	}
	for _, at := range rec.deadlines[:3] {
		if wait := at.Sub(begin); wait < sendTimeout || wait > sendTimeout+5*time.Second {
			t.Errorf("a write may take %s", wait)
		}
	}
	// The next request on this connection must not inherit it.
	if !rec.deadlines[3].IsZero() {
		t.Errorf("the last deadline is %s", rec.deadlines[3])
	}
}

type event struct{ name, data string }

// readEvent waits for the next event, or returns false at the end.
func readEvent(t *testing.T, lines *bufio.Scanner) (event, bool) {
	t.Helper()
	var e event
	for lines.Scan() {
		switch line := lines.Text(); {
		case line == "":
			return e, true
		case strings.HasPrefix(line, "event: "):
			e.name = line[len("event: "):]
		case strings.HasPrefix(line, "data: "):
			e.data = line[len("data: "):]
		default:
			t.Errorf("unexpected line %q", line)
		}
	}
	return e, false
}

func startWriting(t *testing.T, ctx context.Context, writer TextWriter, cs CampaignStore, id int64) (*http.Response, *bufio.Scanner, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(New(fakeDB{}, nil, Campaigns{Writer: writer, Store: cs}, fstest.MapFS{}))
	t.Cleanup(server.Close)
	req, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("%s/api/campaigns/%d/content", server.URL, id),
		strings.NewReader(`{"channels": ["sms", "email"]}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp, bufio.NewScanner(resp.Body), server
}

func TestEveryPieceArrivesAtOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second) // Instead of hanging when nothing arrives.
	defer cancel()
	next := make(chan struct{})
	wait := func() {
		select {
		case <-next:
		case <-ctx.Done():
		}
	}
	_, lines, _ := startWriting(t, ctx, writerFunc(func(_ context.Context, progress campaign.Progress) (campaign.Draft, error) {
		show(t, progress, restart)
		wait()
		show(t, progress, content.Piece{Field: content.FieldSMS, Text: "a"})
		wait()
		return campaign.Draft{}, nil
	}), nil, 7)
	for _, want := range []string{"start", "text", "done"} {
		// The writer goes on only after the browser got the event before.
		if got, ok := readEvent(t, lines); !ok || got.name != want {
			t.Fatalf("got %+v, want %s: %v", got, want, lines.Err())
		}
		if want != "done" {
			next <- struct{}{}
		}
	}
}

// An AI that is still thinking sends nothing, so no failed write can stop it.
func TestClosingThePageStopsASilentAI(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped, giveUp := make(chan struct{}), make(chan struct{})
	_, lines, _ := startWriting(t, ctx, writerFunc(func(ctx context.Context, progress campaign.Progress) (campaign.Draft, error) {
		show(t, progress, restart)
		select {
		case <-ctx.Done():
			close(stopped)
		case <-giveUp: // Otherwise closing the test server would hang.
		}
		return campaign.Draft{}, ctx.Err()
	}), nil, 7)
	defer close(giveUp)
	if got, ok := readEvent(t, lines); !ok || got.name != "start" {
		t.Fatalf("got %+v, %v", got, lines.Err())
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the AI goes on")
	}
}

// endlessAI writes until it is told to stop.
type endlessAI struct{ stopped chan struct{} }

func (a endlessAI) WriteTexts(ctx context.Context, _ campaign.TextRequest, send func([]byte) error) error {
	defer close(a.stopped)
	if err := send([]byte(`{"sms": "`)); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
			if err := send([]byte("a")); err != nil {
				return err
			}
		}
	}
}

func TestClosingThePageStopsTheWriting(t *testing.T) {
	db := store.New(testdb.Pool(t))
	draft := createDraft(t, db, "Tüm müşterilere mesaj gönder")
	ai := endlessAI{make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, lines, server := startWriting(t, ctx, campaign.NewWriter(ai, campaign.SourceMock, db), db, draft.ID)
	for range 3 {
		if _, ok := readEvent(t, lines); !ok {
			t.Fatal(lines.Err())
		}
	}
	cancel()
	select {
	case <-ai.stopped:
	case <-time.After(10 * time.Second): // Far below the AI's own time limit.
		t.Fatal("the AI goes on")
	}
	server.Close() // Waits for the handler.
	if got, err := db.ReadDraft(t.Context(), draft.ID); err != nil || got.Texts != (content.Texts{}) || got.Version != 1 {
		t.Errorf("saved %+v at version %d, %v", got.Texts, got.Version, err)
	}
}

func createDraft(t *testing.T, db *store.Store, brief string) campaign.Draft {
	t.Helper()
	draft, err := campaign.NewDrafter(llm.Mock{}, campaign.SourceMock, db).Create(t.Context(), brief)
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

// The finish line of this step, without the page: the example brief gives both
// texts bit by bit, and they are there when the campaign is opened again.
func TestExampleBriefToTexts(t *testing.T) {
	db := store.New(testdb.Pool(t))
	draft := createDraft(t, db, "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.")
	writer := campaign.NewWriter(llm.Mock{Delay: time.Millisecond}, campaign.SourceMock, db)
	resp, lines, server := startWriting(t, t.Context(), writer, db, draft.ID)

	shown, pieces, names := map[content.Field]string{}, 0, []string{}
	var saved campaignResponse
	for {
		e, ok := readEvent(t, lines)
		if !ok {
			break
		}
		if !slices.Contains(names, e.name) {
			names = append(names, e.name)
		}
		switch e.name {
		case "text":
			var piece textEvent
			if err := json.Unmarshal([]byte(e.data), &piece); err != nil {
				t.Fatal(err)
			}
			pieces++
			shown[piece.Field] += piece.Text
		case "done":
			if err := json.Unmarshal([]byte(e.data), &saved); err != nil {
				t.Fatal(err)
			}
		}
	}
	if resp.StatusCode != 200 || !slices.Equal(names, []string{"start", "text", "done"}) || pieces < 10 {
		t.Errorf("status %d, events %q, %d pieces", resp.StatusCode, names, pieces)
	}
	got := textsResponse{shown[content.FieldSMS], emailResponse{shown[content.FieldSubject], shown[content.FieldBody]}, shown[content.FieldFallback]}
	if got != saved.Texts || !strings.Contains(got.SMS, "%30") || !strings.Contains(got.Email.Body, "%30") || len(saved.Problems) > 0 || saved.Version != 2 {
		t.Errorf("showed %+v\nsaved %+v", got, saved)
	}
	if opened, err := db.ReadDraft(t.Context(), draft.ID); err != nil || newCampaignResponse(opened).Texts != saved.Texts {
		t.Errorf("stored %+v, %v", opened.Texts, err)
	}

	again, err := http.Post(fmt.Sprintf("%s/api/campaigns/%d/content", server.URL, draft.ID), "application/json", strings.NewReader(`{"channels": ["email"]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Body.Close()
	if body, _ := io.ReadAll(again.Body); again.StatusCode != 409 || !strings.Contains(string(body), "already written") {
		t.Errorf("writing again: got %d %s", again.StatusCode, body)
	}
}
