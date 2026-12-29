package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/store"
)

// PeopleStore reads and changes who may get messages. Tests replace it.
type PeopleStore interface {
	WaitingPeople(ctx context.Context) ([]store.Person, error)
	People(ctx context.Context, after int64) (people []store.Person, more bool, err error)
	SetConsent(ctx context.Context, id int64, channel campaign.Channel, allowed bool) (store.Person, error)
}

type peopleResponse struct {
	// Waiting means that these are people whose message is still in the queue, and
	// not everybody.
	Waiting bool             `json:"waiting"`
	People  []personResponse `json:"people"`
	// Next is where the next page starts, or null on the last one.
	Next *int64 `json:"next"`
}

type personResponse struct {
	ID    int64           `json:"id"`
	Name  string          `json:"name"`
	SMS   consentResponse `json:"sms"`
	Email consentResponse `json:"email"`
}

type consentResponse struct {
	Address string `json:"address"` // Masked. Empty when unknown.
	Allowed bool   `json:"allowed"`
	Waiting bool   `json:"waiting"`
}

func newPerson(p store.Person) personResponse {
	consent := func(c store.Consent) consentResponse {
		address := ""
		if c.Address != "" {
			address = campaign.MaskAddress(c.Address)
		}
		return consentResponse{address, c.Allowed, c.Waiting}
	}
	return personResponse{p.ID, p.Name, consent(p.SMS), consent(p.Email)}
}

// handlePeople answers with the people who wait for a message. When there are none,
// or with ?after=, it answers with everybody.
func handlePeople(people PeopleStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var after int64
		text := r.URL.Query().Get("after")
		if text != "" {
			var err error
			if after, err = strconv.ParseInt(text, 10, 64); err != nil || after < 0 {
				writeError(w, http.StatusBadRequest, "the request is not valid")
				return
			}
		}
		var (
			list []store.Person
			more bool
			err  error
		)
		if text == "" {
			list, err = people.WaitingPeople(r.Context())
		}
		waiting := len(list) > 0
		if err == nil && !waiting {
			list, more, err = people.People(r.Context(), after)
		}
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		response := peopleResponse{Waiting: waiting, People: make([]personResponse, len(list))}
		for i, p := range list {
			response.People[i] = newPerson(p)
		}
		if more {
			response.Next = &list[len(list)-1].ID
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func handleSetConsent(people PeopleStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		channel := campaign.Channel(r.PathValue("channel"))
		if err != nil || (channel != campaign.ChannelSMS && channel != campaign.ChannelEmail) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		var input struct {
			Allowed *bool `json:"allowed"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if input.Allowed == nil { // Must not count as a withdrawal.
			writeError(w, http.StatusBadRequest, "the request is not valid")
			return
		}
		person, err := people.SetConsent(r.Context(), id, channel, *input.Allowed)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newPerson(person))
	}
}
