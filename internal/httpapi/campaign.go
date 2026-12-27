package httpapi

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/store"
)

// maxCampaignBody leaves room for a brief that is too long, so that the
// marketer reads "too long" and not a technical error.
const maxCampaignBody = 64 << 10

// Drafter turns a brief into a saved draft. Tests replace it.
type Drafter interface {
	Create(ctx context.Context, brief string) (campaign.Draft, error)
}

// CampaignStore reads and changes saved campaigns. Tests replace it.
type CampaignStore interface {
	OpenCampaign(ctx context.Context, id int64) (campaign.Draft, store.Audience, error)
	SetIgnored(ctx context.Context, id int64, index int32, ignored bool) (campaign.Draft, error)
}

// Campaigns is what the campaign routes need.
type Campaigns struct {
	Drafter Drafter
	Store   CampaignStore
}

type campaignResponse struct {
	ID                int64              `json:"id"`
	Brief             string             `json:"brief"`
	AsOf              time.Time          `json:"as_of"`
	Description       []string           `json:"description"`
	Channels          []campaign.Channel `json:"channels"`
	ChannelsFromBrief bool               `json:"channels_from_brief"`
	Unsupported       []itemResponse     `json:"unsupported"`
	AISource          campaign.Source    `json:"ai_source"`
	Status            campaign.Status    `json:"status"`
	Version           int                `json:"version"`
	CreatedAt         time.Time          `json:"created_at"`
}

type unsupportedResponse struct {
	Text        string          `json:"text"`
	Reason      campaign.Reason `json:"reason"`
	Explanation string          `json:"explanation"`
}

type itemResponse struct {
	unsupportedResponse
	Ignored bool `json:"ignored"`
}

type openedCampaign struct {
	campaignResponse
	Audience campaignAudience `json:"audience"`
}

type campaignAudience struct {
	TotalUsers   int        `json:"total_users"`
	MatchedUsers int        `json:"matched_users"`
	Recipients   recipients `json:"recipients"`
}

type noAudience struct {
	Error       string                `json:"error"`
	Unsupported []unsupportedResponse `json:"unsupported"`
}

func describeUnsupported(u campaign.Unsupported) unsupportedResponse {
	return unsupportedResponse{u.Text, u.Reason, u.Reason.Explain()}
}

func newCampaignResponse(d campaign.Draft) campaignResponse {
	items := make([]itemResponse, len(d.Unsupported))
	for i, item := range d.Unsupported {
		items[i] = itemResponse{describeUnsupported(item.Unsupported), item.Ignored}
	}
	return campaignResponse{
		ID:                d.ID,
		Brief:             d.Brief,
		AsOf:              d.AsOf,
		Description:       d.Rule.Describe(d.AsOf),
		Channels:          d.Channels,
		ChannelsFromBrief: d.ChannelsFromBrief,
		Unsupported:       items,
		AISource:          d.Source,
		Status:            d.Status,
		Version:           d.Version,
		CreatedAt:         d.CreatedAt,
	}
}

func handleCreateCampaign(drafter Drafter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Brief string `json:"brief"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		draft, err := drafter.Create(r.Context(), input.Brief)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, newCampaignResponse(draft))
	}
}

func handleOpenCampaign(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		draft, audience, err := campaigns.OpenCampaign(r.Context(), id)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, openedCampaign{newCampaignResponse(draft), campaignAudience{
			TotalUsers:   audience.TotalUsers,
			MatchedUsers: audience.MatchedUsers,
			Recipients:   recipients{SMS: audience.SMS, Email: audience.Email},
		}})
	}
}

func handleSetIgnored(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, idErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
		index, indexErr := strconv.ParseInt(r.PathValue("index"), 10, 32)
		if idErr != nil || indexErr != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		var input struct {
			// A missing value must not count as a choice.
			Ignored *bool `json:"ignored"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if input.Ignored == nil {
			writeError(w, http.StatusBadRequest, "the request is not valid")
			return
		}
		draft, err := campaigns.SetIgnored(r.Context(), id, int32(index), *input.Ignored)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newCampaignResponse(draft))
	}
}

// readJSON answers the request itself when it returns false.
func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	body, err := readBody(w, r, maxCampaignBody)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeError(w, http.StatusRequestEntityTooLarge, "the request is too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "could not read the request")
		return false
	}
	if err := jsonv2.Unmarshal(body, into, jsonv2.RejectUnknownMembers(true)); err != nil {
		writeError(w, http.StatusBadRequest, "the request is not valid")
		return false
	}
	return true
}

func writeCampaignError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return // The browser gave up, so nobody reads the answer.
	}
	if none, ok := errors.AsType[*campaign.NoAudienceError](err); ok {
		unsupported := make([]unsupportedResponse, len(none.Unsupported))
		for i, u := range none.Unsupported {
			unsupported[i] = describeUnsupported(u)
		}
		writeJSON(w, http.StatusUnprocessableEntity, noAudience{none.Error(), unsupported})
		return
	}
	if limited, ok := errors.AsType[*campaign.LimitError](err); ok {
		// Rounded up, because retrying a moment too early fails again.
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limited.RetryAfter.Seconds()))))
		writeError(w, http.StatusTooManyRequests, "too many briefs right now, try again shortly")
		return
	}
	switch {
	case errors.Is(err, campaign.ErrEmptyBrief), errors.Is(err, campaign.ErrBriefTooLong):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	case errors.Is(err, campaign.ErrNotFound):
		writeError(w, http.StatusNotFound, campaign.ErrNotFound.Error())
		return
	}

	slog.Error("campaign request", "method", r.Method, "path", r.URL.Path, "error", err)
	switch {
	// Checked before the timeouts, because the AI can also run out of time.
	case errors.Is(err, campaign.ErrAIFailed):
		writeError(w, http.StatusBadGateway, "the AI could not read the brief, try again")
	case errors.Is(err, campaign.ErrUnusable):
		writeError(w, http.StatusInternalServerError, "this draft can no longer be used, create a new one from the brief")
	case errors.Is(err, store.ErrTooSlow), errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusServiceUnavailable, "the database took too long, try again")
	default:
		writeError(w, http.StatusInternalServerError, "something went wrong, try again")
	}
}
