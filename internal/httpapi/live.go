package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/dispatch"
	"insider-campaign/internal/store"
)

// liveInterval is a variable so that a test does not have to wait for it.
var liveInterval = time.Second

// LiveStore reads how the sending goes. Tests replace it.
type LiveStore interface {
	Campaigns(ctx context.Context, before int64) (campaigns []store.CampaignSummary, more bool, err error)
	Progress(ctx context.Context, id int64) (dispatch.Progress, error)
	Overview(ctx context.Context) (dispatch.Overview, error)
}

// Live is what the dashboard routes need.
type Live struct {
	Store LiveStore
	// Stopping ends the streams, which would otherwise hold up a shutdown.
	Stopping <-chan struct{}
}

type campaignList struct {
	Campaigns []campaignSummary `json:"campaigns"`
	// Next is where the next page starts, or null on the last one.
	Next *int64 `json:"next"`
}

type campaignSummary struct {
	ID         int64              `json:"id"`
	Brief      string             `json:"brief"`
	Channels   []campaign.Channel `json:"channels"`
	CreatedAt  time.Time          `json:"created_at"`
	ApprovedAt *time.Time         `json:"approved_at"` // Null for a draft.
	Progress   *progressResponse  `json:"progress"`    // Null for a draft.
}

type progressResponse struct {
	Finished bool           `json:"finished"`
	SMS      countsResponse `json:"sms"`
	Email    countsResponse `json:"email"`
}

type countsResponse struct {
	Queued         int `json:"queued"`
	Sent           int `json:"sent"`
	Failed         int `json:"failed"`
	Unknown        int `json:"unknown"`
	SkippedConsent int `json:"skipped_consent"`
	SkippedAddress int `json:"skipped_address"`
	// TookMS is null until the channel is finished, or when nothing was tried.
	TookMS *int64 `json:"took_ms"`
	// Average is per second, or null when it would mean nothing.
	Average *int `json:"average"`
}

type overviewResponse struct {
	PerSecond      recipients        `json:"per_second"`
	Limit          int               `json:"limit"` // Per second and channel.
	Sending        []sendingCampaign `json:"sending"`
	LastApprovedAt *time.Time        `json:"last_approved_at"`
}

type sendingCampaign struct {
	CampaignID int64            `json:"campaign_id"`
	Progress   progressResponse `json:"progress"`
}

func newProgress(p dispatch.Progress) progressResponse {
	return progressResponse{p.Finished(), newCounts(p.SMS), newCounts(p.Email)}
}

func newCounts(c dispatch.Counts) countsResponse {
	counts := countsResponse{
		Queued: c.Queued, Sent: c.Sent, Failed: c.Failed, Unknown: c.Unknown,
		SkippedConsent: c.SkippedConsent, SkippedAddress: c.SkippedAddress,
	}
	if c.Queued == 0 && c.Took > 0 {
		took := c.Took.Milliseconds()
		counts.TookMS = &took
	}
	if average, ok := c.Average(); ok {
		counts.Average = &average
	}
	return counts
}

func handleCampaignList(live Live) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var before int64
		if text := r.URL.Query().Get("before"); text != "" {
			var err error
			if before, err = strconv.ParseInt(text, 10, 64); err != nil || before < 1 {
				writeError(w, http.StatusBadRequest, "the request is not valid")
				return
			}
		}
		campaigns, more, err := live.Store.Campaigns(r.Context(), before)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		list := campaignList{Campaigns: make([]campaignSummary, len(campaigns))}
		for i, c := range campaigns {
			list.Campaigns[i] = campaignSummary{
				ID: c.ID, Brief: c.Brief, Channels: c.Channels, CreatedAt: c.CreatedAt, ApprovedAt: c.ApprovedAt,
			}
			if c.Progress != nil {
				progress := newProgress(*c.Progress)
				list.Campaigns[i].Progress = &progress
			}
		}
		if more {
			list.Next = &campaigns[len(campaigns)-1].ID
		}
		writeJSON(w, http.StatusOK, list)
	}
}

func handleProgress(live Live) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		live.follow(w, r, func(ctx context.Context) (any, bool, error) {
			progress, err := live.Store.Progress(ctx, id)
			return newProgress(progress), progress.Finished(), err
		})
	}
}

func handleDashboard(live Live) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		live.follow(w, r, func(ctx context.Context) (any, bool, error) {
			overview, err := live.Store.Overview(ctx)
			response := overviewResponse{
				PerSecond:      recipients{SMS: overview.PerSecond[campaign.ChannelSMS], Email: overview.PerSecond[campaign.ChannelEmail]},
				Limit:          dispatch.Limit,
				Sending:        make([]sendingCampaign, len(overview.Sending)),
				LastApprovedAt: overview.LastApprovedAt,
			}
			for i, c := range overview.Sending {
				response.Sending[i] = sendingCampaign{c.CampaignID, newProgress(c.Progress)}
			}
			return response, false, err
		})
	}
}

// follow sends what read returns, again and again, until it says that this was the
// last one. Every event is complete, so a page can connect again at any time.
func (l Live) follow(w http.ResponseWriter, r *http.Request, read func(context.Context) (data any, last bool, err error)) {
	stream := &eventStream{w: w}
	// The connection is used again, and the next request can take longer.
	defer func() { _ = http.NewResponseController(w).SetWriteDeadline(time.Time{}) }()
	ticker := time.NewTicker(liveInterval)
	defer ticker.Stop()
	for {
		data, last, err := read(r.Context())
		if r.Context().Err() != nil {
			return
		}
		if err != nil && !stream.started {
			writeCampaignError(w, r, err)
			return
		}
		if err != nil {
			// The page sees the end, connects again and then gets a normal error.
			slog.Error("live updates", "path", r.URL.Path, "error", err)
			return
		}
		// The answer to HEAD has no body, so nobody would ever end it.
		if err := stream.send("update", data); err != nil || last || r.Method == http.MethodHead {
			return
		}
		select {
		case <-ticker.C:
		case <-r.Context().Done():
			return
		case <-l.Stopping:
			return
		}
	}
}
