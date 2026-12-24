// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// graphql_include_test.go covers the optional fields of a document: how a name
// becomes the flag it is behind and an enum value, and which pages are refused.
package toolutil

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// testOptionalFields are two fields of a document that does not exist.
var testOptionalFields = GraphQLOptionalFields{{Name: "due_date", Cost: 1}, {Name: "flags", Cost: 9}}

// TestGraphQLOptionalFields_Select_ReadsTheNamesOnce covers what a caller can
// name: nothing, a field, one given twice, and a name that is no field.
func TestGraphQLOptionalFields_Select_ReadsTheNamesOnce(t *testing.T) {
	tests := []struct {
		name    string
		include []string
		flags   []string
		cost    int
		err     string
	}{
		{name: "nothing"},
		{name: "one", include: []string{"due_date"}, flags: []string{"withDueDate"}, cost: 1},
		{name: "one twice", include: []string{"flags", "due_date", "flags"}, flags: []string{"withFlags", "withDueDate"}, cost: 10},
		{name: "no such field", include: []string{"due_date", "dueDate"}, err: `invalid include "dueDate", must be one of: due_date, flags`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flags, cost, err := testOptionalFields.Select(tt.include)
			if tt.err != "" {
				if err == nil || err.Error() != tt.err {
					t.Errorf("error = %v, want %s", err, tt.err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(flags, tt.flags) || cost != tt.cost {
				t.Errorf("Select() = %v, %d, %v, want %v, %d", flags, cost, err, tt.flags, tt.cost)
			}
		})
	}
}

// TestGraphQLOptionalFields_Override_PublishesTheNames holds the enum of the
// include input's items to the fields.
func TestGraphQLOptionalFields_Override_PublishesTheNames(t *testing.T) {
	got := testOptionalFields.Override()
	want := SchemaItemsOverride("include", map[string]any{"enum": []any{"due_date", "flags"}})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Override() = %+v, want %+v", got, want)
	}
}

// TestGraphQLIncludeName_UndoesTheFlag verifies the name a flag was made from
// is read back from it, for a name of one word and of several, and that a
// variable that is no flag has none.
func TestGraphQLIncludeName_UndoesTheFlag(t *testing.T) {
	for _, name := range []string{"flags", "due_date", "external_issue_links"} {
		t.Run(name, func(t *testing.T) {
			if got := GraphQLIncludeName(GraphQLOptionalField{Name: name}.flag()); got != name {
				t.Errorf("GraphQLIncludeName of the flag of %s = %q", name, got)
			}
		})
	}
	for _, variable := range []string{"", "with", "first", "fullPath"} {
		t.Run("no flag "+variable, func(t *testing.T) {
			if got := GraphQLIncludeName(variable); got != "" {
				t.Errorf("GraphQLIncludeName(%q) = %q, want none", variable, got)
			}
		})
	}
}

// TestGraphQLIncluded_ReadsEachShapeAHandlerAccepts verifies the names of a
// call's include input are read in every shape a handler decodes it from, and
// that anything else names nothing.
func TestGraphQLIncluded_ReadsEachShapeAHandlerAccepts(t *testing.T) {
	tests := []struct {
		name   string
		params map[string]any
		want   []string
	}{
		{name: "no params"},
		{name: "not given", params: map[string]any{"id": "1"}},
		{name: "a JSON list", params: map[string]any{"include": []any{"flags", 7, "due_date"}}, want: []string{"flags", "due_date"}},
		{name: "a list of strings", params: map[string]any{"include": []string{"flags"}}, want: []string{"flags"}},
		{name: "one name", params: map[string]any{"include": "flags"}, want: []string{"flags"}},
		{name: "another type", params: map[string]any{"include": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := graphQLIncluded(tt.params); !slices.Equal(got, tt.want) {
				t.Errorf("graphQLIncluded(%v) = %q, want %q", tt.params, got, tt.want)
			}
		})
	}
}

// TestGraphQLPageCost_Refuse_NamesTheLargestPageThatFits covers both ways a
// page is sized, the page that costs exactly what GitLab allows, the one that
// costs more, and fields no page is small enough for.
func TestGraphQLPageCost_Refuse_NamesTheLargestPageThatFits(t *testing.T) {
	cost := GraphQLPageCost{PerPage: 120}
	tests := []struct {
		name      string
		variables map[string]any
		extra     int
		want      string
	}{
		{name: "within", variables: map[string]any{"first": 100}, extra: 5},
		{name: "above, forward", variables: map[string]any{"first": 100}, extra: 80, want: "for a page of 100 items: send first 25 or less"},
		{name: "above, backward", variables: map[string]any{"last": 26}, extra: 80, want: "for a page of 26 items: send last 25 or less"},
		{name: "at the limit", variables: map[string]any{"last": 25}, extra: 80},
		{name: "above, with no page that fits", variables: map[string]any{"first": 1}, extra: 200, want: "however small the page: name fewer fields"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := cost.Refuse(tt.variables, tt.extra)
			if tt.want == "" {
				if err != nil {
					t.Errorf("Refuse() = %v, want the page let through", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Refuse() = %v, want one holding %q", err, tt.want)
			}
		})
	}
}

// TestVulnerabilityShapes_NothingAnswered_IsLeftOut covers the shapes the two
// security domains share when GitLab answered none, or did not answer the
// field at all.
func TestVulnerabilityShapes_NothingAnswered_IsLeftOut(t *testing.T) {
	tests := []struct {
		name  string
		empty bool
	}{
		{"no reference", (*GraphQLVulnerabilityReference)(nil).Output() == nil},
		{"no issue links connection", (*GraphQLVulnerabilityIssueLinks)(nil).Output() == nil},
		{"no issue links", (&GraphQLVulnerabilityIssueLinks{}).Output() == nil},
		{"no overrides connection", (*GraphQLVulnerabilitySeverityOverrides)(nil).Output() == nil},
		{"no overrides", (&GraphQLVulnerabilitySeverityOverrides{}).Output() == nil},
		{"no resolution flag", NewAIResolutionOutput(nil, nil) == nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.empty {
				t.Error("answered a value, want none")
			}
		})
	}
	yes := true
	if got := NewAIResolutionOutput(nil, &yes); got == nil || got.Available != nil || got.Enabled != &yes {
		t.Errorf("one flag of two = %+v, want the one GitLab answered", got)
	}
	if got := NewAIResolutionOutput(&yes, nil); got == nil || got.Available != &yes || got.Enabled != nil {
		t.Errorf("the other flag of two = %+v, want the one GitLab answered", got)
	}
}

// TestVulnerabilityShapes_Answered_ArePublishedWhole converts one issue link
// and one severity change.
func TestVulnerabilityShapes_Answered_ArePublishedWhole(t *testing.T) {
	links := (&GraphQLVulnerabilityIssueLinks{Nodes: []*GraphQLVulnerabilityIssueLink{
		{LinkType: "CREATED", Issue: &GraphQLVulnerabilityReference{IID: "7", Title: "t", State: "opened", WebURL: "https://gitlab.example.com/i/7"}},
		{LinkType: "RELATED"},
	}}).Output()
	wantLinks := []VulnerabilityIssueLinkOutput{
		{LinkType: "CREATED", Issue: &VulnerabilityReferenceOutput{IID: 7, Title: "t", State: "opened", WebURL: "https://gitlab.example.com/i/7"}},
		{LinkType: "RELATED"},
	}
	if !reflect.DeepEqual(links, wantLinks) {
		t.Errorf("issue links = %+v, want %+v", links, wantLinks)
	}
	overrides := (&GraphQLVulnerabilitySeverityOverrides{Nodes: []*GraphQLVulnerabilitySeverityOverride{
		{OriginalSeverity: "LOW", NewSeverity: "HIGH", CreatedAt: "2026-01-01T00:00:00Z", Author: &GraphQLUserCoreRef{Username: "ana"}},
	}}).Output()
	wantOverrides := []VulnerabilitySeverityOverrideOutput{
		{OriginalSeverity: "LOW", NewSeverity: "HIGH", CreatedAt: "2026-01-01T00:00:00Z", Author: &UserCoreRefOutput{Username: "ana"}},
	}
	if !reflect.DeepEqual(overrides, wantOverrides) {
		t.Errorf("severity overrides = %+v, want %+v", overrides, wantOverrides)
	}
}
