// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The releases that several operations need.
const (
	needs182 = "Needs GitLab 18.2 or later."
	needs183 = "Needs GitLab 18.3 or later."
	needs185 = "Needs GitLab 18.5 or later."
)

// releases says which GitLab an operation needs, for the ones a release after
// 18.0 brought. Each figure is the oldest release whose GraphQL reference has
// everything the operation's document names once the selections [readServed]
// gives up are out of it. The two of the templates are later than that by one:
// GitLab 19.0 has them behind a feature flag that is off.
//
// The usage of an action and the hint of a refusal say it in these words, so
// neither can name another release than the other.
var releases = map[string]string{
	opFrameworkList:        "Needs GitLab 18.3 or later, and 18.6 for the total count.",
	opFrameworkListProject: "Needs GitLab 18.3 or later, and 18.6 for the total count.",
	opFrameworkGet:         "Needs GitLab 18.5 or later, and 19.0 for the security policies.",
	opFrameworkCreate:      needs183,
	opFrameworkUpdate:      needs183,
	opTemplateList:         "Needs GitLab 19.1 or later.",
	opCreateFromTemplate:   "Needs GitLab 19.1 or later.",
	opRequirementCreate:    needs185,
	opRequirementUpdate:    needs185,
	opControlCreate:        needs185,
	opControlUpdate:        needs185,
	opViolationList:        "Needs GitLab 18.2 or later, and 18.7 to filter.",
	opViolationGet:         needs182,
	opViolationUpdate:      needs182,
	opIssueLink:            needs183,
	opIssueUnlink:          needs183,
	opStatusListProject:    "Needs GitLab 18.0 or later, and 18.1 to filter or order.",
	opControlStatusList:    needs182,
	opCoverageGet:          needs182,
}

// oldestRelease is what an operation [releases] does not hold needs.
const oldestRelease = "Needs GitLab 18.0 or later."

// notServedCodes are the codes GitLab's GraphQL validation gives a name it
// does not have: a field, an argument, and a type, which it reports of a
// variable declared with it by a code of its own. The documents of this
// package are held to the schema of a newer release, so one of these means
// that this release is older than what the document names.
var notServedCodes = []string{"undefinedField", "argumentNotAccepted", "undefinedType", "variableRequiresValidType"}

// refusalHint is the hint of a refusal: the one the caller gives, unless
// GitLab refused the document for a name this release does not have. It
// judges the document before it looks at the role, the path or the ID that
// hint is about, so none of them is what to check then.
func refusalHint(op, hint string, said []toolutil.GraphQLError) string {
	if !slices.ContainsFunc(said, func(e toolutil.GraphQLError) bool {
		return slices.Contains(notServedCodes, e.Extensions.Code)
	}) {
		return hint
	}
	needs, later := releases[op]
	if !later {
		needs = oldestRelease
	}
	// The error goes on after the hint, so the sentence closes there.
	return "this GitLab release does not have everything the request names, whatever the role and the IDs are. " + strings.TrimSuffix(needs, ".")
}
