// Package llm holds the AI that reads briefs and writes texts.
package llm

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/segment"
)

// Mock works without an API key. It reads briefs by looking for phrases it
// knows, and writes texts from templates. Its answers go through the same checks
// as Claude's.
//
// Every word it doesn't know is reported, unless it is on a list of harmless
// words. That flags too much sometimes, but guessing which words are about the
// audience let descriptions through without a warning.
type Mock struct {
	// Delay before every piece of a text, so that it streams like a real AI.
	Delay time.Duration
}

// SuggestSegment ignores the problems, because it always gives the same answer
// to the same brief.
func (Mock) SuggestSegment(ctx context.Context, brief string, _ []string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r := &reader{text: newText(brief)}
	for _, sentence := range r.text.sentences() {
		r.read(sentence)
	}
	return json.Marshal(r.answer())
}

type answer struct {
	Conditions  []condition        `json:"conditions"`
	Channels    []campaign.Channel `json:"channels"`
	Unsupported []unsupported      `json:"unsupported"`
}

type condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"`

	at     span
	except bool // "Except those in ...", which goes on about another group.
}

type unsupported struct {
	Text   string          `json:"text"`
	Reason campaign.Reason `json:"reason"`

	at span
}

// Limits of the answer, see internal/campaign.
const (
	maxItems      = 10
	maxItemLength = 200
)

type reader struct {
	*text
	conditions []condition
	reports    []unsupported
	channels   []campaign.Channel
	refused    []match // "No SMS", without the ones that exclude people.
	// consents are phrases such as "SMS izni olan", with the channel they name.
	consents []match
	groups   []group
	separate bool // The groups are not the same people.
	// inAudienceList is true for the items below "Hedef kitle:".
	inAudienceList bool
}

// sentence is what one sentence says. A time window only covers its own.
type sentence struct {
	span
	turkish, hasNoun bool
	// zone is the part about the audience. A city or time window outside of it is
	// reported instead of used, unless it is clearly about the message.
	zone       span
	everyone   []span
	refusals   []refusal
	windows    []*window
	actions    []*action
	numbers    []numberCondition
	conditions []condition
	reports    []unsupported
	audience   []span
}

type window struct {
	span
	op      string
	value   any
	days    int64           // Only for "the last N days".
	problem campaign.Reason // Set when the window can't be used.
	holiday bool
	used    bool
}

type actionKind int

const (
	cartAdded actionKind = iota
	cartAbandoned
	ordered
	notOrdered
)

// action is something users did or didn't do within a time window.
type action struct {
	span
	kind    actionKind
	never   bool
	windows []*window
	done    bool
}

type numberCondition struct {
	span
	field, op string
	value     int64
	ok        bool
}

func (s *sentence) report(at span, reason campaign.Reason) {
	s.reports = append(s.reports, unsupported{Reason: reason, at: at})
}

func (s *sentence) add(at span, field, op string, value any) {
	s.conditions = append(s.conditions, condition{Field: field, Op: op, Value: value, at: at})
}

func (r *reader) takeAll(list []*regexp.Regexp, in span) []match {
	var all []match
	for _, re := range list {
		all = append(all, r.take(re, in)...)
	}
	return all
}

// read goes from specific phrases to single words. What is left at the end was
// not understood.
func (r *reader) read(at span) {
	s := &sentence{span: at}
	for _, m := range r.takeAll(againstConsent, at) {
		s.report(m.span, campaign.ReasonConsent)
	}
	r.consents = append(r.consents, r.takeAll(withConsent, at)...)
	for _, re := range audienceShare {
		for _, m := range r.find(re, at) {
			r.use(m.spans["show"])
			s.report(m.spans["show"], campaign.ReasonNotUnderstood)
		}
	}
	phrases := [][]*regexp.Regexp{discount, storeCity, messagePhrases}
	if !r.mentionsOrders(s) {
		phrases = append(phrases, weekendOffer)
	}
	for _, list := range phrases {
		for _, m := range r.takeAll(list, at) {
			if owned := ownedAfter.FindStringIndex(r.folded[m.end:at.end]); owned != nil {
				m.end += owned[1] // "50 TL kuponu olan".
				r.use(m.span)
				s.report(m.span, campaign.ReasonUnknownField)
			} else if r.bought(s, m.span) || r.shoppedAt(s, m.span) {
				s.report(m.span, campaign.ReasonUnknownField)
			}
		}
	}
	r.readWindows(s)
	r.readNumbers(s)
	r.readActions(s)
	cities := r.readCities(s)
	for _, m := range r.takeAll(allUsers, at) {
		s.everyone = append(s.everyone, m.span)
	}
	for _, m := range r.takeAll(channelPeople, at) {
		s.report(m.span, campaign.ReasonUnknownField)
	}
	r.readRefusals(s, cities)
	r.readChannels(s)

	r.findZone(s, len(cities) > 0)
	r.addCities(s, cities)
	r.matchWindows(s)
	r.addActions(s)
	r.readExclusions(s, cities)
	r.readUnknownWords(s)
	r.checkEitherOr(s)

	r.reports = append(r.reports, s.reports...)
	r.addGroup(s)
}

