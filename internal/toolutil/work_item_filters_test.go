// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"testing"
)

// givenParams are the params that would be sent, each as JSON.
func givenParams(t *testing.T, params UnmodeledParams) map[string]string {
	t.Helper()
	given := map[string]string{}
	for key, value := range params {
		if leftOut(value) || hasNoEntry(value) {
			continue
		}
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal %s: %v", key, err)
		}
		given[key] = string(raw)
	}
	return given
}

// TestWorkItemFilterInputs_Params_NameTheArgumentsGitLabTakes verifies each
// shared filter goes under the argument GitLab takes it as, in its form, and
// that no filter at all sends nothing.
func TestWorkItemFilterInputs_Params_NameTheArgumentsGitLabTakes(t *testing.T) {
	names := []string{"a", "b"}
	cases := []struct {
		name  string
		input WorkItemFilterInputs
		first string
		want  map[string]string
	}{
		{"nothing", WorkItemFilterInputs{NotLabelName: []string{}}, "", map[string]string{}},
		{"not_assignee_usernames", WorkItemFilterInputs{NotAssigneeUsernames: names}, "not_assignee_usernames", map[string]string{"not[assigneeUsernames]": `["a","b"]`}},
		{"not_author_username", WorkItemFilterInputs{NotAuthorUsername: names}, "not_author_username", map[string]string{"not[authorUsername]": `["a","b"]`}},
		{"not_label_name", WorkItemFilterInputs{NotLabelName: names}, "not_label_name", map[string]string{"not[labelName]": `["a","b"]`}},
		{"not_milestone_title", WorkItemFilterInputs{NotMilestoneTitle: names}, "not_milestone_title", map[string]string{"not[milestoneTitle]": `["a","b"]`}},
		{"not_milestone_wildcard_id", WorkItemFilterInputs{NotMilestoneWildcardID: "STARTED"}, "not_milestone_wildcard_id", map[string]string{"not[milestoneWildcardId]": `"STARTED"`}},
		{"not_my_reaction_emoji", WorkItemFilterInputs{NotMyReactionEmoji: "eyes"}, "not_my_reaction_emoji", map[string]string{"not[myReactionEmoji]": `"eyes"`}},
		{"not_weight", WorkItemFilterInputs{NotWeight: "0"}, "not_weight", map[string]string{"not[weight]": `"0"`}},
		{"not_health_status_filter", WorkItemFilterInputs{NotHealthStatusFilter: []string{"atRisk"}}, "not_health_status_filter", map[string]string{"not[healthStatusFilter]": `["atRisk"]`}},
		{"or_assignee_usernames", WorkItemFilterInputs{OrAssigneeUsernames: names}, "or_assignee_usernames", map[string]string{"or[assigneeUsernames]": `["a","b"]`}},
		{"or_author_usernames", WorkItemFilterInputs{OrAuthorUsernames: names}, "or_author_usernames", map[string]string{"or[authorUsernames]": `["a","b"]`}},
		{"or_label_names", WorkItemFilterInputs{OrLabelNames: names}, "or_label_names", map[string]string{"or[labelNames]": `["a","b"]`}},
		{
			"custom_field by ID",
			WorkItemFilterInputs{CustomField: []WorkItemCustomFieldFilter{{CustomFieldID: 7, SelectedOptionIDs: []int64{1, 2}}}},
			"custom_field",
			map[string]string{"customField": `[{"customFieldId":"gid://gitlab/Issuables::CustomField/7","selectedOptionIds":["gid://gitlab/Issuables::CustomFieldSelectOption/1","gid://gitlab/Issuables::CustomFieldSelectOption/2"]}]`},
		},
		{
			"not_custom_field by name",
			WorkItemFilterInputs{NotCustomField: []WorkItemCustomFieldFilter{{CustomFieldName: "Area", SelectedOptionValues: names}}},
			"not_custom_field",
			map[string]string{"not[customField]": `[{"customFieldName":"Area","selectedOptionValues":["a","b"]}]`},
		},
		{
			"or_custom_field mixed",
			WorkItemFilterInputs{OrCustomField: []WorkItemCustomFieldFilter{{CustomFieldName: "Area", SelectedOptionIDs: []int64{3}}}},
			"or_custom_field",
			map[string]string{"or[customField]": `[{"customFieldName":"Area","selectedOptionIds":["gid://gitlab/Issuables::CustomFieldSelectOption/3"]}]`},
		},
		{
			"relative_date_filters",
			WorkItemFilterInputs{RelativeDateFilters: &WorkItemRelativeDates{
				ClosedAfter:   &WorkItemRelativeDate{Amount: -1, Unit: "DAY"},
				ClosedBefore:  &WorkItemRelativeDate{Amount: 0, Unit: "DAY"},
				CreatedAfter:  &WorkItemRelativeDate{Amount: -2, Unit: "WEEK"},
				CreatedBefore: &WorkItemRelativeDate{Amount: -3, Unit: "WEEK"},
				DueAfter:      &WorkItemRelativeDate{Amount: 1, Unit: "MONTH"},
				DueBefore:     &WorkItemRelativeDate{Amount: 2, Unit: "MONTH"},
				UpdatedAfter:  &WorkItemRelativeDate{Amount: -1, Unit: "YEAR"},
				UpdatedBefore: &WorkItemRelativeDate{Amount: -4, Unit: "DAY"},
			}},
			"relative_date_filters",
			map[string]string{
				"relativeDateFilters[closedAfter]":   `{"amount":-1,"unit":"DAY"}`,
				"relativeDateFilters[closedBefore]":  `{"amount":0,"unit":"DAY"}`,
				"relativeDateFilters[createdAfter]":  `{"amount":-2,"unit":"WEEK"}`,
				"relativeDateFilters[createdBefore]": `{"amount":-3,"unit":"WEEK"}`,
				"relativeDateFilters[dueAfter]":      `{"amount":1,"unit":"MONTH"}`,
				"relativeDateFilters[dueBefore]":     `{"amount":2,"unit":"MONTH"}`,
				"relativeDateFilters[updatedAfter]":  `{"amount":-1,"unit":"YEAR"}`,
				"relativeDateFilters[updatedBefore]": `{"amount":-4,"unit":"DAY"}`,
			},
		},
		{
			"timeframe",
			WorkItemFilterInputs{Timeframe: &WorkItemTimeframe{Start: "2026-01-01", End: "2026-03-31"}},
			"timeframe",
			map[string]string{"timeframe": `{"end":"2026-03-31","start":"2026-01-01"}`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params, err := tc.input.Params(nil)
			if err != nil {
				t.Fatalf("Params: %v", err)
			}
			if got := givenParams(t, params); !maps.Equal(got, tc.want) {
				t.Errorf("params = %v, want %v", got, tc.want)
			}
			if first := tc.input.FirstGiven(); first != tc.first {
				t.Errorf("FirstGiven = %q, want %q", first, tc.first)
			}
		})
	}
}

