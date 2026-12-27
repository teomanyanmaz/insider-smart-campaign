package llm

import (
	"reflect"
	"slices"

	"insider-campaign/internal/campaign"
)

// group is one description of who gets the message.
type group struct {
	at         span
	conditions []condition
	everyone   bool
}

// equal ignores "all" next to conditions: "all customers in İzmir" are the
// same people as "customers in İzmir".
func (g group) equal(other group) bool {
	same := func(a, b condition) bool {
		return a.Field == b.Field && a.Op == b.Op && reflect.DeepEqual(a.Value, b.Value)
	}
	return slices.EqualFunc(g.conditions, other.conditions, same)
}

// addGroup remembers who the sentence is about, and notices when that is
// someone else than before. Combining the two would only reach users who are in
// both groups.
func (r *reader) addGroup(s *sentence) {
	text := r.folded[s.start:s.end]
	// Every item below "Hedef kitle:" is about the same group.
	inList := r.inAudienceList && listItem.MatchString(text)
	r.inAudienceList = inList || audienceHeading.MatchString(text)

	recipients := r.recipients(s)
	found := r.groupsIn(s, recipients)
	if len(found) == 0 {
		return
	}
	if slices.ContainsFunc(found, func(g group) bool { return !g.equal(found[0]) }) {
		r.separate = true
	}
	if len(r.groups) > 0 {
		// "İzmir'dekiler hariç" only takes people out.
		onlyExcludes := !slices.ContainsFunc(found, func(g group) bool {
			return g.everyone || slices.ContainsFunc(g.conditions, func(c condition) bool { return !c.except })
		})
		sameGroup := goesOn.MatchString(text) || onlyThem.MatchString(text) && !ownMessage.MatchString(text)
		aboutOthers := (s.hasNoun || len(recipients) > 0) && !inList && !onlyExcludes && !sameGroup
		if startsWithOr.MatchString(text) || aboutOthers && !found[0].equal(r.groups[0]) {
			r.separate = true
		}
	}
	r.groups = append(r.groups, found...)
}

// recipients are the words for who gets the message: "müşterilere",
// "İzmir'dekileri", "customers".
func (r *reader) recipients(s *sentence) []span {
	var all []span
	for _, at := range word.FindAllStringIndex(r.folded[s.start:s.end], -1) {
		w := span{s.start + at[0], s.start + at[1]}
		name := r.folded[w.start:w.end]
		if !s.turkish {
			if englishNoun.MatchString(name) && !s.excludes(w) {
				all = append(all, w)
			}
			continue
		}
		receives := turkishRecipient.MatchString(name) || turkishPeople.MatchString(name) && turkishFor.MatchString(r.folded[w.end:s.end])
		person := isNoun(name) || turkishTo.MatchString(name) && !isOrdinary(name) ||
			slices.ContainsFunc(s.conditions, func(c condition) bool { return c.at.contains(w) })
		if receives && person && !s.excludes(w) {
			all = append(all, w)
		}
	}
	return all
}

// excludes reports whether a word is part of "except those in İzmir".
func (s *sentence) excludes(w span) bool {
	return slices.ContainsFunc(s.conditions, func(c condition) bool { return c.except && c.at.contains(w) })
}

// groupsIn gives each recipient the conditions that describe it. Those come
// before the word in Turkish and after it in English.
func (r *reader) groupsIn(s *sentence, recipients []span) []group {
	groups := make([]group, max(len(recipients), 1))
	owner := func(at span) *group {
		if i := slices.IndexFunc(recipients, at.contains); i >= 0 {
			return &groups[i]
		}
		if s.turkish {
			if i := slices.IndexFunc(recipients, func(w span) bool { return w.start >= at.end }); i >= 0 {
				return &groups[i]
			}
			return &groups[len(groups)-1]
		}
		last := 0
		for i, w := range recipients {
			if w.end <= at.start {
				last = i
			}
		}
		return &groups[last]
	}
	include := func(g *group, at span) {
		if g.at == (span{}) {
			g.at = at
		}
		g.at = g.at.join(at)
	}
	for _, all := range s.everyone {
		// "Not all customers" is already reported.
		if !slices.ContainsFunc(s.reports, func(u unsupported) bool { return u.at.contains(all) }) {
			g := owner(all)
			g.everyone = true
			include(g, all)
		}
	}
	for _, c := range s.conditions {
		g := owner(c.at)
		g.conditions = append(g.conditions, c)
		include(g, c.at)
	}
	for _, w := range s.windows {
		if g := owner(w.span); w.used && g.at != (span{}) {
			include(g, w.span)
		}
	}

	var found []group
	for i, g := range groups {
		if g.at == (span{}) {
			continue
		}
		start := g.at.start
		if len(recipients) > 0 {
			start = min(start, recipients[i].start)
		}
		// "Everyone, only those in İzmir" is one group. With its own discount or
		// channel it is a second one.
		if n := len(found); n > 0 && onlyBefore.MatchString(r.folded[s.start:start]) && !ownMessage.MatchString(r.folded[start:s.end]) {
			found[n-1].conditions = append(found[n-1].conditions, g.conditions...)
			found[n-1].at = found[n-1].at.join(g.at)
			continue
		}
		found = append(found, g)
	}
	return found
}

// combineGroups turns the groups into the conditions of the rule, or reports
// them when they are not the same people.
func (r *reader) combineGroups() {
	for _, g := range r.groups {
		if r.separate {
			r.reports = append(r.reports, unsupported{Reason: campaign.ReasonSeparateGroups, at: g.at})
			continue
		}
		for _, c := range g.conditions {
			r.addCondition(c)
		}
	}
}
