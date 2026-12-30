package llm

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/store"
	"insider-campaign/internal/testdb"
)

func TestTheKeyChoosesTheAI(t *testing.T) {
	db := store.New(testdb.Pool(t))
	works := []http.HandlerFunc{answers(izmirAnswer, "end_turn"), answers(textAnswer, "end_turn")}
	rejected := apiError(401, "authentication_error", "")
	for _, tt := range []struct {
		name, key string
		handlers  []http.HandlerFunc
		first     campaign.Source
		used      campaign.Author
		sent      string // The key in both requests, if there are any.
	}{
		// .env.example has the name of the key without a value.
		{"no key", "", nil, campaign.SourceMock, campaign.Author{Source: campaign.SourceMock}, ""},
		{"a blank key", " \r\n", nil, campaign.SourceMock, campaign.Author{Source: campaign.SourceMock}, ""},
		{"a key", testKey + "\r\n", works, campaign.SourceClaude, campaign.Author{Source: campaign.SourceClaude}, testKey},
		{"a wrong key", "wrong", []http.HandlerFunc{rejected, rejected}, campaign.SourceClaude,
			campaign.Author{Source: campaign.SourceMock, Fallback: campaign.FallbackKeyRejected}, "wrong"},
	} {
		api := &fakeAPI{handlers: tt.handlers}
		server := httptest.NewServer(api)
		defer server.Close()
		drafter, writer, first := Choose(tt.key, db, option.WithBaseURL(server.URL))
		draft, err := drafter.Create(t.Context(), "Email all customers in Izmir")
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		saved, err := writer.Write(t.Context(), draft.ID, both, noProgress{})
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if read := (campaign.Author{Source: saved.Source, Fallback: saved.Fallback}); first != tt.first || read != tt.used || saved.TextsBy != tt.used {
			t.Errorf("%s: chose %s, read by %+v and written by %+v, want %+v", tt.name, first, read, saved.TextsBy, tt.used)
		}
		var want []string
		if tt.sent != "" {
			want = []string{"Bearer " + tt.sent, "Bearer " + tt.sent}
		}
		if !slices.Equal(api.keys, want) {
			t.Errorf("%s: sent the keys %q, want %q", tt.name, api.keys, want)
		}
	}
}
