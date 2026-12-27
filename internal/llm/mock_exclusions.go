package llm

import (
	"regexp"
	"slices"

	"insider-campaign/internal/campaign"
)

// refusal is a "don't send SMS to ..." that covers people.
type refusal struct {
	span
	on side
}

// covered is the part of the sentence that a phrase on one side is about. In
// Turkish it starts after the last "send": "X'e gönder, Y'ye gönderme".
func (r *reader) covered(s *sentence, at span, on side) span {
	switch on {
	case sideAfter:
		return span{at.end, s.end}
	case sideBoth:
		return s.span
	}
	start := s.start
	for _, sent := range turkishSend.FindAllIndex(r.free[s.start:at.start], -1) {
		start = s.start + sent[1]
	}
	return span{start, at.start}
}

// readRefusals separates "don't use this channel" from "don't send to them".
func (r *reader) readRefusals(s *sentence, cities []cityCondition) {
	for _, m := range r.takeAll(refusedTurkish, s.span) {
		covered := r.covered(s, m.span, sideBefore)
		// "Müşterilere SMS gönderme, email gönder" only changes the channel.
		if !otherInstead.MatchString(r.folded[m.end:s.end]) && r.namesPeople(s, covered, cities) {
			s.refusals = append(s.refusals, refusal{m.span, sideBefore})
		} else {
			r.refused = append(r.refused, m)
		}
	}
	for _, m := range r.takeAll(refusedEnglish, s.span) {
		m = r.withSecondChannel(s, m)
		covered := r.covered(s, m.span, sideAfter)
		switch {
		case whoBefore.MatchString(r.folded[s.start:m.start]):
			s.report(m.span, campaign.ReasonNotUnderstood)
		case r.namesPeople(s, covered, cities):
			s.refusals = append(s.refusals, refusal{m.span, sideAfter})
		default:
			r.refused = append(r.refused, m)
		}
	}
}

// withSecondChannel adds the "and email" that ends a refusal.
func (r *reader) withSecondChannel(s *sentence, m match) match {
	if at := andRefused.FindStringSubmatchIndex(r.folded[m.end:s.end]); at != nil {
		end := m.end + at[3]
		m.text += r.folded[m.end:end]
		m.end = end
		r.use(m.span)
	}
	return m
}

// useRefusals picks SMS when the brief only says "no email", because the default
// would be the channel it refused. With both refused there is nothing to pick.
func (r *reader) useRefusals() {
	refuses := func(name *regexp.Regexp) bool {
		return slices.ContainsFunc(r.refused, func(m match) bool { return name.MatchString(m.text) })
	}
	if len(r.channels) > 0 || !refuses(emailName) {
		return
	}
	if !refuses(smsName) {
		r.channels = []campaign.Channel{campaign.ChannelSMS}
		return
	}
	for _, m := range r.refused {
		r.reports = append(r.reports, unsupported{Reason: campaign.ReasonChannel, at: m.span})
	}
}

func (r *reader) namesPeople(s *sentence, in span, cities []cityCondition) bool {
	for _, at := range word.FindAllStringIndex(r.folded[in.start:in.end], -1) {
		w := r.folded[in.start+at[0] : in.start+at[1]]
		if isNoun(w) || turkishTo.MatchString(w) && !isOrdinary(w) {
			return true
		}
	}
	return slices.ContainsFunc(s.actions, func(a *action) bool { return in.contains(a.span) }) ||
		slices.ContainsFunc(s.numbers, func(n numberCondition) bool { return in.contains(n.span) }) ||
		slices.ContainsFunc(cities, func(c cityCondition) bool { return in.contains(c.span) }) ||
		slices.ContainsFunc(s.everyone, in.contains)
}

// exclude reports a negative phrase together with what it covers, and removes
// those conditions. It returns false if it covers nothing about the audience.
func (r *reader) exclude(s *sentence, phrase, covered span) bool {
	at, found := phrase, false
	for _, all := range s.everyone {
		if covered.contains(all) {
			at, found = at.join(all), true
		}
	}
	s.conditions = slices.DeleteFunc(s.conditions, func(c condition) bool {
		if !covered.contains(c.at) {
			return false
		}
		at, found = at.join(c.at), true
		return true
	})
	if !found {
		return false
	}
	for _, w := range s.windows {
		if covered.contains(w.span) {
			at = at.join(w.span)
		}
	}
	r.use(phrase)
	s.report(at, campaign.ReasonNotUnderstood)
	return true
}

// readExclusions reports what a negative word covers, instead of using it as a
// condition.
func (r *reader) readExclusions(s *sentence, cities []cityCondition) {
	always := func(at, covered span) {
		if !r.exclude(s, at, covered) {
			r.use(at)
			s.report(at, campaign.ReasonNotUnderstood)
		}
	}
	for _, refused := range s.refusals {
		always(refused.span, r.covered(s, refused.span, refused.on))
	}
	// "Except those in İzmir who ordered last week" can't be a rule, because
	// users would have to match neither or only one of the two.
	for _, c := range cities {
		if c.except && r.exclude(s, c.span, r.covered(s, c.span, c.on)) {
			s.conditions = slices.DeleteFunc(s.conditions, func(other condition) bool { return other.at == c.span })
		}
	}
	for _, e := range exclusions {
		for _, re := range e.list {
			for _, m := range r.find(re, s.span) {
				covered := r.covered(s, m.span, e.side)
				if e.clear {
					always(m.span, covered)
				} else {
					r.exclude(s, m.span, covered)
				}
			}
		}
	}
	for _, m := range r.find(negativeVerb, s.span) {
		for _, c := range slices.Clone(s.conditions) {
			if r.onlySpace(c.at.end, m.start) {
				r.exclude(s, m.span, c.at)
			}
		}
	}
}
