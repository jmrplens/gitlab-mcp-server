// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package join

import (
	"fmt"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
)

// offerings reads an assignable's assignable_when into the table: each
// condition with the boundaries it applies at, every boundary of the
// assignable when GitLab names none. A condition finegrained does not name,
// and a boundary GitLab does not know or the assignable is not granted at,
// are findings rather than conditions dropped, so a release that adds one is
// seen before a reader is told a permission is offered to anyone.
func (j *joiner) offerings(assignable *apilive.Assignable, boundaries finegrained.Boundary) []finegrained.Offering {
	var out []finegrained.Offering
	for _, declared := range assignable.AssignableWhen {
		condition, known := finegrained.ParseCondition(declared.Condition)
		if !known {
			j.findings = append(j.findings, fmt.Sprintf(
				"the assignable %s is offered under the condition %q, which finegrained.Condition does not name; add it there and its words to cmd/internal/grantwords",
				assignable.Name, declared.Condition,
			))
			continue
		}
		at := boundaries
		if len(declared.Boundaries) > 0 {
			at = j.conditionBoundaries(assignable, declared, boundaries)
		}
		if at != 0 {
			out = append(out, finegrained.Offering{Condition: condition, At: at})
		}
	}
	return out
}

// conditionBoundaries reads the boundaries one condition of an assignable
// applies at, each of which GitLab validates to be one the assignable is
// granted at.
func (j *joiner) conditionBoundaries(assignable *apilive.Assignable, declared apilive.AssignableCondition, boundaries finegrained.Boundary) finegrained.Boundary {
	var at finegrained.Boundary
	for _, name := range declared.Boundaries {
		boundary, known := finegrained.ParseBoundary(name)
		if !known || boundary&boundaries == 0 {
			j.findings = append(j.findings, fmt.Sprintf(
				"the assignable %s is offered under the condition %s at the boundary %q, which is not one it is granted at",
				assignable.Name, declared.Condition, name,
			))
			continue
		}
		at |= boundary
	}
	return at
}

// namedAssignables says, per raw permission, which assignable a grant names
// it by: one more than its index in assignables, the first a token can be
// granted that expands to it as the record reads it, or 0 when there is none.
func namedAssignables(permissions []string, granular *apilive.Granular, assignables []finegrained.Assignable) []uint16 {
	index := make(map[string]uint16, len(assignables))
	for i := range assignables {
		if _, seen := index[assignables[i].Name]; !seen {
			index[assignables[i].Name] = uint16(i + 1)
		}
	}
	out := make([]uint16, len(permissions))
	for i, name := range permissions {
		out[i] = index[granular.RawToAssignable[name].FirstAvailable]
	}
	return out
}