// bought reports whether a phrase says what users bought, have or belong to.
func (r *reader) bought(s *sentence, at span) bool {
	before, text, after := r.folded[s.start:at.start], r.folded[at.start:at.end], r.folded[at.end:s.end]
	return boughtBefore.MatchString(before) || boughtAfter.MatchString(after) ||
		boughtIn.MatchString(text) && shopAfter.MatchString(after) ||
		couponStart.MatchString(text) && peopleWith.MatchString(before)
}

// shoppedAt reports whether a phrase is a shop where users bought something. A
// shop can also be the news, as in "Ankara mağazamızın açılışını duyur".
func (r *reader) shoppedAt(s *sentence, at span) bool {
	before, text, after := r.folded[s.start:at.start], r.folded[at.start:at.end], r.folded[at.end:s.end]
	next := word.FindString(after)
	turkish := turkishShop.MatchString(text)
	switch {
	case !turkish && !englishShop.MatchString(text):
		return false
	case isNoun(next):
		return true
	case messageWord.MatchString(next), shopOpens.MatchString(next), shopOffer.MatchString(after):
		return false
	case turkish:
		return !shopObject.MatchString(text)
	case shopTo.MatchString(before):
		return false
	}
	news := shopNews.FindAllStringIndex(before, -1)
	return len(news) == 0 || userClause.MatchString(before[news[len(news)-1][1]:])
}

func (r *reader) readWindows(s *sentence) {
	// Holidays come before weekdays, so that "Black Friday" isn't a Friday.
	for _, m := range r.takeAll(holiday, s.span) {
		switch {
		case r.occasion(s, m.span):
		case !isMessageWord(word.FindString(r.folded[m.end:s.end])):
			s.windows = append(s.windows, &window{span: m.span, problem: campaign.ReasonNoExactValue, holiday: true})
		case r.bought(s, m.span):
			s.report(m.span, campaign.ReasonUnknownField)
		}
		// Otherwise "Black Friday deals" is about the message.
	}
	for _, m := range r.takeAll(timing, s.span) {
		s.report(m.span, campaign.ReasonTiming)
	}
	for _, m := range r.takeAll(vagueWindow, s.span) {
		s.windows = append(s.windows, &window{span: m.span, problem: campaign.ReasonNoExactValue})
	}
	rolling := r.takeAll(rollingWindow, s.span)
	// "Haven't ordered in 90 days" means the last 90. "Ordered in 90 days" is
	// unclear, so it is still reported.
	for _, m := range r.find(bareWindow, s.span) {
		if didNotOrder.MatchString(r.folded[s.start:m.start]) {
			r.use(m.span)
			rolling = append(rolling, m)
		}
	}
	for _, m := range rolling {
		count, ok := int64(1), true
		if n := m.groups["n"]; n != "" {
			count, ok = parseNumber(n)
		}
		w := &window{span: m.span, op: "since", days: count * unitDays[m.groups["u"]]}
		if w.value = map[string]int64{"days_ago": w.days}; !ok || !allowed("purchased", w.days) {
			w.problem = campaign.ReasonNotUnderstood
		}
		s.windows = append(s.windows, w)
	}
	for _, m := range r.takeAll(periodWindow, s.span) {
		name := periodNames[m.groups["p"]]
		general := name == "week" || name == "month" || name == "year"
		switch m.groups["w"] {
		case "gecen", "gectigimiz", "bir onceki", "onceki", "last":
			name = "last_" + name
		case "bu", "this":
			if general {
				name = "this_" + name
			}
		}
		s.windows = append(s.windows, &window{span: m.span, op: "during", value: map[string]string{"period": name}})
	}
	// "Bu hafta gönder" is a send time, and "bu haftaki kampanyamız" is ours.
	s.windows = slices.DeleteFunc(s.windows, func(w *window) bool {
		if r.ofTheMessage(s, w) {
			return true
		}
		if !sendVerb.MatchString(r.folded[w.end:s.end]) {
			return false
		}
		s.report(w.span, campaign.ReasonTiming)
		return true
	})
	slices.SortFunc(s.windows, func(a, b *window) int { return cmp.Compare(a.start, b.start) })
}