// TestWorkItemFilterInputs_Params_RefuseWhatGitLabWould verifies a pair
// GitLab takes one of and an incomplete filter are refused with the names of
// the inputs.
func TestWorkItemFilterInputs_Params_RefuseWhatGitLabWould(t *testing.T) {
	cases := []struct {
		name     string
		input    WorkItemFilterInputs
		absolute map[string]string
		want     string
	}{
		{"two milestone filters", WorkItemFilterInputs{NotMilestoneTitle: []string{"m"}, NotMilestoneWildcardID: "UPCOMING"}, nil, "not_milestone_title and not_milestone_wildcard_id cannot be sent together"},
		{"no field", WorkItemFilterInputs{CustomField: []WorkItemCustomFieldFilter{{SelectedOptionIDs: []int64{1}}}}, nil, "custom_field[0] must name its field"},
		{"two fields", WorkItemFilterInputs{NotCustomField: []WorkItemCustomFieldFilter{{CustomFieldID: 1, CustomFieldName: "x", SelectedOptionIDs: []int64{1}}}}, nil, "not_custom_field[0] must name its field"},
		{"no options", WorkItemFilterInputs{OrCustomField: []WorkItemCustomFieldFilter{{CustomFieldID: 1}}}, nil, "or_custom_field[0] must name its options"},
		{"two kinds of options", WorkItemFilterInputs{CustomField: []WorkItemCustomFieldFilter{{CustomFieldID: 1, SelectedOptionIDs: []int64{1}, SelectedOptionValues: []string{"x"}}}}, nil, "custom_field[0] must name its options"},
		{
			"a relative date beside its absolute twin",
			WorkItemFilterInputs{RelativeDateFilters: &WorkItemRelativeDates{DueAfter: &WorkItemRelativeDate{Unit: "DAY"}}},
			map[string]string{"due_after": "2026-01-01"},
			"due_after and relative_date_filters.due_after cannot be sent together",
		},
		{"half a timeframe", WorkItemFilterInputs{Timeframe: &WorkItemTimeframe{Start: "2026-01-01"}}, nil, "timeframe needs both start and end"},
		{"the other half", WorkItemFilterInputs{Timeframe: &WorkItemTimeframe{End: "2026-01-01"}}, nil, "timeframe needs both start and end"},
		{"no date", WorkItemFilterInputs{Timeframe: &WorkItemTimeframe{Start: "soon", End: "2026-01-01"}}, nil, "timeframe.start must be a date"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params, err := tc.input.Params(tc.absolute)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Params = %v, %v, want a refusal that says %q", params, err, tc.want)
			}
		})
	}
}

