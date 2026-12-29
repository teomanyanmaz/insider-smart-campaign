package llm

import (
	"regexp"
	"slices"

	"insider-campaign/internal/campaign"
)

var (
	peopleClause = patterns(`who|that|which`)[0]
	clauseWord   = regexp.MustCompile(`^\s+([a-z']+)`)
	// "Tell all customers that we have new products" is about the message. "Deal"
	// is left out, because it can be a verb: "that deal with us".
	saysMessage = regexp.MustCompile(`^\s+(?:(?:now|just|also|only|all|from|for|in)\s+)*` +
		`(?:we|our|you|your|they|their|this|these|it|the|an?|every|any|items?|products?|sales?|deals|offers|discounts?|coupons?|gifts|promo|promotions?|codes|newsletter|season)\b`)
	whoWeAre = regexp.MustCompile(`^\s+we\s+are\b`) // "Tell all customers who we are".
	// "Who have also ordered" goes on with a condition. "Only" would limit it to
	// something that a rule can't say.
	haveAlso = regexp.MustCompile(`^who\s+ha(?:ve|s|d)\s+(?:also|just|both)$`)
	// A description can go on after a condition: "who live in İzmir and write to
	// us". An instruction for the message says "them" there, not "us".
	goesOnAboutUsers = regexp.MustCompile(`(?:\band|,)\s+(?:(?:also|still|just|now|then)\s+)*(` +
		`(?:write|send|give|offer|thank|welcome|tell|let|keep|make|use|are|were|deal|` + channel + `)` +
		`(?:\s+(?:to|with|from|items?|products?|messages?|emails?|sms|offers|the|an?|our))*\s+us|` +
		`(?:keep|have)\s+(?:(?:our|the|any|an?)\s+)*(?:items?|products?))\b`)
)

// After these the sentence goes on with something else.
var clauseEnds = wordSet(`and or but if for about regarding announcing`)

// Words after "who" that say nothing about the users by themselves. Most of them
// lead to a condition: "who live in İzmir", "who just ordered yesterday".
var saysNothing = wordSet(`
	are is was were be been have has had live lives living located based in from our
	just also both either still now all the a an`)

// readClauses reports what follows "who", because words that are harmless in the
// rest of a brief describe the users there: "who write to us". Unknown words and
// conditions end it, because they are handled on their own.
func (r *reader) readClauses(s *sentence) {
	restRead := false
	for _, m := range r.find(peopleClause, s.span) {
		after := r.folded[m.end:s.end]
		if m.text == "who" && whoWeAre.MatchString(after) || m.text == "that" && saysMessage.MatchString(after) ||
			m.text != "who" && !r.followsPeople(s, m.start) {
			continue
		}
		described := m.span
		for at := m.end; ; {
			next := clauseWord.FindSubmatchIndex(r.free[at:s.end])
			if next == nil {
				break
			}
			name := string(r.free[at+next[2] : at+next[3]])
			if clauseEnds[name] || !isOrdinary(name) && !isNoun(name) {
				break
			}
			at += next[1]
			if !saysNothing[name] && !isNoun(name) {
				described.end = at
			}
		}
		if described != m.span {
			r.use(described)
			s.report(described, campaign.ReasonNotUnderstood)
		}
		if restRead {
			continue
		}
		restRead = true // Up to the end of the sentence, so once is enough.
		for _, more := range goesOnAboutUsers.FindAllStringSubmatchIndex(after, -1) {
			at := span{m.end + more[2], m.end + more[3]}
			r.use(at)
			s.report(at, campaign.ReasonNotUnderstood)
		}
	}
}

// followsPeople reports whether the text before a "that" is about the users. It
// can also be about the message: "our sale that is live".
func (r *reader) followsPeople(s *sentence, at int) bool {
	return endsWithPeople.MatchString(r.folded[s.start:at]) ||
		slices.ContainsFunc(s.conditions, func(c condition) bool { return r.onlySpace(c.at.end, at) }) ||
		slices.ContainsFunc(s.windows, func(w *window) bool { return r.onlySpace(w.end, at) })
}