// mentionsOrders reports whether a sentence says anything about orders or carts.
// A holiday or weekend in it can then be when users bought something.
func (r *reader) mentionsOrders(s *sentence) bool {
	return aboutOrders.MatchString(r.folded[s.start:s.end])
}

// occasion reports whether a holiday is what the message is for, as in "Black
// Friday için" or "for Christmas".
func (r *reader) occasion(s *sentence, at span) bool {
	after := r.folded[at.end:s.end]
	if r.mentionsOrders(s) || isNoun(word.FindString(after)) {
		return false
	}
	if m := occasionAfter.FindStringSubmatch(after); m != nil {
		r.use(span{at.end, at.end + len(m[1])})
		return true
	}
	return occasionBefore.MatchString(r.folded[s.start:at.start])
}

// ofTheMessage tells when our offer is, wherever it is in the sentence.
func (r *reader) ofTheMessage(s *sentence, w *window) bool {
	after := r.folded[w.end:s.end]
	if validBefore.MatchString(r.folded[s.start:w.start]) || validAfter.MatchString(after) {
		return true
	}
	at := w.span
	if possess := possessS.FindStringIndex(after); possess != nil {
		at.end += possess[1]
	}
	if !w.current() || !belongsTo.MatchString(r.folded[at.start:at.end]) ||
		!isMessageWord(word.FindString(r.folded[at.end:s.end])) || r.bought(s, at) {
		return false
	}
	r.use(at)
	return true
}

// current is true for "this week" or "today", which an offer can be about.
func (w *window) current() bool {
	period, ok := w.value.(map[string]string)
	return ok && !strings.HasPrefix(period["period"], "last_")
}

// negated finds a "not" next to a phrase that isn't one of the negative phrases
// we know. Reading it without the "not" would reach the opposite people.
func (r *reader) negated(s *sentence, at span) (span, bool) {
	if before := notBefore.FindIndex(r.free[s.start:at.start]); before != nil {
		return span{s.start + before[0], at.end}, true
	}
	if after := notAfter.FindIndex(r.free[at.end:s.end]); after != nil {
		return span{at.start, at.end + after[1]}, true
	}
	return at, false
}

func (r *reader) readNumbers(s *sentence) {
	for _, group := range []struct {
		field string
		list  []comparison
	}{{"order_count", orderCount}, {"total_spent", totalSpent}} {
		for _, c := range group.list {
			for _, m := range r.take(c.re, s.span) {
				value, ok := parseNumber(m.groups["n"])
				at, negated := r.negated(s, m.span)
				r.use(at)
				s.numbers = append(s.numbers, numberCondition{at, group.field, c.op, value, ok && !negated && allowed(group.field, value)})
				s.turkish = s.turkish || strings.Contains(m.text, "siparis") || strings.Contains(m.text, "alisveris") ||
					strings.Contains(m.text, "satin") || strings.Contains(m.text, "harca")
			}
		}
	}
	slices.SortFunc(s.numbers, func(a, b numberCondition) int { return cmp.Compare(a.start, b.start) })
}

