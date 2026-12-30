// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"regexp"
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
)

// buildMarkFinding is a declaration about what an action needs that takes the
// build of GitLab for its license, or the reverse (ADR-0028).
type buildMarkFinding struct {
	Action  string `json:"action"`
	Problem string `json:"problem"`
}

// enterpriseMountReason matches a rationale that rests on where GitLab mounts
// a route: in its Enterprise Edition code, or absent from Community Edition.
// That says which build has the route and nothing about a license.
var enterpriseMountReason = regexp.MustCompile(`(?i)\b404 on (GitLab [0-9.]+ )?CE\b|\bEE codebase\b|\bee/lib/`)

// checkBuildMarks holds the exceptions of [acceptedTierExceptions] to the
// EnterpriseBuildOnly marks of the actions, in the three ways the two
// can disagree:
//
//   - a paid exception whose rationale is that Community Edition does not have
//     the route has to name what asks for the license, since every Enterprise
//     Edition build has the route without one and eleven actions were Premium
//     for that reason alone;
//   - a Free exception with that rationale has to be of an action the mark
//     says it of, since without it Community Edition is offered the action;
//   - a marked action may not be graded as paid, since it needs no license.
//
// What it cannot see is a route GitLab mounts from ee/ that no exception speaks
// of, since the live record does not say which file mounts a route. An exception
// of an action the catalog does not hold is stale rather than wrong, and is
// passed over.
func checkBuildMarks(actions []actioncatalog.Action, exceptions map[string]tierException) []buildMarkFinding {
	marked := make(map[string]bool, len(actions))
	for _, action := range actions {
		marked[string(action.ID)] = action.EnterpriseBuildOnly
	}
	var findings []buildMarkFinding
	for id, exception := range exceptions {
		if _, served := marked[id]; !served {
			continue
		}
		mounted := enterpriseMountReason.MatchString(exception.reason)
		switch paid := exception.tier > tierFree; {
		case paid && marked[id]:
			findings = append(findings, buildMarkFinding{id, "marked EnterpriseBuildOnly, which needs no license, and graded " + exception.tier.String()})
		case paid && mounted && exception.license == "":
			findings = append(findings, buildMarkFinding{id, "graded " + exception.tier.String() +
				" because only Enterprise Edition mounts it, and nothing names what asks for the license: mark it EnterpriseBuildOnly, or name it in the exception's license"})
		case !paid && mounted && !marked[id]:
			findings = append(findings, buildMarkFinding{id, "graded free with a rationale that only Enterprise Edition mounts it, and not marked EnterpriseBuildOnly"})
		}
	}
	slices.SortFunc(findings, func(a, b buildMarkFinding) int { return strings.Compare(a.Action, b.Action) })
	return findings
}
