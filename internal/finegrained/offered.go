// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package finegrained

import "slices"

// Condition is a set of the conditions GitLab's token creation page asks
// before it offers an assignable permission (assignable_when, documented in
// doc/development/permissions/granular_access/assignable_permissions.md):
// each one bit, so the conditions that apply at one boundary, all of which
// must hold, are one value.
//
// They describe and never enforce. GitLab accepts the permission in a grant
// whatever the conditions, a token that already holds it keeps it, and the
// route's own checks are what refuse a caller who does not meet them, so
// nothing here reads a condition to decide a call: a person reading a
// requirement is told that the permission it names may be one they cannot
// grant.
type Condition uint8

// The four conditions GitLab knows, one bit each.
const (
	// ConditionAdmin is a user who can reach the Admin area, as an instance
	// administrator or through a custom admin role.
	ConditionAdmin Condition = 1 << iota
	// ConditionGitLabTeamMember is a GitLab team member.
	ConditionGitLabTeamMember
	// ConditionSaaS is an instance that is GitLab.com.
	ConditionSaaS
	// ConditionSelfManaged is an instance that is not GitLab.com.
	ConditionSelfManaged
)

// conditionNames spells each condition as GitLab's assignable_when does, in
// bit order.
var conditionNames = [...]string{"admin", "gitlab_team_member", "saas", "self_managed"}

// ParseCondition reads one condition as GitLab spells it, and reports false
// for anything else, so a condition a later release adds is seen rather than
// read as none.
func ParseCondition(name string) (Condition, bool) {
	for i, known := range conditionNames {
		if name == known {
			return Condition(1) << i, true
		}
	}
	return 0, false
}

// Names spells every condition in the set, in bit order.
func (c Condition) Names() []string {
	var names []string
	for i, name := range conditionNames {
		if c&(Condition(1)<<i) != 0 {
			names = append(names, name)
		}
	}
	return names
}

// Offering is one entry of an assignable's assignable_when: a condition and
// the boundaries it applies at. An entry GitLab declares with no boundaries
// applies at every boundary of the assignable, and is held with those.
type Offering struct {
	Condition Condition
	At        Boundary
}

// ConditionsAt is every condition GitLab asks before it offers the
// assignable at boundary, all of which must hold, or 0 when it offers it
// there to anyone.
func (a *Assignable) ConditionsAt(boundary Boundary) Condition {
	var conditions Condition
	for _, offering := range a.When {
		if offering.At&boundary != 0 {
			conditions |= offering.Condition
		}
	}
	return conditions
}

// Offer says that GitLab's token creation page offers one permission of a
// need at one of the need's boundaries only to a person, or on an instance,
// meeting every condition in When, spelled as GitLab's assignable_when
// spells them: admin, gitlab_team_member, saas or self_managed. A person who
// does not cannot grant it there; a token that already holds it is not
// affected.
type Offer struct {
	Permission string   `json:"permission"`
	At         string   `json:"at"`
	When       []string `json:"when"`
}

// OfferedOnly words the conditions of a group: for each of its permissions,
// in the words a grant names it by, and each boundary the group accepts, the
// conditions GitLab offers the permission there under. A permission no token
// can be granted, and a table that names no assignable per permission, offer
// nothing.
func (t *Table) OfferedOnly(group *Group) []Offer {
	var offers []Offer
	for _, perm := range group.Perms {
		assignable := t.namedAssignable(perm)
		if assignable == nil {
			continue
		}
		word := t.displayOf(perm)
		for _, name := range group.Any.Names() {
			boundary, _ := ParseBoundary(name)
			conditions := assignable.ConditionsAt(boundary)
			if conditions == 0 {
				continue
			}
			offer := Offer{Permission: word, At: name, When: conditions.Names()}
			if !slices.ContainsFunc(offers, func(other Offer) bool { return sameOffer(other, offer) }) {
				offers = append(offers, offer)
			}
		}
	}
	return offers
}

// namedAssignable is the assignable a grant names one raw permission by, nil
// when the table names none for it.
func (t *Table) namedAssignable(perm uint16) *Assignable {
	if int(perm) >= len(t.Named) || t.Named[perm] == 0 || int(t.Named[perm]) > len(t.Assignables) {
		return nil
	}
	return &t.Assignables[t.Named[perm]-1]
}

// sameOffer reports whether two offers word the same.
func sameOffer(a, b Offer) bool {
	return a.Permission == b.Permission && a.At == b.At && slices.Equal(a.When, b.When)
}
