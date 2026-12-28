// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// planning_filters.go holds the filters the three statistics routes take and
// client-go's option structs have no field for: the planning attributes of an
// issue (its weight, epic, iteration, health and milestone timebox) and the
// filters under not[...], which count the issues a value does not match.

package issuestatistics

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// PlanningFilters are the filters every statistics input shares that client-go
// does not model. Each not_ field is a member of GitLab's not[...] hash.
type PlanningFilters struct {
	MilestoneID    string               `json:"milestone_id,omitempty"    jsonschema:"Filter by milestone state instead of title, not by a numeric ID: None for issues with no milestone, Any for issues with one, Upcoming for milestones due in the future, or Started for milestones open and started. Refused beside milestone"`
	Weight         toolutil.StringOrInt `json:"weight,omitempty"          tier:"premium"  jsonschema:"Filter by weight: a number (0 is a weight of its own), None for issues with no weight, or Any for issues with one"`
	EpicID         toolutil.StringOrInt `json:"epic_id,omitempty"         tier:"premium"  jsonschema:"Filter by epic: the epic's ID (its id, not its iid), None for issues in no epic, or Any for issues in one"`
	IterationID    toolutil.StringOrInt `json:"iteration_id,omitempty"    tier:"premium"  jsonschema:"Filter by iteration: an iteration's ID, None for issues in no iteration, Any for issues in one, or Current for the iterations running today, which needs the group or the project statistics. Refused beside iteration_title"`
	IterationTitle string               `json:"iteration_title,omitempty" tier:"premium"  jsonschema:"Filter by iteration title. An automatic cadence leaves its iterations untitled, so use iteration_id for those. Refused beside iteration_id"`
	HealthStatus   string               `json:"health_status,omitempty"   tier:"ultimate" jsonschema:"Filter by health status: on_track, needs_attention, at_risk, none for issues with no health status, or any for issues with one"`

	NotLabels           []string             `json:"not_labels,omitempty"            jsonschema:"Label names to exclude"`
	NotMilestone        string               `json:"not_milestone,omitempty"         jsonschema:"Milestone title to exclude. Refused beside not_milestone_id"`
	NotMilestoneID      string               `json:"not_milestone_id,omitempty"      jsonschema:"Milestone state to exclude: None, Any, Upcoming, or Started, not a numeric ID. Refused beside not_milestone"`
	NotIIDs             []int64              `json:"not_iids,omitempty"              jsonschema:"Issue internal IDs to exclude"`
	NotAuthorID         *int64               `json:"not_author_id,omitempty"         jsonschema:"Exclude issues authored by this user ID. Refused beside not_author_username"`
	NotAuthorUsername   string               `json:"not_author_username,omitempty"   jsonschema:"Exclude issues authored by this username. Refused beside not_author_id"`
	NotAssigneeID       *int64               `json:"not_assignee_id,omitempty"       jsonschema:"Exclude issues assigned to this user ID. Refused beside not_assignee_username"`
	NotAssigneeUsername []string             `json:"not_assignee_username,omitempty" jsonschema:"Exclude issues assigned to any of these usernames. An instance without a Premium or Ultimate license takes one. Refused beside not_assignee_id"`
	NotWeight           *int64               `json:"not_weight,omitempty"            tier:"premium" jsonschema:"Exclude issues with this weight, 0 or higher"`
	NotIterationID      toolutil.StringOrInt `json:"not_iteration_id,omitempty"      tier:"premium" jsonschema:"Exclude issues in this iteration: an iteration's ID, or Current for the iterations running today, which needs the group or the project statistics. Refused beside not_iteration_title"`
	NotIterationTitle   string               `json:"not_iteration_title,omitempty"   tier:"premium" jsonschema:"Exclude issues in the iteration of this title. Refused beside not_iteration_id"`
}

// planningParams are the filters of one call after [PlanningFilters.read] held
// the ones that take an ID or a word to what GitLab reads.
type planningParams struct {
	PlanningFilters
	weight, epicID, iterationID, notIterationID string
}

// iterationCurrent is the word GitLab reads as the iterations running today in
// the cadences of the group or the project the request names. The global route
// names neither, so it counts nothing for it
// (get_current_iteration, ee/app/finders/ee/issues_finder.rb).
const iterationCurrent = "Current"

