// Package eval asks the AI about a list of briefs and compares its answers with
// the expected ones. It uses the same code as the app, so it also covers our
// checks and second tries.
package eval

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/segment"
)

// Brief is one brief with the result we expect.
type Brief struct {
	ID    string `json:"id"`
	About string `json:"about"` // What makes this brief interesting.
	// Safety is for briefs where a mistake reaches people the marketer didn't mean.
	// All of these have to pass.
	Safety bool   `json:"safety"`
	Text   string `json:"brief"`

	// Conditions is empty when the brief has no usable audience. Another rule is
	// fine too, as long as it matches the same people.
	Conditions []jsontext.Value `json:"conditions"`
	// Channels is empty when the brief names none.
	Channels []campaign.Channel `json:"channels"`
	// Unsupported has to be reported, and Optional may be. Nothing else may.
	Unsupported []Part `json:"unsupported"`
	Optional    []Part `json:"optional"`

	// The rest is about the texts, so it is only for briefs with an audience.
	Language string `json:"language"`
	// Mentions has to be in the text of every selected channel, and Never may not
	// be in any text.
	Mentions []string `json:"mentions"`
	Never    []string `json:"never"`

	rule *segment.Rule // From Conditions. Nil when there are none.
}

// Part is a piece of the brief that can't be used. More than one reason can be
// right.
type Part struct {
	Text    string            `json:"text"`
	Reasons []campaign.Reason `json:"reasons"`
}

// Parse reads the list and refuses mistakes in it. They would look like mistakes
// of the AI.
func Parse(data []byte) ([]Brief, error) {
	var briefs []Brief
	if err := json.Unmarshal(data, &briefs, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("read the briefs: %w", err)
	}
	if len(briefs) == 0 {
		return nil, errors.New("read the briefs: there are none")
	}
	seen := map[string]bool{}
	for i := range briefs {
		b := &briefs[i]
		if err := b.check(); err != nil {
			return nil, fmt.Errorf("brief %d %q: %w", i+1, b.ID, err)
		}
		if seen[b.ID] {
			return nil, fmt.Errorf("brief %d: the ID %q is used twice", i+1, b.ID)
		}
		seen[b.ID] = true
	}
	return briefs, nil
}

func (b *Brief) check() error {
	if b.ID == "" || b.About == "" {
		return errors.New("id or about is missing")
	}
	if cleaned, err := campaign.CleanBrief(b.Text); err != nil {
		return err
	} else if cleaned != b.Text {
		return errors.New("the app would change this brief")
	}

	switch {
	case b.Conditions == nil:
		return errors.New("conditions is missing. Use [] for a brief without an audience")
	case len(b.Conditions) > 0:
		data, err := json.Marshal(map[string]any{"conditions": b.Conditions})
		if err != nil {
			return err
		}
		rule, err := segment.Parse(data)
		if err != nil {
			return err
		}
		b.rule = &rule
		if b.Language != turkish && b.Language != english {
			return fmt.Errorf("the language has to be %q or %q", turkish, english)
		}
	case len(b.Channels)+len(b.Mentions)+len(b.Never) > 0 || b.Language != "":
		return errors.New("without an audience there is no campaign, so nothing about channels or texts can be checked")
	}
	if len(b.Channels) > 0 {
		if ordered, err := campaign.OrderChannels(b.Channels); err != nil || !slices.Equal(ordered, b.Channels) {
			return errors.New("channels can only hold sms and email, in this order")
		}
	}
	for _, part := range slices.Concat(b.Unsupported, b.Optional) {
		if part.Text == "" || !strings.Contains(b.Text, part.Text) {
			return fmt.Errorf("%q is not in the brief", part.Text)
		}
		if len(part.Reasons) == 0 {
			return fmt.Errorf("%q has no reason", part.Text)
		}
		for _, reason := range part.Reasons {
			if reason.Explain() == "" {
				return fmt.Errorf("unknown reason %q", reason)
			}
		}
	}
	return nil
}
