// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// list_filters.go holds the filters of [List] that client-go's
// ListWorkItemsOptions has no field for. They go out on the document
// client-go builds, through [toolutil.SendWorkItemFilters].

package workitems

import (
	"errors"
	"fmt"
	"maps"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FilterInputs are the filters of the work item list that client-go has no
// field for: the ones the epic list shares, and the ones that say nothing
// about an epic.
type FilterInputs struct {
	NotParentIDs               []string `json:"not_parent_ids,omitempty" jsonschema:"Exclude items whose parent is one of these global IDs, each the full gid://gitlab/WorkItem/<id> form. Needs GitLab 18.3 or later"`
	ParentWildcardID           string   `json:"parent_wildcard_id,omitempty" jsonschema:"Filter by whether an item has a parent: ANY or NONE. Refused beside parent_ids. Needs GitLab 18.5 or later"`
	IncludeDescendantWorkItems *bool    `json:"include_descendant_work_items,omitempty" jsonschema:"With parent_ids, match the items at every level below each parent instead of its direct children only. Needs GitLab 18.3 or later"`

	WorkItemTypeIDs       []string `json:"work_item_type_ids,omitempty" jsonschema:"Filter by the global IDs of work item types, as issue.work_item_type_list returns them, a type the namespace defines included. Refused beside types. Needs GitLab 18.10 or later"`
	NotTypes              []string `json:"not_types,omitempty" jsonschema:"Exclude items of these types, IssueType enum values such as ISSUE or TASK"`
	NotWorkItemTypeIDs    []string `json:"not_work_item_type_ids,omitempty" jsonschema:"Exclude items of the types with these global IDs, as issue.work_item_type_list returns them. Refused beside not_types. Needs GitLab 18.10 or later"`
	NotReleaseTag         []string `json:"not_release_tag,omitempty" jsonschema:"Only items whose milestone belongs to a release other than the ones with these tags. An item with no milestone, or whose milestone belongs to no release, is left out too. For a project full_path: with a group it does not exclude the tags"`
	NotIterationID        []string `json:"not_iteration_id,omitempty" tier:"premium" jsonschema:"Exclude items in any of these iterations, each the full gid://gitlab/Iteration/<id> form"`
	NotIterationWildcard  string   `json:"not_iteration_wildcard_id,omitempty" tier:"premium" jsonschema:"CURRENT excludes the items of the current iteration. To leave out the items with no iteration send iteration_wildcard_id ANY instead, and NONE there to leave out the ones that have one. Refused beside not_iteration_id. Needs GitLab 18.3 or later"`
	Status                string   `json:"status,omitempty" tier:"premium" jsonschema:"Filter by one of the five default statuses: TODO, IN_PROGRESS, DONE, WONT_DO or DUPLICATE. For a status the namespace defines, send status_name"`
	StatusName            string   `json:"status_name,omitempty" tier:"premium" jsonschema:"Filter by a status by the name it has in the namespace, a custom one included. Refused beside status"`
	Progress              *Range   `json:"progress,omitempty" tier:"ultimate" jsonschema:"Filter objectives and key results by a range of progress, with at least one bound. Needs GitLab 19.7 or later"`
	VerificationStatus    string   `json:"verification_status,omitempty" tier:"ultimate" jsonschema:"Filter requirements by their verification status: PASSED, FAILED or MISSING. Only requirements come back"`
	IncludeArchived       *bool    `json:"include_archived,omitempty" jsonschema:"Include the items of archived projects. Read for a group full_path only: GitLab ignores it for a project. Needs GitLab 18.5 or later"`
	ExcludeProjects       *bool    `json:"exclude_projects,omitempty" jsonschema:"Leave out the items that belong to projects and keep the ones that belong to groups. Read for a group full_path only"`
	ExcludeGroupWorkItems *bool    `json:"exclude_group_work_items,omitempty" jsonschema:"Leave out the items that belong to groups, such as epics, and keep the ones that belong to projects. Read for a group full_path only. Needs GitLab 18.4 or later"`
	toolutil.WorkItemFilterInputs
}

// Range is a range of progress, in percent.
type Range struct {
	GreaterThanOrEqualTo *int64 `json:"greater_than_or_equal_to,omitempty" jsonschema:"Lowest progress to match, from 0 to 100"`
	LessThanOrEqualTo    *int64 `json:"less_than_or_equal_to,omitempty" jsonschema:"Highest progress to match, from 0 to 100"`
}

// check refuses a range with no bound, which matches nothing in particular,
// and one that no progress is in.
func (r *Range) check() error {
	if r == nil {
		return nil
	}
	if r.GreaterThanOrEqualTo == nil && r.LessThanOrEqualTo == nil {
		return errors.New("progress needs greater_than_or_equal_to, less_than_or_equal_to or both, each from 0 to 100")
	}
	for _, bound := range []*int64{r.GreaterThanOrEqualTo, r.LessThanOrEqualTo} {
		if bound != nil && (*bound < 0 || *bound > 100) {
			return fmt.Errorf("progress is a percentage, so each of its bounds is from 0 to 100, got %d", *bound)
		}
	}
	return nil
}

// iterationCurrent is the one wildcard GitLab negates.
const iterationCurrent = "CURRENT"

// checkNotIterationWildcard refuses the wildcards GitLab takes under the
// negation and does not apply. It reads ANY and NONE there as the ID of an
// iteration, which excludes nothing: every item comes back, with no error.
func checkNotIterationWildcard(wildcard string) error {
	if wildcard == "" || wildcard == iterationCurrent {
		return nil
	}
	return fmt.Errorf("not_iteration_wildcard_id takes %s alone, got %s: send iteration_wildcard_id ANY to leave out the items with no iteration, or iteration_wildcard_id NONE to leave out the ones with an iteration", iterationCurrent, wildcard)
}

// filterOption is the request option that sends the filters client-go has no
// field for, nil when the caller gave none of them.
func filterOption(input ListInput) (gl.RequestOptionFunc, error) {
	if err := errors.Join(
		checkStatusInputs(input.Status, input.StatusName),
		toolutil.RefuseTogether("types", len(input.Types) > 0, "work_item_type_ids", len(input.WorkItemTypeIDs) > 0),
		toolutil.RefuseTogether("not_types", len(input.NotTypes) > 0, "not_work_item_type_ids", len(input.NotWorkItemTypeIDs) > 0),
		toolutil.RefuseTogether("not_iteration_id", len(input.NotIterationID) > 0, "not_iteration_wildcard_id", input.NotIterationWildcard != ""),
		checkNotIterationWildcard(input.NotIterationWildcard),
		input.Progress.check(),
	); err != nil {
		return nil, err
	}
	filters := toolutil.UnmodeledParams{
		"workItemTypeIds":          input.WorkItemTypeIDs,
		"not[types]":               upperEach(input.NotTypes),
		"not[workItemTypeIds]":     input.NotWorkItemTypeIDs,
		"not[releaseTag]":          input.NotReleaseTag,
		"not[iterationId]":         input.NotIterationID,
		"not[iterationWildcardId]": input.NotIterationWildcard,
		"status[id]":               mapStatusToID(input.Status),
		"status[name]":             input.StatusName,
		"verificationStatusWidget[verificationStatus]": input.VerificationStatus,
		"includeArchived":       input.IncludeArchived,
		"excludeProjects":       input.ExcludeProjects,
		"excludeGroupWorkItems": input.ExcludeGroupWorkItems,
	}
	if input.Progress != nil {
		filters["progressWidget[greaterThanOrEqualTo]"] = input.Progress.GreaterThanOrEqualTo
		filters["progressWidget[lessThanOrEqualTo]"] = input.Progress.LessThanOrEqualTo
	}
	if err := (toolutil.WorkItemParentFilters{
		ParentIDs:                  input.ParentIDs,
		NotParentIDs:               input.NotParentIDs,
		ParentWildcardID:           input.ParentWildcardID,
		IncludeDescendantWorkItems: input.IncludeDescendantWorkItems,
	}).AddTo(filters); err != nil {
		return nil, err
	}
	shared, err := input.Params(map[string]string{
		"closed_after": input.ClosedAfter, "closed_before": input.ClosedBefore,
		"created_after": input.CreatedAfter, "created_before": input.CreatedBefore,
		"due_after": input.DueAfter, "due_before": input.DueBefore,
		"updated_after": input.UpdatedAfter, "updated_before": input.UpdatedBefore,
	})
	if err != nil {
		return nil, err
	}
	maps.Copy(filters, shared)
	return toolutil.SendWorkItemFilters(filters), nil
}

// filterOverrides are the closed value sets and the bounds the filters are
// published with.
func filterOverrides() []toolutil.InputSchemaOverride {
	bounds := map[string]any{"minimum": 0, "maximum": 100}
	return append([]toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("parent_wildcard_id", "ANY", "NONE"),
		toolutil.SchemaItemsOverride("not_types", map[string]any{"enum": issueTypeValues}),
		toolutil.SchemaEnumOverride("not_iteration_wildcard_id", iterationCurrent),
		toolutil.SchemaEnumOverride("status", "TODO", "IN_PROGRESS", "DONE", "WONT_DO", "DUPLICATE"),
		toolutil.SchemaEnumOverride("verification_status", "FAILED", "MISSING", "PASSED"),
		toolutil.SchemaPropertyOverride("progress.greater_than_or_equal_to", bounds),
		toolutil.SchemaPropertyOverride("progress.less_than_or_equal_to", bounds),
	}, toolutil.WorkItemFilterOverrides()...)
}