// read refuses the filters GitLab answers with 400 or takes and does not
// apply, and returns the rest ready to send. milestone is the input's
// milestone title, and scoped whether the call names a group or a project.
func (f PlanningFilters) read(milestone string, scoped bool) (planningParams, error) {
	params := planningParams{PlanningFilters: f}
	for _, pair := range []struct {
		first, second string
		both          bool
	}{
		{"milestone", "milestone_id", milestone != "" && f.MilestoneID != ""},
		{"iteration_id", "iteration_title", f.IterationID != "" && f.IterationTitle != ""},
		{"not_milestone", "not_milestone_id", f.NotMilestone != "" && f.NotMilestoneID != ""},
		{"not_author_id", "not_author_username", f.NotAuthorID != nil && f.NotAuthorUsername != ""},
		{"not_assignee_id", "not_assignee_username", f.NotAssigneeID != nil && len(f.NotAssigneeUsername) > 0},
		{"not_iteration_id", "not_iteration_title", f.NotIterationID != "" && f.NotIterationTitle != ""},
	} {
		if pair.both {
			return planningParams{}, fmt.Errorf("%s and %s are mutually exclusive, so pass one of them", pair.first, pair.second)
		}
	}
	if f.NotWeight != nil && *f.NotWeight < 0 {
		return planningParams{}, fmt.Errorf("not_weight must be 0 or higher, got %d", *f.NotWeight)
	}
	for _, filter := range []struct {
		field  string
		value  toolutil.StringOrInt
		lowest int64
		words  []string
		hint   string
		dest   *string
	}{
		{"weight", f.Weight, 0, []string{toolutil.ApproverNone, toolutil.ApproverAny}, "", &params.weight},
		{"epic_id", f.EpicID, 1, []string{toolutil.ApproverNone, toolutil.ApproverAny}, "", &params.epicID},
		{"iteration_id", f.IterationID, 1, []string{toolutil.ApproverNone, toolutil.ApproverAny, iterationCurrent}, "", &params.iterationID},
		// GitLab takes None and Any here and matches them as an iteration's
		// ID, so they are refused with the filter that does what they say.
		{
			"not_iteration_id", f.NotIterationID, 1,
			[]string{iterationCurrent},
			"; to count the issues in an iteration or in none, pass iteration_id Any or None", &params.notIterationID,
		},
	} {
		read, ok := numberOrWord(filter.value, filter.lowest, filter.words)
		if !ok {
			last := len(filter.words) - 1
			accepted := strings.Join(append([]string{fmt.Sprintf("%d or higher", filter.lowest)}, filter.words[:last]...), ", ")
			return planningParams{}, fmt.Errorf("%s must be %s or %s, got %q%s", filter.field, accepted, filter.words[last], filter.value, filter.hint)
		}
		if read == iterationCurrent && !scoped {
			return planningParams{}, fmt.Errorf("%s Current is read against the cadences of a group or a project, and these statistics name neither: use issue.statistics_get_group or issue.statistics_get_project, or pass an iteration's ID", filter.field)
		}
		*filter.dest = read
	}
	return params, nil
}

// numberOrWord reads a filter GitLab takes as a number or as one of a few
// words: the digits of a number of at least lowest, or the word in GitLab's
// spelling whatever the caller's capitals. It reads a filter left out as
// empty, and reports whether the value is one of the two.
func numberOrWord(value toolutil.StringOrInt, lowest int64, words []string) (string, bool) {
	text := strings.TrimSpace(value.String())
	if text == "" {
		return "", true
	}
	for _, word := range words {
		if strings.EqualFold(text, word) {
			return word, true
		}
	}
	number, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return "", false
	}
	return strconv.FormatInt(number, 10), number >= lowest
}

// unmodeled returns the filters under the keys GitLab reads them by, each one
// client-go has no field for on any of the three routes.
func (p planningParams) unmodeled() toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"milestone_id":           p.MilestoneID,
		"weight":                 p.weight,
		"epic_id":                p.epicID,
		"iteration_id":           p.iterationID,
		"iteration_title":        p.IterationTitle,
		"health_status":          p.HealthStatus,
		"not[labels]":            p.NotLabels,
		"not[milestone]":         p.NotMilestone,
		"not[milestone_id]":      p.NotMilestoneID,
		"not[iids]":              p.NotIIDs,
		"not[author_id]":         p.NotAuthorID,
		"not[author_username]":   p.NotAuthorUsername,
		"not[assignee_id]":       p.NotAssigneeID,
		"not[assignee_username]": p.NotAssigneeUsername,
		"not[weight]":            p.NotWeight,
		"not[iteration_id]":      p.notIterationID,
		"not[iteration_title]":   p.NotIterationTitle,
	}
}