func (r *reader) readActions(s *sentence) {
	for _, group := range []struct {
		list    []*regexp.Regexp
		kind    actionKind
		turkish bool
	}{
		{cartAbandonedTurkish, cartAbandoned, true}, {cartAbandonedEnglish, cartAbandoned, false},
		{cartAddedTurkish, cartAdded, true}, {cartAddedEnglish, cartAdded, false},
		{notOrderedTurkish, notOrdered, true}, {notOrderedEnglish, notOrdered, false},
		{orderedTurkish, ordered, true}, {orderedEnglish, ordered, false},
	} {
		for _, m := range r.takeAll(group.list, s.span) {
			s.turkish = s.turkish || group.turkish
			if group.kind != notOrdered {
				// "Sepetine ürün ekleyip almayan" didn't buy, but did add.
				didNotBuy := group.kind != ordered && boughtNothing.MatchString(r.folded[m.end:s.end])
				if at, negated := r.negated(s, m.span); negated && !didNotBuy {
					r.use(at)
					s.report(at, campaign.ReasonNotUnderstood)
					continue
				}
			}
			s.actions = append(s.actions, &action{span: m.span, kind: group.kind, never: m.groups["never"] != ""})
		}
	}
	// A verb on its own repeats what was said before it.
	after := func(at int) bool {
		return slices.ContainsFunc(s.actions, func(a *action) bool { return a.end <= at })
	}
	for _, short := range []struct {
		list []*regexp.Regexp
		kind actionKind
	}{{shortNotOrdered, notOrdered}, {shortOrdered, ordered}} {
		for _, re := range short.list {
			for _, m := range r.find(re, s.span) {
				if after(m.start) {
					r.use(m.span)
					s.actions = append(s.actions, &action{span: m.span, kind: short.kind})
				}
			}
		}
	}
	for _, w := range s.windows {
		if found := shortNot.FindStringIndex(string(r.free[s.start:w.start])); found != nil && after(s.start+found[0]) {
			at := span{s.start + found[0], w.start}
			r.use(at)
			s.actions = append(s.actions, &action{span: at, kind: notOrdered})
		}
	}
	slices.SortFunc(s.actions, func(a, b *action) int { return cmp.Compare(a.start, b.start) })
}

type cityCondition struct {
	span
	op    string
	names []string
	// except is an "except those in ...", which can go on about them on one side.
	except bool
	on     side
}

func (r *reader) readCities(s *sentence) []cityCondition {
	var all []cityCondition
	read := func(op string, list []*regexp.Regexp) (found bool) {
		for _, m := range r.takeAll(list, s.span) {
			c := cityCondition{span: m.span, op: op}
			for _, name := range anyCity.FindAllStringSubmatch(m.text, -1) {
				if city := cities[name[1]]; !slices.Contains(c.names, city) {
					c.names = append(c.names, city)
				}
			}
			all = append(all, c)
			found = true
		}
		return found
	}
	read("not_in", exceptCityTurkish)
	turkish := len(all)
	read("not_in", exceptCityEnglish)
	for i := range all {
		all[i].except, all[i].on = true, sideAfter
		if i < turkish {
			all[i].on = sideBefore
		}
	}
	read("not_in", notInCity)
	if read("in", inCityTurkish) {
		s.turkish = true
	}
	read("in", inCityEnglish)
	return all
}

func (r *reader) readChannels(s *sentence) {
	for _, m := range r.takeAll(channelNot, s.span) {
		m = r.withSecondChannel(s, m)
		// "Customers without email" has no field, but "no SMS" is only a channel.
		before := r.folded[s.start:m.start]
		if withoutChannel.MatchString(m.text) && (peopleWithNo.MatchString(before) || m.text[0] == 'w' && userClause.MatchString(before)) {
			s.report(m.span, campaign.ReasonUnknownField)
		} else {
			r.refused = append(r.refused, m)
		}
	}
	for _, m := range r.takeAll(channels, s.span) {
		for name, re := range map[campaign.Channel]*regexp.Regexp{campaign.ChannelSMS: smsName, campaign.ChannelEmail: emailName} {
			if re.MatchString(m.text) && !slices.Contains(r.channels, name) {
				r.channels = append(r.channels, name)
			}
		}
	}
	for _, m := range r.takeAll(otherChannel, s.span) {
		s.report(m.spans["show"], campaign.ReasonChannel)
	}
}

var word = regexp.MustCompile(`[a-z0-9_]+(?:['-][a-z0-9]+)*`)

