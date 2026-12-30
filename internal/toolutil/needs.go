// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// What a field, a member or a value needs of the instance beside a tier: the
// values the `build:` tag takes and [ActionRoute.MemberNeeds] may hold, and
// what [TierPrunedFields] and [ActionRoute.TierPruned] hold for each.
// "premium" and "ultimate" are the tiers they hold for the others.
const (
	// NeedsEnterpriseBuild is something every Enterprise Edition build has,
	// GitLab.com's among them, and no license is needed for.
	NeedsEnterpriseBuild = "ee"
	// NeedsRegistrationFeatures is a Premium or Ultimate feature that a
	// self-managed Enterprise Edition gives without a license too, once an
	// administrator turns registration features on (the *_WITH_USAGE_PING lists
	// of ee/app/models/gitlab_subscriptions/features.rb). Nothing the server
	// reads says whether one did, so that build is offered it and the
	// description states the condition. GitLab asks for it of a project or a
	// group, whose plan GitLab.com reads besides, so a free one has it not.
	NeedsRegistrationFeatures = "registration"
	// NeedsInstanceRegistrationFeatures is such a feature GitLab asks for of
	// the instance and never of a project or a group, which GitLab.com has at
	// every tier.
	NeedsInstanceRegistrationFeatures = "instance-registration"
	// NeedsGitLabDotCom is something GitLab gives GitLab.com and no other
	// instance, whatever its license (Gitlab::Saas).
	NeedsGitLabDotCom = "gitlab.com"
	// NeedsGitLabDotComUltimate is one of those that needs Ultimate there.
	NeedsGitLabDotComUltimate = "gitlab.com-ultimate"
)

// ServesNeed reports whether an instance at tier, running build, serves what
// asks for needs, spelled as in [ActionRoute.TierPruned]: a tier, or one of the
// needs above.
func ServesNeed(needs string, tier edition.Tier, build edition.Build) bool {
	build = build.Serving(tier, false)
	switch needs {
	case NeedsEnterpriseBuild, NeedsInstanceRegistrationFeatures:
		return build.IsEnterprise()
	case NeedsRegistrationFeatures:
		return tier >= edition.Premium || build == edition.BuildEnterprise
	case NeedsGitLabDotCom:
		return build == edition.BuildGitLabDotCom
	case NeedsGitLabDotComUltimate:
		return build == edition.BuildGitLabDotCom && tier >= edition.Ultimate
	default:
		return edition.TierFromEdition(needs) <= tier
	}
}

// RegistrationFeaturesNeed says what [NeedsRegistrationFeatures] asks for, for
// the sentence of a hint or a description that names it.
const RegistrationFeaturesNeed = "Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on"

// registrationCondition is what the usage and the description of an action say
// of [NeedsRegistrationFeatures].
const registrationCondition = "Needs " + RegistrationFeaturesNeed + "."

// AsRegistrationFeature returns spec as the paid action it is, open as well to
// a self-managed Enterprise Edition whose administrator turned registration
// features on ([ActionSpec.RegistrationFeatures]), with that condition in its
// usage and, ahead of what it returns, in its individual tool's description.
// without, when there is something to add, is the sentence that says what
// GitLab does where the condition is not met.
func (spec ActionSpec) AsRegistrationFeature(without string) ActionSpec {
	spec.Edition, spec.RegistrationFeatures = "premium", true
	condition := strings.TrimSpace(registrationCondition + " " + without)
	spec.Usage = strings.TrimSpace(spec.Usage + " " + condition)
	what, returns, found := strings.Cut(spec.IndividualTool.Description, " Returns:")
	spec.IndividualTool.Description = strings.TrimSpace(what + " " + condition)
	if found {
		spec.IndividualTool.Description += " Returns:" + returns
	}
	return spec
}

// TierRequired names what an action, a field or a value needs, as its spec, its
// tag or its route spells it, the way every refusal names it: "GitLab Premium
// or Ultimate", "GitLab Ultimate", "GitLab Enterprise Edition", or the
// condition the need stands for.
func TierRequired(needs string) string {
	switch needs {
	case NeedsEnterpriseBuild:
		return "GitLab Enterprise Edition"
	case NeedsRegistrationFeatures, NeedsInstanceRegistrationFeatures:
		return "GitLab Premium or Ultimate, or a self-managed Enterprise Edition with registration features turned on"
	case NeedsGitLabDotCom:
		return "GitLab.com"
	case NeedsGitLabDotComUltimate:
		return "GitLab.com with GitLab Ultimate"
	}
	if edition.TierFromEdition(needs) == edition.Ultimate {
		return "GitLab Ultimate"
	}
	return "GitLab Premium or Ultimate"
}

