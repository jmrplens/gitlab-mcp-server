// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_filters.go holds the filters of a work item list that client-go
// has no field for and that the work item and the epic lists share: the
// negated ones, the ones any of which may match, the custom fields, and the
// dates given relative to today or as a period.

package toolutil

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// WorkItemFilterInputs are the filters both lists offer. Each is a filter of
// GitLab's Namespace.workItems, named as the REST list of work items names
// it, with not[x] and or[x] flattened to not_x and or_x as every negated
// filter of this server is.
//
// One that arrived between 18.1 and 18.9 names two releases: its own, which
// the work item list reaches when returned_fields asks for no widget, and
// 18.9, the first with the WorkItem.features every epic list selects.
type WorkItemFilterInputs struct {
	NotAssigneeUsernames   []string                    `json:"not_assignee_usernames,omitempty" jsonschema:"Exclude items assigned to any of these usernames"`
	NotAuthorUsername      []string                    `json:"not_author_username,omitempty" jsonschema:"Exclude items created by any of these usernames"`
	NotLabelName           []string                    `json:"not_label_name,omitempty" jsonschema:"Exclude items that have any of these labels"`
	NotMilestoneTitle      []string                    `json:"not_milestone_title,omitempty" jsonschema:"Exclude items in a milestone with any of these titles"`
	NotMilestoneWildcardID string                      `json:"not_milestone_wildcard_id,omitempty" jsonschema:"Exclude items by the state of their milestone: STARTED or UPCOMING. Only items in an open milestone with a start date come back: one after today for STARTED, today or earlier for UPCOMING. Refused beside not_milestone_title"`
	NotMyReactionEmoji     string                      `json:"not_my_reaction_emoji,omitempty" jsonschema:"Exclude items the authenticated user reacted to with this emoji, e.g. thumbsup"`
	NotWeight              string                      `json:"not_weight,omitempty" tier:"premium" jsonschema:"Exclude items with this weight, quoted as a string, e.g. 3"`
	NotHealthStatusFilter  []string                    `json:"not_health_status_filter,omitempty" tier:"ultimate" jsonschema:"Exclude items with any of these health statuses: onTrack, needsAttention or atRisk. An item with no health status is kept"`
	NotCustomField         []WorkItemCustomFieldFilter `json:"not_custom_field,omitempty" tier:"premium" jsonschema:"Exclude items by the options selected in a custom field. When one of the selected_option_values is not an option of the field, GitLab drops the whole exclusion and returns the list unfiltered by it, with no error. Needs GitLab 18.4 or later, and 18.9 in group.epic_list"`
	OrAssigneeUsernames    []string                    `json:"or_assignee_usernames,omitempty" jsonschema:"Items assigned to at least one of these usernames, where assignee_usernames asks for all of them"`
	OrAuthorUsernames      []string                    `json:"or_author_usernames,omitempty" jsonschema:"Items created by any of these usernames"`
	OrLabelNames           []string                    `json:"or_label_names,omitempty" jsonschema:"Items with at least one of these labels, where label_name asks for all of them"`
	OrCustomField          []WorkItemCustomFieldFilter `json:"or_custom_field,omitempty" tier:"premium" jsonschema:"Items with at least one of the options named in a custom field, where custom_field asks for all of them. Needs GitLab 18.4 or later, and 18.9 in group.epic_list"`
	CustomField            []WorkItemCustomFieldFilter `json:"custom_field,omitempty" tier:"premium" jsonschema:"Filter by the options selected in custom fields of the select type"`
	RelativeDateFilters    *WorkItemRelativeDates      `json:"relative_date_filters,omitempty" jsonschema:"Date filters relative to today, resolved by GitLab in the instance's time zone. Each is refused beside the absolute filter of the same name. Needs GitLab 19.6 or later"`
	Timeframe              *WorkItemTimeframe          `json:"timeframe,omitempty" jsonschema:"Items whose start and due dates overlap this period, of three and a half years at most. Read for a group full_path only: GitLab ignores it for a project"`
}

// WorkItemCustomFieldFilter selects items by the options a custom field of
// the select type holds: the field by its ID or its name, and the options by
// their IDs or their values, one of each pair.
type WorkItemCustomFieldFilter struct {
	CustomFieldID        int64    `json:"custom_field_id,omitempty" jsonschema:"Numeric ID of the custom field. Send this or custom_field_name"`
	CustomFieldName      string   `json:"custom_field_name,omitempty" jsonschema:"Name of the custom field. Send this or custom_field_id. Needs GitLab 18.3 or later, and 18.9 in group.epic_list"`
	SelectedOptionIDs    []int64  `json:"selected_option_ids,omitempty" jsonschema:"Numeric IDs of the options. Send these or selected_option_values"`
	SelectedOptionValues []string `json:"selected_option_values,omitempty" jsonschema:"Values of the options as they read in GitLab. Send these or selected_option_ids. Needs GitLab 18.3 or later, and 18.9 in group.epic_list"`
}