// findZone finds the part about the audience. Turkish puts it before the noun,
// English mostly after it.
func (r *reader) findZone(s *sentence, hasCity bool) {
	turkishEnd, english := s.start, span{-1, -1}
	englishEnd := s.end
	for _, at := range word.FindAllStringIndex(r.folded[s.start:s.end], -1) {
		w := span{s.start + at[0], s.start + at[1]}
		name := r.folded[w.start:w.end]
		switch {
		case turkishNoun.MatchString(name), turkishTo.MatchString(name) && !isOrdinary(name):
			turkishEnd = w.end
			s.hasNoun = true
			// "Müşterilerin yaşı ..." goes on about the audience.
			if turkishOpen.MatchString(name) && !turkishFor.MatchString(r.folded[w.end:s.end]) {
				turkishEnd = s.end
			}
		case englishNoun.MatchString(name) && english.start < 0:
			english = w
			s.hasNoun = true
		case messageStart.MatchString(name) && english.start >= 0 && englishEnd == s.end:
			// "Ordered from our app" is still about the audience.
			if name != "our" || !slices.ContainsFunc(s.actions, func(a *action) bool { return a.end <= w.start }) {
				englishEnd = w.start
			}
		}
	}
	s.turkish = s.turkish || turkishEnd > s.start

	switch {
	case s.turkish && (turkishEnd > s.start || len(s.actions) > 0 || len(s.numbers) > 0):
		for _, a := range s.actions {
			turkishEnd = max(turkishEnd, a.end)
		}
		for _, n := range s.numbers {
			turkishEnd = max(turkishEnd, n.end)
		}
		s.zone = span{s.start, turkishEnd}
	case !s.turkish && english.start >= 0:
		s.zone = span{english.start, englishEnd}
	case len(s.actions) > 0 || len(s.numbers) > 0 || hasCity:
		s.zone = s.span
	default:
		s.zone = span{s.start, s.start}
	}
}

func (r *reader) addCities(s *sentence, all []cityCondition) {
	for _, c := range all {
		if s.hasNoun && c.start >= s.zone.end {
			// Could be about the message or the audience, so ask.
			s.report(c.span, campaign.ReasonNotUnderstood)
			continue
		}
		s.audience = append(s.audience, c.span)
		s.add(c.span, "city", c.op, c.names)
		s.conditions[len(s.conditions)-1].except = c.except
	}
}

// matchWindows decides which time window belongs to which action.
func (r *reader) matchWindows(s *sentence) {
	// "In the last 30 days, users who ..." can come before the noun.
	inZone := func(w *window) bool {
		// "... about our sale if they have never ordered this year".
		afterAction := !s.turkish && slices.ContainsFunc(s.actions, func(a *action) bool { return r.onlySpace(a.end, w.start) })
		return afterAction || w.start < s.zone.end && (s.turkish || s.zone.start < s.zone.end)
	}
	for _, n := range s.numbers {
		s.audience = append(s.audience, n.span)
		// Order count and total spent have no time window.
		var limited []*window
		windowBefore := false
		for _, w := range s.windows {
			next := s.turkish && r.onlySpace(w.end, n.start) || !s.turkish && r.onlySpace(n.end, w.start)
			switch {
			case w.used:
			case next, inZone(w) && len(s.actions) == 0:
				limited = append(limited, w)
			case w.end <= n.start:
				// It can be about the number too. The actions still need it.
				s.report(w.span, campaign.ReasonUnknownField)
				windowBefore = true
			}
		}
		switch {
		case len(limited) > 0:
			r.reportWith(s, n.span, limited, campaign.ReasonUnknownField)
		case windowBefore:
			s.report(n.span, campaign.ReasonUnknownField)
		case !n.ok:
			s.report(n.span, campaign.ReasonNotUnderstood)
		case n.op == exactly:
			s.add(n.span, n.field, "gte", n.value)
			s.add(n.span, n.field, "lte", n.value)
		default:
			s.add(n.span, n.field, n.op, n.value)
		}
	}
	s.windows = slices.DeleteFunc(s.windows, func(w *window) bool {
		if w.used || inZone(w) {
			return w.used
		}
		if !r.aboutMessage(s, w) {
			s.report(w.span, campaign.ReasonNotUnderstood)
		}
		return true
	})

	if len(s.windows) == 1 {
		for _, a := range s.actions {
			if !a.never || s.sharesWindow(a) {
				a.windows = s.windows
			}
		}
		return
	}
	for _, w := range s.windows {
		var before, after *action
		for _, a := range s.actions {
			if a.end <= w.start {
				before = a
			} else if after == nil && a.start >= w.end {
				after = a
			}
		}
		// The verb comes after the time in Turkish, and before it in English.
		first, second := before, after
		if s.turkish {
			first, second = after, before
		}
		if first == nil {
			first = second
		}
		if first != nil {
			first.windows = append(first.windows, w)
		}
	}
}

// aboutMessage tells "valid this week" from a time window about users, for a
// window after the part about the audience.
func (r *reader) aboutMessage(s *sentence, w *window) bool {
	return w.current() || w.holiday || onlyAfter.MatchString(r.folded[w.end:s.end])
}

