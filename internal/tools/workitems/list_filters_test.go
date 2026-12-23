// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitems

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// parentGID is a parent work item as the filters take it.
const parentGID = "gid://gitlab/WorkItem/9"

// TestList_UnmodeledFilters_ReachTheWire proves each filter client-go has no
// field for is declared as a variable of its document and carries the value
// GitLab takes. The mock validates the document and the variables against the
// pinned schema, so a case here also proves GitLab would accept the pair.
func TestList_UnmodeledFilters_ReachTheWire(t *testing.T) {
	not := func(field string, value any) map[string]any { return map[string]any{field: value} }
	cases := []struct {
		name     string
		filters  FilterInputs
		variable string
		want     any
	}{
		{"not_parent_ids", FilterInputs{NotParentIDs: []string{parentGID}}, "not", not("parentIds", []any{parentGID})},
		{"parent_wildcard_id", FilterInputs{ParentWildcardID: "NONE"}, "parentWildcardId", "NONE"},
		{"include_descendant_work_items", FilterInputs{IncludeDescendantWorkItems: new(true)}, "includeDescendantWorkItems", true},
		{"work_item_type_ids", FilterInputs{WorkItemTypeIDs: []string{testTypeGID}}, "workItemTypeIds", []any{testTypeGID}},
		{"not_types", FilterInputs{NotTypes: []string{"task"}}, "not", not("types", []any{"TASK"})},
		{"not_work_item_type_ids", FilterInputs{NotWorkItemTypeIDs: []string{testTypeGID}}, "not", not("workItemTypeIds", []any{testTypeGID})},
		{"not_release_tag", FilterInputs{NotReleaseTag: []string{"v1"}}, "not", not("releaseTag", []any{"v1"})},
		{"not_iteration_id", FilterInputs{NotIterationID: []string{"gid://gitlab/Iteration/4"}}, "not", not("iterationId", []any{"gid://gitlab/Iteration/4"})},
		{"not_iteration_wildcard_id", FilterInputs{NotIterationWildcard: "CURRENT"}, "not", not("iterationWildcardId", "CURRENT")},
		{"status", FilterInputs{Status: "DONE"}, "status", map[string]any{"id": string(mapStatusToID("DONE"))}},
		{"status_name", FilterInputs{StatusName: "In review"}, "status", map[string]any{"name": "In review"}},
		{"progress from", FilterInputs{Progress: &Range{GreaterThanOrEqualTo: new(int64(0))}}, "progressWidget", map[string]any{"greaterThanOrEqualTo": float64(0)}},
		{"progress to", FilterInputs{Progress: &Range{LessThanOrEqualTo: new(int64(100))}}, "progressWidget", map[string]any{"lessThanOrEqualTo": float64(100)}},
		{"verification_status", FilterInputs{VerificationStatus: "MISSING"}, "verificationStatusWidget", map[string]any{"verificationStatus": "MISSING"}},
		{"include_archived", FilterInputs{IncludeArchived: new(true)}, "includeArchived", true},
		{"exclude_projects", FilterInputs{ExcludeProjects: new(true)}, "excludeProjects", true},
		{"exclude_group_work_items", FilterInputs{ExcludeGroupWorkItems: new(false)}, "excludeGroupWorkItems", false},
		{
			"the shared negated filters", FilterInputs{
				NotAssigneeUsernames: []string{testAuthorBob}, NotAuthorUsername: []string{testAuthorCarol}, NotLabelName: []string{testLabelBug},
				NotMilestoneTitle: []string{"v1.0"}, NotMyReactionEmoji: "eyes", NotWeight: "3", NotHealthStatusFilter: []string{"atRisk"},
				NotCustomField: []toolutil.WorkItemCustomFieldFilter{{CustomFieldName: "Area", SelectedOptionValues: []string{"Docs"}}},
			}, "not", map[string]any{
				"assigneeUsernames": []any{testAuthorBob}, "authorUsername": []any{testAuthorCarol}, "labelName": []any{testLabelBug},
				"milestoneTitle": []any{"v1.0"}, "myReactionEmoji": "eyes", "weight": "3", "healthStatusFilter": []any{"atRisk"},
				"customField": []any{map[string]any{"customFieldName": "Area", "selectedOptionValues": []any{"Docs"}}},
			},
		},
		{
			"the shared filters any of which may match", FilterInputs{
				OrAssigneeUsernames: []string{testAuthorBob}, OrAuthorUsernames: []string{testAuthorCarol}, OrLabelNames: []string{testLabelBug},
			}, "or", map[string]any{"assigneeUsernames": []any{testAuthorBob}, "authorUsernames": []any{testAuthorCarol}, "labelNames": []any{testLabelBug}},
		},
		{
			"custom_field", FilterInputs{
				CustomField: []toolutil.WorkItemCustomFieldFilter{{CustomFieldID: 7, SelectedOptionIDs: []int64{1}}},
			}, "customField", []any{map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/7", "selectedOptionIds": []any{"gid://gitlab/Issuables::CustomFieldSelectOption/1"}}},
		},
		{
			"relative_date_filters", FilterInputs{
				RelativeDateFilters: &toolutil.WorkItemRelativeDates{UpdatedAfter: &toolutil.WorkItemRelativeDate{Amount: -7, Unit: "DAY"}},
			}, "relativeDateFilters", map[string]any{"updatedAfter": map[string]any{"amount": float64(-7), "unit": "DAY"}},
		},
		{
			"timeframe", FilterInputs{
				Timeframe: &toolutil.WorkItemTimeframe{Start: "2026-01-01", End: "2026-03-31"},
			}, "timeframe", map[string]any{"start": "2026-01-01", "end": "2026-03-31"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got graphQLRequest
			client := testutil.NewTestClient(t, recordGraphQL(t, &got, emptyWorkItemsResponse))
			input := ListInput{
				FullPath: testFullPath, State: "opened",
				FilterInputs: tc.filters,
			}
			if _, err := List(t.Context(), client, input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if sent := got.Variables[tc.variable]; !reflect.DeepEqual(sent, tc.want) {
				t.Errorf("variable %s = %#v, want %#v", tc.variable, sent, tc.want)
			}
			if !strings.Contains(got.Query, tc.variable+": $"+tc.variable) {
				t.Errorf("the list is not passed %s:\n%s", tc.variable, got.Query)
			}
			if got.Variables["state"] != "opened" {
				t.Errorf("state = %#v, want the filter client-go sends kept", got.Variables["state"])
			}
		})
	}
}

// TestList_NoUnmodeledFilter_SendsWhatClientGoBuilt proves a call that asks
// for none of them declares none of their variables.
func TestList_NoUnmodeledFilter_SendsWhatClientGoBuilt(t *testing.T) {
	var got graphQLRequest
	client := testutil.NewTestClient(t, recordGraphQL(t, &got, emptyWorkItemsResponse))
	input := ListInput{
		FullPath: testFullPath,
		NotTypes: []string{}, WorkItemTypeIDs: []string{},
	}
	if _, err := List(t.Context(), client, input); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	want := map[string]any{"fullPath": testFullPath, "first": float64(toolutil.GraphQLDefaultFirst)}
	if !reflect.DeepEqual(got.Variables, want) || !strings.Contains(got.Query, "query ListWorkItems($fullPath: ID!, $first: Int) {") {
		t.Errorf("sent %v and the document\n%s\nwant the path and the page alone", got.Variables, got.Query)
	}
}

// TestList_UnmodeledFilters_RefusedBeforeTheRequest proves a pair GitLab takes
// one of and a range that matches nothing are refused in words that name the
// inputs, with nothing sent.
func TestList_UnmodeledFilters_RefusedBeforeTheRequest(t *testing.T) {
	cases := []struct {
		name  string
		input ListInput
		want  string
	}{
		{"status twice", ListInput{Status: "DONE", StatusName: "Done"}, "status and status_name cannot be sent together"},
		{"types twice", ListInput{Types: []string{"TASK"}, WorkItemTypeIDs: []string{testTypeGID}}, "types and work_item_type_ids cannot be sent together"},
		{"negated types twice", ListInput{NotTypes: []string{"TASK"}, NotWorkItemTypeIDs: []string{testTypeGID}}, "not_types and not_work_item_type_ids cannot be sent together"},
		{"negated iterations twice", ListInput{NotIterationID: []string{"gid://gitlab/Iteration/1"}, NotIterationWildcard: "ANY"}, "not_iteration_id and not_iteration_wildcard_id cannot be sent together"},
		{"parents twice", ListInput{ParentIDs: []string{parentGID}, ParentWildcardID: "ANY"}, "parent_ids and parent_wildcard_id cannot be sent together"},
		{"progress with no bound", ListInput{Progress: &Range{}}, "progress needs greater_than_or_equal_to"},
		{"progress below 0", ListInput{Progress: &Range{GreaterThanOrEqualTo: new(int64(-1))}}, "from 0 to 100, got -1"},
		{"progress above 100", ListInput{Progress: &Range{LessThanOrEqualTo: new(int64(101))}}, "from 0 to 100, got 101"},
		{
			"a date twice", ListInput{
				UpdatedAfter:        "2026-01-01",
				RelativeDateFilters: &toolutil.WorkItemRelativeDates{UpdatedAfter: &toolutil.WorkItemRelativeDate{Unit: "DAY"}},
			}, "updated_after and relative_date_filters.updated_after cannot be sent together",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			tc.input.FullPath = testFullPath
			_, err := List(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want a refusal that says %q", err, tc.want)
			}
		})
	}
}
