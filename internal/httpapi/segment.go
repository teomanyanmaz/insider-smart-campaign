package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"insider-campaign/internal/segment"
	"insider-campaign/internal/store"
)

// AudienceCounter counts who a rule reaches. Tests replace the database with it.
type AudienceCounter interface {
	PreviewAudience(ctx context.Context, rule segment.Rule) (store.Audience, error)
}

type segmentFields struct {
	Fields        []segment.Field  `json:"fields"`
	Cities        []string         `json:"cities"`
	Periods       []segment.Period `json:"periods"`
	MaxConditions int              `json:"max_conditions"`
}

type audiencePreview struct {
	Description  []string   `json:"description"`
	AsOf         time.Time  `json:"as_of"`
	TotalUsers   int        `json:"total_users"`
	MatchedUsers int        `json:"matched_users"`
	Recipients   recipients `json:"recipients"`
}

type recipients struct {
	SMS   int `json:"sms"`
	Email int `json:"email"`
}

type invalidRule struct {
	Error    string            `json:"error"`
	Problems []segment.Problem `json:"problems"`
}

// bodyTimeout is a variable so that a test does not have to wait for it.
var bodyTimeout = 5 * time.Second

// readBody limits the size and the time, so a client that stops halfway can't
// keep the request open. The limit is not set on the whole server, because
// live updates will need long requests.
func readBody(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, error) {
	control := http.NewResponseController(w)
	// Only test recorders don't support deadlines, and they never stall.
	_ = control.SetReadDeadline(time.Now().Add(bodyTimeout))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
	if err != nil {
		// The deadline stays, because the server still tries to read the rest.
		return nil, err
	}
	_ = control.SetReadDeadline(time.Time{})
	return body, nil
}

func handleSegmentFields(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, segmentFields{segment.Fields, segment.Cities, segment.Periods, segment.MaxConditions})
}

// readRule reads a request that is only a rule. It answers the request itself
// when it returns false.
func readRule(w http.ResponseWriter, r *http.Request) (segment.Rule, bool) {
	body, err := readBody(w, r, segment.MaxRuleBytes)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeError(w, http.StatusRequestEntityTooLarge, "the rule is too large")
			return segment.Rule{}, false
		}
		writeError(w, http.StatusBadRequest, "could not read the request")
		return segment.Rule{}, false
	}
	return parseRule(w, body)
}

// parseRule answers the request itself when it returns false. It is only for
// rules from the browser: a stored rule that is no longer valid is an error of
// ours, and must not look like the marketer's mistake.
func parseRule(w http.ResponseWriter, data []byte) (segment.Rule, bool) {
	rule, err := segment.Parse(data)
	if invalid, ok := errors.AsType[*segment.InvalidError](err); ok {
		writeJSON(w, http.StatusUnprocessableEntity, invalidRule{"the rule is not valid", invalid.Problems})
		return segment.Rule{}, false
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "the request is not a segment rule")
		return segment.Rule{}, false
	}
	return rule, true
}

func newAudiencePreview(rule segment.Rule, audience store.Audience) audiencePreview {
	return audiencePreview{
		Description:  rule.Describe(audience.AsOf),
		AsOf:         audience.AsOf,
		TotalUsers:   audience.TotalUsers,
		MatchedUsers: audience.MatchedUsers,
		Recipients:   recipients{SMS: audience.SMS, Email: audience.Email},
	}
}

func handleSegmentPreview(audiences AudienceCounter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rule, ok := readRule(w, r)
		if !ok {
			return
		}
		audience, err := audiences.PreviewAudience(r.Context(), rule)
		if r.Context().Err() != nil {
			return // The browser gave up, so nobody reads the answer.
		}
		if err != nil {
			slog.Error("preview audience", "error", err)
			if errors.Is(err, store.ErrTooSlow) || errors.Is(err, context.DeadlineExceeded) {
				writeError(w, http.StatusServiceUnavailable, "counting took too long, try again")
				return
			}
			writeError(w, http.StatusInternalServerError, "could not count the audience")
			return
		}
		writeJSON(w, http.StatusOK, newAudiencePreview(rule, audience))
	}
}