// WorkItemRelativeDates are the eight date filters counted from today.
type WorkItemRelativeDates struct {
	ClosedAfter   *WorkItemRelativeDate `json:"closed_after,omitempty" jsonschema:"Closed on or after the day"`
	ClosedBefore  *WorkItemRelativeDate `json:"closed_before,omitempty" jsonschema:"Closed before the day"`
	CreatedAfter  *WorkItemRelativeDate `json:"created_after,omitempty" jsonschema:"Created on or after the day"`
	CreatedBefore *WorkItemRelativeDate `json:"created_before,omitempty" jsonschema:"Created before the day"`
	DueAfter      *WorkItemRelativeDate `json:"due_after,omitempty" jsonschema:"Due on or after the day"`
	DueBefore     *WorkItemRelativeDate `json:"due_before,omitempty" jsonschema:"Due before the day"`
	UpdatedAfter  *WorkItemRelativeDate `json:"updated_after,omitempty" jsonschema:"Updated on or after the day"`
	UpdatedBefore *WorkItemRelativeDate `json:"updated_before,omitempty" jsonschema:"Updated before the day"`
}

// WorkItemRelativeDate is a day counted from today.
type WorkItemRelativeDate struct {
	Amount int64  `json:"amount" jsonschema:"How many units from today: negative for the past, positive for the future, 0 for today,required"`
	Unit   string `json:"unit" jsonschema:"DAY, WEEK, MONTH or YEAR,required"`
}

// WorkItemTimeframe is a period between two days.
type WorkItemTimeframe struct {
	Start string `json:"start" jsonschema:"First day (YYYY-MM-DD),required"`
	End   string `json:"end" jsonschema:"Last day (YYYY-MM-DD),required"`
}

// byName are the relative dates by the name of the absolute filter each one
// takes the place of.
func (d *WorkItemRelativeDates) byName() map[string]*WorkItemRelativeDate {
	if d == nil {
		return nil
	}
	return map[string]*WorkItemRelativeDate{
		"closed_after": d.ClosedAfter, "closed_before": d.ClosedBefore,
		"created_after": d.CreatedAfter, "created_before": d.CreatedBefore,
		"due_after": d.DueAfter, "due_before": d.DueBefore,
		"updated_after": d.UpdatedAfter, "updated_before": d.UpdatedBefore,
	}
}

// relativeDateArguments spells each date filter as GitLab's input object
// does.
var relativeDateArguments = map[string]string{
	"closed_after": "closedAfter", "closed_before": "closedBefore",
	"created_after": "createdAfter", "created_before": "createdBefore",
	"due_after": "dueAfter", "due_before": "dueBefore",
	"updated_after": "updatedAfter", "updated_before": "updatedBefore",
}

// WorkItemParentFilters are the filters on the parent of a work item. Each
// list publishes them itself, since an epic under an epic is Ultimate where a
// task under an issue is on every tier.
type WorkItemParentFilters struct {
	ParentIDs                  []string // the filter client-go sends, for what excludes it
	NotParentIDs               []string
	ParentWildcardID           string
	IncludeDescendantWorkItems *bool
}

// AddTo puts the parent filters client-go has no field for among params, and
// refuses the wildcard beside the parents it takes the place of.
func (f WorkItemParentFilters) AddTo(params UnmodeledParams) error {
	if err := RefuseTogether("parent_ids", len(f.ParentIDs) > 0, "parent_wildcard_id", f.ParentWildcardID != ""); err != nil {
		return err
	}
	params["not[parentIds]"] = f.NotParentIDs
	params["parentWildcardId"] = f.ParentWildcardID
	params["includeDescendantWorkItems"] = f.IncludeDescendantWorkItems
	return nil
}

// FirstGiven is the name of the first filter the caller gave, or "" when
// there is none. It reads the fields rather than listing them, so a filter
// added to the struct is seen by the caller that routes on it.
func (in WorkItemFilterInputs) FirstGiven() string {
	value := reflect.ValueOf(in)
	for field, held := range value.Fields() {
		if held.IsZero() || hasNoEntry(held.Interface()) {
			continue
		}
		return jsonFieldName(field)
	}
	return ""
}

