package httpapi

import (
	"net/http"
	"strconv"
	"uuid"

	"insider-campaign/internal/campaign"
)

type messagesResponse struct {
	Messages []messageResponse `json:"messages"`
	// Next is where the next page starts, or null on the last one.
	Next *string `json:"next"`
}

type messageResponse struct {
	ID      string           `json:"id"`
	Channel campaign.Channel `json:"channel"`
	Address string           `json:"address"` // Masked.
	Subject string           `json:"subject"`
	Body    string           `json:"body"`
	Status  string           `json:"status"`
}

type blockedResponse struct {
	errorResponse
	Blockers []string `json:"blockers"`
}

func handleApprove(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		var input struct {
			Version     int32  `json:"version"`
			Fingerprint string `json:"fingerprint"`
			Confirmed   *int   `json:"confirmed"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if input.Version < 1 || input.Fingerprint == "" {
			writeError(w, http.StatusBadRequest, "the request is not valid")
			return
		}
		draft, audience, err := campaigns.Approve(r.Context(), id, campaign.Approval(input))
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newOpenedCampaign(draft, audience))
	}
}

func handleMessages(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		after := r.URL.Query().Get("after")
		if after != "" {
			last, err := uuid.Parse(after)
			if err != nil {
				writeError(w, http.StatusBadRequest, "the request is not valid")
				return
			}
			after = last.String()
		}
		messages, more, err := campaigns.Messages(r.Context(), id, after)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		response := messagesResponse{Messages: make([]messageResponse, len(messages))}
		for i, m := range messages {
			response.Messages[i] = messageResponse{m.ID, m.Channel, campaign.MaskAddress(m.Address), m.Subject, m.Body, m.Status}
		}
		if more {
			response.Next = &messages[len(messages)-1].ID
		}
		writeJSON(w, http.StatusOK, response)
	}
}