// needCause is what stands between an instance and something it is not served.
type needCause int

// The causes, in the order a refusal gives them.
const (
	causeTier needCause = iota
	causeRegistration
	causeBuild
	causeNotGitLabDotCom
)

// causeOf returns why an instance served as served is not served what asks for
// needs. known is false when nothing told the caller what the session was built
// for: a need of GitLab.com alone is then the one that says so by itself.
func causeOf(needs string, served edition.Served, known bool) needCause {
	onGitLabDotCom := served.Build == edition.BuildGitLabDotCom
	switch needs {
	case NeedsEnterpriseBuild:
		return causeBuild
	case NeedsRegistrationFeatures, NeedsInstanceRegistrationFeatures:
		if onGitLabDotCom {
			return causeTier
		}
		return causeRegistration
	case NeedsGitLabDotCom:
		return causeNotGitLabDotCom
	case NeedsGitLabDotComUltimate:
		if onGitLabDotCom || !known {
			return causeTier
		}
		return causeNotGitLabDotCom
	default:
		return causeTier
	}
}

// NeedsRefusal says why an instance served as served is not served what asks
// for needs, one or more of them, and what changes it: a clause for each cause,
// the way out of each, and whether the tier alone decides.
//
// A Community Edition instance is told one way out of its build, the one that
// covers everything asked for: a license for a tier covers registration
// features too, and those the build alone.
//
// names is what asks for each need, in the order of needs, and is read only
// where more than one cause is left, so a caller that asks for one need gives
// nil. Each clause that speaks of what is refused then names it, and each way
// out opens with the names it is for, since "it" would read as everything the
// call gave.
func NeedsRefusal(needs, names []string, served edition.Served, known bool) (clauses, waysOut []string, tierAlone bool) {
	asked := map[needCause][]int{}
	for i, need := range needs {
		cause := causeOf(need, served, known)
		asked[cause] = append(asked[cause], i)
	}
	tierAlone = asked[causeTier] != nil && len(asked) == 1 && served.Build != edition.BuildCommunity
	if asked[causeRegistration] != nil {
		coverCause(asked, causeRegistration, causeBuild)
	}
	if asked[causeTier] != nil && served.Build == edition.BuildCommunity {
		coverCause(asked, causeTier, causeRegistration)
		coverCause(asked, causeTier, causeBuild)
	}
	for _, cause := range slices.Sorted(maps.Keys(asked)) {
		pronoun := pronounFor(len(asked[cause]))
		subject, opening := pronoun, ""
		if len(asked) > 1 {
			subject = quotedNames(names, asked[cause])
			opening = "For " + subject + ": "
		}
		clause, wayOut := causeWords(cause, served, known, subject, pronoun)
		clauses, waysOut = append(clauses, clause), append(waysOut, opening+wayOut)
	}
	return clauses, waysOut, tierAlone
}

// coverCause puts what one cause withholds under another whose way out covers
// it too, in the order the call asked.
func coverCause(asked map[needCause][]int, by, covered needCause) {
	asked[by] = append(asked[by], asked[covered]...)
	slices.Sort(asked[by])
	delete(asked, covered)
}

// quotedNames writes the names at positions quoted, for a sentence.
func quotedNames(names []string, positions []int) string {
	quoted := make([]string, len(positions))
	for i, position := range positions {
		quoted[i] = strconv.Quote(names[position])
	}
	return strings.Join(quoted, " and ")
}

// pronounFor is what stands for count things a refusal has already named.
func pronounFor(count int) string {
	if count > 1 {
		return "them"
	}
	return "it"
}

// causeWords are the clause and the way out of one cause. subject is what is
// refused as the clause speaks of it, and pronoun as the way out does.
func causeWords(cause needCause, served edition.Served, known bool, subject, pronoun string) (clause, wayOut string) {
	switch cause {
	case causeNotGitLabDotCom:
		return "this instance is not GitLab.com", "GitLab serves " + pronoun + " on GitLab.com alone, so nothing the operator changes gives " + pronoun + " to this instance."
	case causeRegistration:
		if served.Build == edition.BuildCommunity {
			return SessionBuildClause(served.Build, subject), "GitLab Enterprise Edition has " + pronoun + " with a Premium or Ultimate license, or without one once an administrator turns on registration features."
		}
		return SessionBuildClause(served.Build, subject), BuildWayOut(served.Build, pronoun)
	case causeBuild:
		return SessionBuildClause(served.Build, subject), BuildWayOut(served.Build, pronoun)
	}
	if !known {
		return "this session's tier does not serve " + subject, "If the instance is licensed for " + pronoun + ", ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier."
	}
	return SessionTierClause(served), TierWayOut(served, pronoun)
}
