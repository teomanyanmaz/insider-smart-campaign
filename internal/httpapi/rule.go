package httpapi

import (
	"encoding/json/jsontext"
	"net/http"
	"strconv"

	"insider-campaign/internal/campaign"
)

func handleSetRule(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		var input struct {
			Version int32          `json:"version"`
			Rule    jsontext.Value `json:"rule"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if input.Version < 1 || input.Rule == nil {
			writeError(w, http.StatusBadRequest, "the request is not valid")
			return
		}
		rule, ok := parseRule(w, input.Rule)
		if !ok {
			return
		}
		draft, err := campaigns.SetRule(r.Context(), id, input.Version, rule)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newCampaignResponse(draft))
	}
}

// handlePreviewRule counts a rule for a draft without saving it. The browser
// can't choose the date, because the draft has one.
func handlePreviewRule(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		rule, ok := readRule(w, r)
		if !ok {
			return
		}
		audience, err := campaigns.PreviewRule(r.Context(), id, rule)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newAudiencePreview(rule, audience))
	}
}