// TestWorkItemFilterInputs_Params_RelativeBesideAnotherAbsolute verifies only
// the absolute filter of the same name excludes a relative one.
func TestWorkItemFilterInputs_Params_RelativeBesideAnotherAbsolute(t *testing.T) {
	input := WorkItemFilterInputs{RelativeDateFilters: &WorkItemRelativeDates{DueAfter: &WorkItemRelativeDate{Unit: "DAY"}}}
	if _, err := input.Params(map[string]string{"due_before": "2026-01-01", "due_after": ""}); err != nil {
		t.Errorf("Params: %v, want both filters taken", err)
	}
}

// TestWorkItemParentFilters_AddTo verifies the parent filters and the pair
// GitLab takes one of.
func TestWorkItemParentFilters_AddTo(t *testing.T) {
	params := UnmodeledParams{}
	filters := WorkItemParentFilters{NotParentIDs: []string{"gid://gitlab/WorkItem/1"}, ParentWildcardID: "ANY", IncludeDescendantWorkItems: new(true)}
	if err := filters.AddTo(params); err != nil {
		t.Fatalf("AddTo: %v", err)
	}
	want := map[string]string{"not[parentIds]": `["gid://gitlab/WorkItem/1"]`, "parentWildcardId": `"ANY"`, "includeDescendantWorkItems": "true"}
	if got := givenParams(t, params); !maps.Equal(got, want) {
		t.Errorf("params = %v, want %v", got, want)
	}
	filters.ParentIDs = []string{"gid://gitlab/WorkItem/2"}
	if err := filters.AddTo(UnmodeledParams{}); err == nil || !strings.Contains(err.Error(), "parent_ids and parent_wildcard_id") {
		t.Errorf("AddTo beside parent_ids = %v, want a refusal that names both", err)
	}
	filters.ParentWildcardID = ""
	if err := filters.AddTo(UnmodeledParams{}); err != nil {
		t.Errorf("AddTo with parent_ids and no wildcard = %v, want it taken", err)
	}
}

// TestWorkItemFilterOverrides_EveryPath_ReachesTheSchema verifies the closed
// value sets land on the schema the filters are published with.
func TestWorkItemFilterOverrides_EveryPath_ReachesTheSchema(t *testing.T) {
	schema := schemaForType(reflect.TypeFor[WorkItemFilterInputs]())
	for _, override := range WorkItemFilterOverrides() {
		t.Run(override.PropertyPath, func(t *testing.T) {
			if overrideTarget(schema, override) == nil {
				t.Errorf("no property at %q", override.PropertyPath)
			}
		})
	}
}

// TestWorkItemFilterOverrides_RelativeAmount_ReachesBothWays verifies every
// relative date takes an amount before now, a negative one, as far as it takes
// one after it, which is the range GitLab's own argument has.
func TestWorkItemFilterOverrides_RelativeAmount_ReachesBothWays(t *testing.T) {
	schema := schemaForType(reflect.TypeFor[WorkItemFilterInputs]())
	applyInputSchemaOverrides(schema, WorkItemFilterOverrides())
	for name := range relativeDateArguments {
		t.Run(name, func(t *testing.T) {
			amount := overrideTarget(schema, InputSchemaOverride{PropertyPath: "relative_date_filters." + name + ".amount"})
			if amount["minimum"] != -9999 || amount["maximum"] != 9999 {
				t.Errorf("amount goes from %v to %v, want -9999 to 9999", amount["minimum"], amount["maximum"])
			}
		})
	}
}