// sharesWindow reports whether the only time window is also about a "never".
// "Never ordered but abandoned their cart last month" means never at all.
func (s *sentence) sharesWindow(never *action) bool {
	w := s.windows[0]
	if len(s.actions) == 1 || !s.turkish && w.end <= s.actions[0].start {
		return true
	}
	if (w.start < never.start) != s.turkish {
		return false
	}
	between := span{min(w.end, never.end), max(w.start, never.start)}
	return !slices.ContainsFunc(s.actions, func(a *action) bool { return a != never && between.contains(a.span) })
}

func (r *reader) addActions(s *sentence) {
	for i, a := range s.actions {
		s.audience = append(s.audience, a.span)
		if a.kind == cartAdded {
			r.addCart(s, i)
		}
	}
	for _, a := range s.actions {
		switch {
		case a.done:
		case len(a.windows) == 0 && a.kind == notOrdered && a.never:
			s.add(a.span, "order_count", "lte", 0)
		case len(a.windows) == 0:
			s.report(a.span, campaign.ReasonNoExactValue)
		case len(a.windows) > 1:
			r.reportWith(s, a.span, a.windows, campaign.ReasonNotUnderstood)
		case a.windows[0].problem != "":
			r.reportWith(s, a.span, a.windows, a.windows[0].problem)
		default:
			w := a.windows[0]
			w.used = true
			field := map[actionKind]string{cartAdded: "abandoned_cart", cartAbandoned: "abandoned_cart",
				ordered: "purchased", notOrdered: "not_purchased"}[a.kind]
			s.add(a.span, field, w.op, w.value)
		}
	}
	for _, w := range s.windows {
		s.audience = append(s.audience, w.span)
		if !w.used {
			reason := w.problem
			if reason == "" {
				reason = campaign.ReasonNotUnderstood
			}
			s.report(w.span, reason)
		}
	}
}

// addCart looks for the "didn't buy" next to "added to the cart". Without it we
// have no field, because an abandoned cart is also about not ordering.
func (r *reader) addCart(s *sentence, i int) {
	cart := s.actions[i]
	var partner *action
	switch {
	case i+1 < len(s.actions) && s.actions[i+1].kind == notOrdered:
		partner = s.actions[i+1]
	case i > 0 && s.actions[i-1].kind == notOrdered && !s.actions[i-1].done:
		partner = s.actions[i-1]
	}
	sameWindow := partner != nil && (len(partner.windows) == 0 || slices.Equal(partner.windows, cart.windows))
	if sameWindow {
		// "Never ordered and added to the cart last week" keeps both.
		partner.done = !partner.never || partner.start > cart.start
		return
	}
	// With its own dates, "didn't buy" must also cover the time since the cart.
	if partner != nil && len(cart.windows) == 1 && len(partner.windows) == 1 {
		c, p := cart.windows[0], partner.windows[0]
		if c.op == "since" && p.op == "since" && p.days >= c.days || reflect.DeepEqual(c.value, p.value) {
			return
		}
	}
	cart.done = true
	r.reportWith(s, cart.span, cart.windows, campaign.ReasonUnknownField)
}

// reportWith reports a phrase and its time windows, as one text if they are
// next to each other.
func (r *reader) reportWith(s *sentence, at span, windows []*window, reason campaign.Reason) {
	for _, w := range windows {
		w.used = true
		s.audience = append(s.audience, w.span)
		s.report(w.span, reason)
	}
	s.report(at, reason)
}

