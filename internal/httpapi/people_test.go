package httpapi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/store"
)

type fakePeople struct {
	waiting, all []store.Person
	more         bool
	err          error
	calls        []string
}

func (f *fakePeople) WaitingPeople(context.Context) ([]store.Person, error) {
	f.calls = append(f.calls, "waiting")
	return f.waiting, f.err
}

func (f *fakePeople) People(_ context.Context, after int64) ([]store.Person, bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("all after %d", after))
	return f.all, f.more, f.err
}

func (f *fakePeople) SetConsent(_ context.Context, id int64, channel campaign.Channel, allowed bool) (store.Person, error) {
	f.calls = append(f.calls, fmt.Sprintf("set %d %s %v", id, channel, allowed))
	return f.all[0], f.err
}

func TestPeople(t *testing.T) {
	ada := store.Person{ID: 3, Name: "Ada Test", SMS: store.Consent{Address: "+905551112233", Allowed: true, Waiting: true}}
	const adaJSON = `{"id":3,"name":"Ada Test","sms":{"address":"••• 2233","allowed":true,"waiting":true},"email":{"address":"","allowed":false,"waiting":false}}`
	const target = "/api/people"
	tests := []struct {
		name, method, target, body string
		people                     fakePeople
		status                     int
		want                       string
		calls                      []string
	}{
		{"people are waiting", "GET", target, "", fakePeople{waiting: []store.Person{ada}}, 200,
			`{"waiting":true,"people":[` + adaJSON + `],"next":null}`, []string{"waiting"}},
		{"nobody is waiting", "GET", target, "", fakePeople{all: []store.Person{ada}, more: true}, 200,
			`{"waiting":false,"people":[` + adaJSON + `],"next":3}`, []string{"waiting", "all after 0"}},
		{"everybody", "GET", target + "?after=0", "", fakePeople{waiting: []store.Person{ada}}, 200,
			`{"waiting":false,"people":[],"next":null}`, []string{"all after 0"}},
		{"next page", "GET", target + "?after=12", "", fakePeople{}, 200, `"people":[]`, []string{"all after 12"}},
		{"not a number", "GET", target + "?after=x", "", fakePeople{}, 400, `"error"`, nil},
		{"negative", "GET", target + "?after=-1", "", fakePeople{}, 400, `"error"`, nil},
		{"slow database", "GET", target, "", fakePeople{err: context.DeadlineExceeded}, 503, "try again", []string{"waiting"}},
		{"database error", "GET", target, "", fakePeople{err: errors.New("secret-host refused")}, 500, "something went wrong", []string{"waiting"}},
		{"wrong method", "POST", target, "", fakePeople{}, 405, `"error"`, nil},

		{"withdraw", "PUT", target + "/3/consent/sms", `{"allowed": false}`, fakePeople{all: []store.Person{ada}}, 200, adaJSON, []string{"set 3 sms false"}},
		{"give back", "PUT", target + "/3/consent/email", `{"allowed": true}`, fakePeople{all: []store.Person{ada}}, 200, adaJSON, []string{"set 3 email true"}},
		{"missing value", "PUT", target + "/3/consent/sms", `{}`, fakePeople{}, 400, `"error"`, nil},
		{"null", "PUT", target + "/3/consent/sms", `{"allowed": null}`, fakePeople{}, 400, `"error"`, nil},
		{"wrong type", "PUT", target + "/3/consent/sms", `{"allowed": "no"}`, fakePeople{}, 400, `"error"`, nil},
		{"unknown field", "PUT", target + "/3/consent/sms", `{"allowed": true, "id": 4}`, fakePeople{}, 400, `"error"`, nil},
		{"unknown channel", "PUT", target + "/3/consent/push", `{"allowed": true}`, fakePeople{}, 404, `"error"`, nil},
		{"not a person", "PUT", target + "/x/consent/sms", `{"allowed": true}`, fakePeople{}, 404, `"error"`, nil},
		{"unknown person", "PUT", target + "/3/consent/sms", `{"allowed": true}`,
			fakePeople{all: []store.Person{ada}, err: fmt.Errorf("save: %w", store.ErrNoPerson)}, 404, "person not found", []string{"set 3 sms true"}},
		{"reading a consent", "GET", target + "/3/consent/sms", "", fakePeople{}, 405, `"error"`, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rec := sendTo(Campaigns{People: &test.people}, test.method, test.target, test.body)
			if rec.Code != test.status || !strings.Contains(rec.Body.String(), test.want) || strings.Contains(rec.Body.String(), "secret") {
				t.Errorf("got %d %s\nwant %d %s", rec.Code, rec.Body, test.status, test.want)
			}
			if !slices.Equal(test.people.calls, test.calls) {
				t.Errorf("calls %q, want %q", test.people.calls, test.calls)
			}
		})
	}
}