// Params are the filters under the arguments GitLab takes them as, for
// [SendWorkItemFilters]. It refuses a pair GitLab takes one of, and a filter
// that is incomplete, in words that name the inputs of this server.
//
// absolute holds the absolute date filters of the same call by name, since a
// relative one cannot be sent beside its absolute twin.
func (in WorkItemFilterInputs) Params(absolute map[string]string) (UnmodeledParams, error) {
	if err := RefuseTogether("not_milestone_title", len(in.NotMilestoneTitle) > 0, "not_milestone_wildcard_id", in.NotMilestoneWildcardID != ""); err != nil {
		return nil, err
	}
	params := UnmodeledParams{
		"not[assigneeUsernames]":   in.NotAssigneeUsernames,
		"not[authorUsername]":      in.NotAuthorUsername,
		"not[labelName]":           in.NotLabelName,
		"not[milestoneTitle]":      in.NotMilestoneTitle,
		"not[milestoneWildcardId]": in.NotMilestoneWildcardID,
		"not[myReactionEmoji]":     in.NotMyReactionEmoji,
		"not[weight]":              in.NotWeight,
		"not[healthStatusFilter]":  in.NotHealthStatusFilter,
		"or[assigneeUsernames]":    in.OrAssigneeUsernames,
		"or[authorUsernames]":      in.OrAuthorUsernames,
		"or[labelNames]":           in.OrLabelNames,
	}
	for _, field := range []struct {
		input, argument string
		filters         []WorkItemCustomFieldFilter
	}{
		{"custom_field", "customField", in.CustomField},
		{"not_custom_field", "not[customField]", in.NotCustomField},
		{"or_custom_field", "or[customField]", in.OrCustomField},
	} {
		filters, err := customFieldFilters(field.input, field.filters)
		if err != nil {
			return nil, err
		}
		params[field.argument] = filters
	}
	relative := in.RelativeDateFilters.byName()
	for _, name := range slices.Sorted(maps.Keys(relative)) {
		if err := RefuseTogether(name, absolute[name] != "", "relative_date_filters."+name, relative[name] != nil); err != nil {
			return nil, err
		}
		params["relativeDateFilters["+relativeDateArguments[name]+"]"] = relative[name]
	}
	if in.Timeframe != nil {
		timeframe, err := in.Timeframe.argument()
		if err != nil {
			return nil, err
		}
		params["timeframe"] = timeframe
	}
	return params, nil
}

// argument is the period as GitLab's Timeframe input takes it.
func (t *WorkItemTimeframe) argument() (map[string]any, error) {
	if t.Start == "" || t.End == "" {
		return nil, errors.New("timeframe needs both start and end, each a date in YYYY-MM-DD form")
	}
	start, startErr := ParseDateField("timeframe.start", t.Start)
	end, endErr := ParseDateField("timeframe.end", t.End)
	if err := errors.Join(startErr, endErr); err != nil {
		return nil, err
	}
	return map[string]any{"start": start, "end": end}, nil
}

// customFieldFilters are the filters on custom fields as GitLab's input
// object takes them, IDs wrapped into global ones.
func customFieldFilters(input string, filters []WorkItemCustomFieldFilter) ([]map[string]any, error) {
	arguments := make([]map[string]any, 0, len(filters))
	for i, filter := range filters {
		if (filter.CustomFieldID > 0) == (filter.CustomFieldName != "") {
			return nil, fmt.Errorf("%s[%d] must name its field by exactly one of custom_field_id and custom_field_name", input, i)
		}
		if (len(filter.SelectedOptionIDs) > 0) == (len(filter.SelectedOptionValues) > 0) {
			return nil, fmt.Errorf("%s[%d] must name its options by exactly one of selected_option_ids and selected_option_values", input, i)
		}
		argument := map[string]any{}
		if filter.CustomFieldID > 0 {
			argument["customFieldId"] = FormatGID(customFieldGIDType, filter.CustomFieldID)
		} else {
			argument["customFieldName"] = filter.CustomFieldName
		}
		if len(filter.SelectedOptionIDs) > 0 {
			argument["selectedOptionIds"] = globalIDs(customFieldOptionGIDType, filter.SelectedOptionIDs)
		} else {
			argument["selectedOptionValues"] = filter.SelectedOptionValues
		}
		arguments = append(arguments, argument)
	}
	return arguments, nil
}

// The types a custom field and one of its options have in a global ID.
const (
	customFieldGIDType       = "Issuables::CustomField"
	customFieldOptionGIDType = "Issuables::CustomFieldSelectOption"
)

// globalIDs wraps each numeric ID of a type into its global ID.
func globalIDs(gidType string, ids []int64) []string {
	wrapped := make([]string, len(ids))
	for i, id := range ids {
		wrapped[i] = FormatGID(gidType, id)
	}
	return wrapped
}

// RefuseTogether refuses two inputs GitLab takes one of, naming both, and
// returns nil when at most one was given.
func RefuseTogether(first string, firstGiven bool, second string, secondGiven bool) error {
	if firstGiven && secondGiven {
		return fmt.Errorf("%s and %s cannot be sent together: send one of them", first, second)
	}
	return nil
}

// WorkItemFilterOverrides are the closed value sets the shared filters are
// published with.
func WorkItemFilterOverrides() []InputSchemaOverride {
	overrides := []InputSchemaOverride{
		SchemaEnumOverride("not_milestone_wildcard_id", "STARTED", "UPCOMING"),
		SchemaItemsOverride("not_health_status_filter", map[string]any{"enum": []any{"atRisk", "needsAttention", "onTrack"}}),
		SchemaFormatOverride("timeframe.start", formatDate),
		SchemaFormatOverride("timeframe.end", formatDate),
	}
	for _, name := range slices.Sorted(maps.Keys(relativeDateArguments)) {
		path := "relative_date_filters." + name
		overrides = append(overrides,
			SchemaEnumOverride(path+".unit", "DAY", "MONTH", "WEEK", "YEAR"),
			SchemaPropertyOverride(path+".amount", map[string]any{"minimum": -9999, "maximum": 9999}),
		)
	}
	return overrides
}