func (r *reader) readUnknownWords(s *sentence) {
	for _, m := range r.takeAll(unknownPerson, s.span) {
		s.report(m.span, campaign.ReasonUnknownField)
	}
	for _, group := range []struct {
		list   []*regexp.Regexp
		reason campaign.Reason
	}{{unknownField, campaign.ReasonUnknownField}, {noExactValue, campaign.ReasonNoExactValue}} {
		for _, re := range group.list {
			for _, m := range r.find(re, s.span) {
				at := m.span
				if only, ok := m.spans["only"]; ok {
					at = only
				}
				r.use(at)
				s.report(at, group.reason)
			}
		}
	}

	// Harmless words can still say who the users are: "ürünü olanlar".
	for _, re := range described {
		for _, m := range r.find(re, s.span) {
			// "Geçerli olan kampanyamız" describes the offer.
			if tone[word.FindString(m.text)] && isMessageWord(word.FindString(r.folded[m.end:s.end])) {
				continue
			}
			if haveAlso.MatchString(m.text) {
				continue
			}
			r.use(m.span)
			s.report(m.span, campaign.ReasonNotUnderstood)
		}
	}
	for _, m := range r.find(describedAfterNoun, s.span) {
		if endsWithPeople.MatchString(r.folded[s.start:m.start]) {
			r.use(m.span)
			s.report(m.span, campaign.ReasonNotUnderstood)
		}
	}
	r.readClauses(s)

	var left []span
	for _, at := range word.FindAllIndex(r.free[s.start:s.end], -1) {
		w := span{s.start + at[0], s.start + at[1]}
		name := string(r.free[w.start:w.end])
		switch {
		case isNoun(name):
		case isMessageWord(name) && r.bought(s, w), reached.MatchString(name),
			doer.MatchString(name) && !messageNext.MatchString(r.folded[w.end:s.end]):
			left = append(left, w)
		case name == "us":
			if before := theUS.FindStringIndex(r.folded[s.start:w.start]); before != nil {
				left = append(left, span{s.start + before[0], w.end})
			} else if r.quote(w) == "US" {
				left = append(left, w)
			}
		case ours.MatchString(name) && !ourProduct.MatchString(name) && !presents.MatchString(r.folded[r.nextAct(s, w):s.end]):
			left = append(left, w)
		case ours.MatchString(name):
			// The words before "ürünlerimizi" describe our products.
			for len(left) > 0 && r.onlySpace(left[len(left)-1].end, w.start) {
				w = left[len(left)-1]
				if turkishDative.MatchString(r.folded[w.start:w.end]) {
					break
				}
				left = left[:len(left)-1]
			}
		case tone[name], messageAdjective.MatchString(name):
			// "Özel müşterilere", but not "müşterilere özel kupon".
			next := word.FindStringIndex(r.folded[w.end:s.end])
			if next != nil && r.onlySpace(w.end, w.end+next[0]) && isNoun(r.folded[w.end+next[0]:w.end+next[1]]) {
				left = append(left, w)
			}
		case !isOrdinary(name):
			left = append(left, w)
		}
	}
	for _, w := range left {
		s.report(w, campaign.ReasonNotUnderstood)
	}
	for _, report := range s.reports {
		if aboutAudience(report.Reason) {
			s.audience = append(s.audience, report.at)
		}
	}
}

// nextAct is where the verb after a word starts: "tanıt", "bilgilendir".
func (r *reader) nextAct(s *sentence, w span) int {
	if at := messageAct.FindStringIndex(r.folded[w.end:s.end]); at != nil {
		return w.end + at[0]
	}
	return s.end
}

func isNoun(word string) bool {
	return turkishNoun.MatchString(word) || englishNoun.MatchString(word)
}

func aboutAudience(reason campaign.Reason) bool {
	return reason != campaign.ReasonTiming && reason != campaign.ReasonChannel && reason != campaign.ReasonConsent
}

// checkEitherOr reports everything about the audience in a sentence with an
// "or" between two parts of it. Using only one side would be wrong.
func (r *reader) checkEitherOr(s *sentence) {
	var ors []span
	for _, m := range r.find(orWord, s.span) {
		ors = append(ors, m.span)
	}
	for _, re := range joinedGroups {
		for _, at := range re.FindAllStringSubmatchIndex(r.folded[s.start:s.end], -1) {
			ors = append(ors, span{s.start + at[2], s.start + at[3]})
		}
	}
	for _, or := range ors {
		before := slices.ContainsFunc(s.audience, func(a span) bool { return a.end <= or.start })
		after := slices.ContainsFunc(s.audience, func(a span) bool { return a.start >= or.end })
		if !before || !after {
			continue
		}
		whole := s.audience[0]
		for _, a := range s.audience {
			whole = whole.join(a)
		}
		s.conditions = nil
		s.reports = slices.DeleteFunc(s.reports, func(u unsupported) bool { return aboutAudience(u.Reason) })
		s.report(whole, campaign.ReasonEitherOr)
		return
	}
}

// addCondition refuses a second condition with the same field and comparison,
// which a rule can't have.
func (r *reader) addCondition(c condition) {
	for _, other := range r.conditions {
		if other.Field == c.Field && other.Op == c.Op {
			if !reflect.DeepEqual(other.Value, c.Value) {
				r.reports = append(r.reports, unsupported{Reason: campaign.ReasonNotUnderstood, at: c.at})
			}
			return
		}
	}
	if len(r.conditions) == segment.MaxConditions {
		r.reports = append(r.reports, unsupported{Reason: campaign.ReasonNotUnderstood, at: c.at})
		return
	}
	r.conditions = append(r.conditions, c)
}

