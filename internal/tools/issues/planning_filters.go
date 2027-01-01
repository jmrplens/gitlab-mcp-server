// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// planning_filters.go holds the filters of the three issue lists that read the
// planning attributes of an issue: its milestone's state, its epic, weight,
// iteration and health, and the ones that leave issues out by them.

package issues

import (
	"fmt"
	"strconv"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// PlanningFilters are the planning filters the project, the group and the
// global issue list share. Each not_ field is a member of GitLab's not[...]
// hash.
type PlanningFilters struct {
	MilestoneID       string               `json:"milestone_id,omitempty"        jsonschema:"Filter by milestone state instead of title, not by a numeric ID: None for issues with no milestone, Any for issues with one, Upcoming for milestones due in the future, or Started for milestones open and started. Refused beside milestone"`
	NotMilestoneID    string               `json:"not_milestone_id,omitempty"    jsonschema:"Milestone state to exclude: None, Any, Upcoming, or Started, not a numeric ID. Refused beside not_milestone"`
	NotIIDs           []int64              `json:"not_iids,omitempty"            jsonschema:"Issue internal IDs to exclude"`
	ClosedByID        *int64               `json:"closed_by_id,omitempty"        jsonschema:"Filter by the user ID that closed the issue"`
	Weight            toolutil.StringOrInt `json:"weight,omitempty"              tier:"premium"  jsonschema:"Filter by weight: a number (0 is a weight of its own), None for issues with no weight, or Any for issues with one"`
	NotWeight         *int64               `json:"not_weight,omitempty"          tier:"premium"  jsonschema:"Exclude issues with this weight, 0 or higher"`
	EpicID            toolutil.StringOrInt `json:"epic_id,omitempty"             tier:"premium"  jsonschema:"Filter by epic: the epic's ID (its id, not its iid), None for issues in no epic, or Any for issues in one"`
	IterationID       toolutil.StringOrInt `json:"iteration_id,omitempty"        tier:"premium"  jsonschema:"Filter by iteration: an iteration's ID, None for issues in no iteration, Any for issues in one, or Current for the iterations running today, which needs the group's or the project's list. Refused beside iteration_title"`
	IterationTitle    string               `json:"iteration_title,omitempty"     tier:"premium"  jsonschema:"Filter by iteration title. An automatic cadence leaves its iterations untitled, so use iteration_id for those. Refused beside iteration_id"`
	NotIterationID    toolutil.StringOrInt `json:"not_iteration_id,omitempty"    tier:"premium"  jsonschema:"Exclude issues in this iteration: an iteration's ID, or Current for the iterations running today, which needs the group's or the project's list. Refused beside not_iteration_title"`
	NotIterationTitle string               `json:"not_iteration_title,omitempty" tier:"premium"  jsonschema:"Exclude issues in the iteration of this title. Refused beside not_iteration_id"`
	HealthStatus      string               `json:"health_status,omitempty"       tier:"ultimate" jsonschema:"Filter by health status: on_track, needs_attention, at_risk, none for issues with no health status, or any for issues with one"`
}

// planningOptions are the filters of one call that take a number or a word, as
// client-go types them. Its constructors panic on a word GitLab does not list,
// so [PlanningFilters.read] holds each value to GitLab's before it calls them.
type planningOptions struct {
	weight         *gl.WeightValue
	epicID         *gl.EpicIDValue
	iterationID    *int64
	iterationWord  gl.RequestOptionFunc
	notIterationID *gl.IterationIDValue
}

// listedBeside are the filters a list input declares of its own that GitLab
// refuses beside one of [PlanningFilters].
type listedBeside struct {
	milestone, notMilestone string
}

// read refuses the filters GitLab answers with 400 or takes and does not
// apply, and returns the rest as client-go types them. scoped is whether the
// list names a group or a project.
func (f PlanningFilters) read(beside listedBeside, scoped bool) (planningOptions, error) {
	for _, pair := range []struct {
		first, second string
		both          bool
	}{
		{"milestone", "milestone_id", beside.milestone != "" && f.MilestoneID != ""},
		{"not_milestone", "not_milestone_id", beside.notMilestone != "" && f.NotMilestoneID != ""},
		{"iteration_id", "iteration_title", f.IterationID != "" && f.IterationTitle != ""},
		{"not_iteration_id", "not_iteration_title", f.NotIterationID != "" && f.NotIterationTitle != ""},
	} {
		if pair.both {
			return planningOptions{}, fmt.Errorf("%s and %s are mutually exclusive, so pass one of them", pair.first, pair.second)
		}
	}
	if f.NotWeight != nil && *f.NotWeight < 0 {
		return planningOptions{}, fmt.Errorf("not_weight must be 0 or higher, got %d", *f.NotWeight)
	}
	noneOrAny := []string{string(gl.FilterWildcardNone), string(gl.FilterWildcardAny)}
	weight, ok := toolutil.NumberOrWord(f.Weight, 0, noneOrAny)
	if !ok {
		return planningOptions{}, fmt.Errorf("weight must be 0 or higher, None or Any, got %q", f.Weight)
	}
	epicID, ok := toolutil.NumberOrWord(f.EpicID, 1, noneOrAny)
	if !ok {
		return planningOptions{}, fmt.Errorf("epic_id must be 1 or higher, None or Any, got %q", f.EpicID)
	}
	// A list that names neither a group nor a project reads Current only to
	// refuse it below, so what it refuses here does not offer the word.
	iterationTakes, notIterationTakes := "1 or higher, None, Any or Current", "1 or higher or Current"
	if !scoped {
		iterationTakes, notIterationTakes = "1 or higher, None or Any", "1 or higher"
	}
	current := string(gl.FilterWildcardCurrent)
	iterationID, ok := toolutil.NumberOrWord(f.IterationID, 1, append(noneOrAny, current))
	if !ok {
		return planningOptions{}, fmt.Errorf("iteration_id must be %s, got %q", iterationTakes, f.IterationID)
	}
	// GitLab takes None and Any here and matches them as an iteration's ID, so
	// they are refused with the filter that leaves out the issues they name.
	notIterationID, ok := toolutil.NumberOrWord(f.NotIterationID, 1, []string{current})
	if !ok {
		return planningOptions{}, fmt.Errorf("not_iteration_id must be %s, got %q", notIterationTakes, f.NotIterationID)
	}
	for _, iteration := range []struct{ field, value string }{
		{"iteration_id", iterationID},
		{"not_iteration_id", notIterationID},
	} {
		if iteration.value == current && !scoped {
			return planningOptions{}, fmt.Errorf("%s Current is read against the cadences of a group or a project, and this list names neither: use %s or %s, or pass an iteration's ID", iteration.field, actionIssueListGroup, actionIssueList)
		}
	}
	var options planningOptions
	options.iterationID, options.iterationWord = iterationFilter(iterationID)
	if weight != "" {
		options.weight = gl.Weight(numberOrWildcard(weight))
	}
	if epicID != "" {
		options.epicID = gl.EpicID(numberOrWildcard(epicID))
	}
	if notIterationID != "" {
		options.notIterationID = gl.IterationID(numberOrWildcard(notIterationID))
	}
	return options, nil
}

// iterationFilter sends an iteration_id [toolutil.NumberOrWord] accepted.
// client-go's three issue list options type it *int64, so an ID comes back as
// the pointer for the option, and None, Any and Current as a request option
// that writes the word into the query, the option struct's field left nil. A
// filter left out returns neither.
func iterationFilter(value string) (*int64, gl.RequestOptionFunc) {
	if value == "" {
		return nil, nil
	}
	if id, err := strconv.ParseInt(value, 10, 64); err == nil {
		return &id, nil
	}
	return nil, func(req *retryablehttp.Request) error {
		query := req.URL.Query()
		query.Set("iteration_id", value)
		req.URL.RawQuery = query.Encode()
		return nil
	}
}

// numberOrWildcard types a value [toolutil.NumberOrWord] accepted the way
// client-go's filter constructors take it.
func numberOrWildcard(text string) any {
	if number, err := strconv.ParseInt(text, 10, 64); err == nil {
		return number
	}
	return gl.FilterWildcardValue(text)
}
