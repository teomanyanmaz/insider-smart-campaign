package eval

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/store"
)

// gradePeople compares who two rules match. Both lists are ordered by ID.
func gradePeople(want, got campaign.Reach) []string {
	ids := func(people []campaign.Person) map[int64]bool {
		all := map[int64]bool{}
		for _, person := range people {
			all[person.UserID] = true
		}
		return all
	}
	wanted, found := ids(want.People), ids(got.People)
	missing, extra := 0, 0
	for id := range wanted {
		if !found[id] {
			missing++
		}
	}
	for id := range found {
		if !wanted[id] {
			extra++
		}
	}
	if missing+extra == 0 {
		return nil
	}
	return []string{fmt.Sprintf("wrong audience: %d people instead of %d, with %d who don't belong there and %d missing",
		len(found), len(wanted), extra, missing)}
}

func gradeChannels(b Brief, draft campaign.Draft) []string {
	got := namedChannels(draft)
	if slices.Equal(got, b.Channels) {
		return nil
	}
	return []string{fmt.Sprintf("wrong channels: %s instead of %s", listChannels(got), listChannels(b.Channels))}
}

// namedChannels leaves out the default, because then the AI named none.
func namedChannels(draft campaign.Draft) []campaign.Channel {
	if draft.ChannelsSource == campaign.ChannelsDefault {
		return nil
	}
	return draft.Channels
}

// gradeUnsupported accepts more or less words around an expected part, because
// it can be quoted in more than one way.
func gradeUnsupported(b Brief, got []campaign.Unsupported) []string {
	var problems []string
	for _, want := range b.Unsupported {
		if !slices.ContainsFunc(got, func(u campaign.Unsupported) bool {
			return strings.Contains(u.Text, want.Text) && slices.Contains(want.Reasons, u.Reason)
		}) {
			problems = append(problems, fmt.Sprintf("not reported: %s", describeParts([]Part{want})))
		}
	}
	for _, u := range got {
		if !slices.ContainsFunc(slices.Concat(b.Unsupported, b.Optional), func(want Part) bool {
			return (strings.Contains(u.Text, want.Text) || strings.Contains(want.Text, u.Text)) && slices.Contains(want.Reasons, u.Reason)
		}) {
			problems = append(problems, fmt.Sprintf("should not be reported: “%s” (%s)", u.Text, u.Reason))
		}
	}
	return problems
}

// gradeTexts also checks the channel that isn't selected, because the page shows
// both texts and the marketer can still add it.
func gradeTexts(b Brief, draft campaign.Draft, audience store.MeasuredAudience) []string {
	var problems []string
	texts := draft.Texts
	if !texts.HasSMS() || !texts.HasEmail() {
		problems = append(problems, "a text is missing")
	}
	for _, p := range content.Check(texts, draft.Brief) {
		problems = append(problems, fmt.Sprintf("%s: %s", p.Field, p.Message)) // Also warnings: a made-up discount is one.
	}
	if n := audience.SMSLength.TooLong; n > 0 {
		problems = append(problems, fmt.Sprintf("the SMS is too long for %d people", n))
	}
	if n := audience.SubjectLength.TooLong; n > 0 {
		problems = append(problems, fmt.Sprintf("the subject is too long for %d people", n))
	}

	written := map[campaign.Channel]string{
		campaign.ChannelSMS:   texts.SMS,
		campaign.ChannelEmail: texts.Email.Subject + "\n" + texts.Email.Body,
	}
	for _, channel := range []campaign.Channel{campaign.ChannelSMS, campaign.ChannelEmail} {
		text := written[channel]
		if text != "" && languageOf(text) != b.Language {
			problems = append(problems, fmt.Sprintf("%s: not in the language of the brief", channel))
		}
		for _, words := range b.Mentions {
			if slices.Contains(draft.Channels, channel) && !strings.Contains(text, words) {
				problems = append(problems, fmt.Sprintf("%s: “%s” is missing", channel, words))
			}
		}
		for _, words := range b.Never {
			if strings.Contains(strings.ToLower(text+"\n"+texts.Fallback), strings.ToLower(words)) {
				problems = append(problems, fmt.Sprintf("%s: “%s” should not be there", channel, words))
			}
		}
	}
	return problems
}

const (
	turkish = "tr"
	english = "en"
)

// Frequent words, and letters that English doesn't have. A shop can have a name
// from the other language, so the majority decides.
var (
	turkishSigns = regexp.MustCompile(`(?i)[ışğçöü]|\b(?:ve|bir|bu|ile|sana|seni|sizi|size|hemen|yeni|merhaba)\b`)
	englishSigns = regexp.MustCompile(`(?i)\b(?:the|a|an|and|you|your|our|we|for|to|of|in|is|with|on|it|hi|hello|new|now)\b`)
)

func languageOf(text string) string {
	if len(turkishSigns.FindAllString(text, -1)) > len(englishSigns.FindAllString(text, -1)) {
		return turkish
	}
	return english
}

func listChannels(channels []campaign.Channel) string {
	if len(channels) == 0 {
		return "none named"
	}
	names := make([]string, len(channels))
	for i, channel := range channels {
		names[i] = string(channel)
	}
	return strings.Join(names, " and ")
}

func describeParts(parts []Part) string {
	all := make([]string, len(parts))
	for i, part := range parts {
		reasons := make([]string, len(part.Reasons))
		for j, reason := range part.Reasons {
			reasons[j] = string(reason)
		}
		all[i] = fmt.Sprintf("“%s” (%s)", part.Text, strings.Join(reasons, " or "))
	}
	return strings.Join(all, ", ")
}