func (r *reader) answer() answer {
	r.useRefusals()
	// Asking for users with consent changes nothing, unless it is the consent
	// of a channel the campaign doesn't use.
	named := r.channels
	if len(named) == 0 {
		named = []campaign.Channel{campaign.ChannelEmail}
	}
	for _, m := range r.consents {
		c := m.groups["c"]
		isSMS, isEmail := c == "sms", strings.HasSuffix(c, "mail") || strings.HasSuffix(c, "posta")
		if isSMS && !slices.Contains(named, campaign.ChannelSMS) || isEmail && !slices.Contains(named, campaign.ChannelEmail) {
			r.reports = append(r.reports, unsupported{Reason: campaign.ReasonConsent, at: m.span})
		}
	}

	r.combineGroups()
	// "Tüm kadın kullanıcılar" is not everyone.
	limited := slices.ContainsFunc(r.reports, func(u unsupported) bool { return aboutAudience(u.Reason) })
	everyone := slices.ContainsFunc(r.groups, func(g group) bool { return g.everyone })
	if everyone && len(r.conditions) == 0 && !limited {
		r.conditions = []condition{{Field: "all_users", Op: "is", Value: true}}
	}

	order := func(c condition) int {
		return slices.IndexFunc(segment.Fields, func(f segment.Field) bool { return f.Name == c.Field })
	}
	slices.SortStableFunc(r.conditions, func(a, b condition) int { return cmp.Compare(order(a), order(b)) })
	slices.Sort(r.channels)
	slices.Reverse(r.channels) // SMS first, as on the page.
	return answer{
		Conditions:  append([]condition{}, r.conditions...),
		Channels:    append([]campaign.Channel{}, r.channels...),
		Unsupported: r.unsupported(),
	}
}

// unsupported joins neighbouring words with the same reason, and keeps the
// answer within its limits without leaving anything out.
func (r *reader) unsupported() []unsupported {
	// The longest comes first, so that it replaces the parts it contains.
	slices.SortStableFunc(r.reports, func(a, b unsupported) int {
		return cmp.Or(cmp.Compare(a.at.start, b.at.start), cmp.Compare(b.at.end, a.at.end))
	})
	var joined []unsupported
	for _, u := range r.reports {
		if n := len(joined); n > 0 {
			last := &joined[n-1]
			if last.at.contains(u.at) {
				continue
			}
			if last.Reason == u.Reason && (u.at.start < last.at.end || r.onlySpace(last.at.end, u.at.start)) {
				last.at = last.at.join(u.at)
				continue
			}
		}
		joined = append(joined, u)
	}
	all := r.split(joined)
	if len(all) > maxItems {
		whole := joined[0].at
		for _, u := range joined {
			whole = whole.join(u.at)
		}
		all = r.split([]unsupported{{Reason: campaign.ReasonNotUnderstood, at: whole}})
	}
	return all
}

// split cuts long texts between words.
func (r *reader) split(items []unsupported) []unsupported {
	all := []unsupported{}
	for _, u := range items {
		part := ""
		flush := func() {
			if part != "" {
				all = append(all, unsupported{Text: part, Reason: u.Reason})
			}
			part = ""
		}
		for _, w := range strings.Fields(r.quote(u.at)) {
			if part != "" && utf8.RuneCountInString(part)+1+utf8.RuneCountInString(w) > maxItemLength {
				flush()
			}
			for utf8.RuneCountInString(w) > maxItemLength {
				all = append(all, unsupported{Text: string([]rune(w)[:maxItemLength]), Reason: u.Reason})
				w = string([]rune(w)[maxItemLength:])
			}
			if part != "" {
				part += " "
			}
			part += w
		}
		flush()
	}
	return all
}

// allowed uses the limits of the segment rules, so that they have one owner.
func allowed(field string, value int64) bool {
	i := slices.IndexFunc(segment.Fields, func(f segment.Field) bool { return f.Name == field })
	if i < 0 {
		panic(fmt.Sprintf("unknown field %q", field))
	}
	return value >= segment.Fields[i].Min && value <= segment.Fields[i].Max
}
