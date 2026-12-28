package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
)

// sendTimeout ends the stream of a browser that stopped reading. Otherwise it
// would keep one of the few places at the AI.
const sendTimeout = 10 * time.Second

// eventStream sends server-sent events. The response starts with the first one,
// so an earlier error can still get its own status code.
type eventStream struct {
	w       http.ResponseWriter
	started bool
}

type textEvent struct {
	Field content.Field `json:"field"`
	Text  string        `json:"text"`
}

// Start tells the page to clear the texts, because an attempt begins.
func (s *eventStream) Start() error { return s.send("start", struct{}{}) }

func (s *eventStream) Text(piece content.Piece) error { return s.send("text", textEvent(piece)) }

func (s *eventStream) send(name string, data any) error {
	body, err := json.Marshal(data) // Never has a line break, which would end the event.
	if err != nil {
		return fmt.Errorf("write event: %w", err)
	}
	if !s.started {
		s.started = true
		s.w.Header().Set("Content-Type", "text/event-stream")
		s.w.Header().Set("Cache-Control", "no-store")
	}
	control := http.NewResponseController(s.w)
	if err := control.SetWriteDeadline(time.Now().Add(sendTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("write event: %w", err)
	}
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, body); err != nil {
		return fmt.Errorf("write event: %w", err)
	}
	if err := control.Flush(); err != nil {
		return fmt.Errorf("write event: %w", err)
	}
	return nil
}

func handleWriteTexts(writer TextWriter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		var input struct {
			Channels []campaign.Channel `json:"channels"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if input.Channels == nil {
			writeError(w, http.StatusBadRequest, "the request is not valid")
			return
		}
		stream := &eventStream{w: w}
		draft, err := writer.Write(r.Context(), id, input.Channels, stream)
		switch {
		case err == nil:
			err = stream.send("done", newCampaignResponse(draft))
		case !stream.started:
			writeCampaignError(w, r, err)
			return
		case r.Context().Err() == nil:
			_, message := explainCampaignError(r, err)
			err = stream.send("error", map[string]string{"error": message})
		}
		if err != nil {
			return // The browser is gone. What was saved is there when it comes back.
		}
		// The connection is used again, and the next request can take longer.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}
}
