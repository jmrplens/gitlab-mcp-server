// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// planning_filters_test.go holds the planning filters of the three issue lists
// to what they put in the query, and the calls they refuse to sending nothing.
package issues

import (
	"context"
	"maps"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// issueListAction is one of the three issue lists as a meta or dynamic route
// calls it, with the params that name its scope and its path.
type issueListAction struct {
	name  string
	call  func(context.Context, *gitlabclient.Client, map[string]any) error
	scope map[string]any
	path  string
}

// issueListActions returns the three issue lists.
func issueListActions() []issueListAction {
	return []issueListAction{
		{name: specListAll, call: listWithParams(ListAll), path: pathGlobalIssues},
		{name: specListGroup, call: listWithParams(ListGroup), scope: map[string]any{"group_id": "99"}, path: "/api/v4/groups/99/issues"},
		{name: specList, call: listWithParams(List), scope: map[string]any{"project_id": testProjectID}, path: pathIssues},
	}
}

// with returns the params of a call of the action filtered by filters.
func (a issueListAction) with(filters map[string]any) map[string]any {
	params := maps.Clone(filters)
	maps.Copy(params, a.scope)
	return params
}

// TestIssueLists_PlanningFilters_ReachTheQueryAsGitLabReadsThem holds each
// planning filter to the key and the spelling GitLab reads, on all three
// routes, and to being the only thing the query carries: a word is sent in
// GitLab's own capitalization whatever the caller's, a weight of 0 is a
// weight, and each not_ filter goes under not[...].
func TestIssueLists_PlanningFilters_ReachTheQueryAsGitLabReadsThem(t *testing.T) {
	cases := []struct {
		name    string
		filters map[string]any
		want    map[string]string
	}{
		{name: "none", filters: map[string]any{}, want: map[string]string{}},
		{name: "weight", filters: map[string]any{"weight": 3}, want: map[string]string{"weight": "3"}},
		{name: "weight zero", filters: map[string]any{"weight": 0}, want: map[string]string{"weight": "0"}},
		{name: "weight none", filters: map[string]any{"weight": "none"}, want: map[string]string{"weight": "None"}},
		{name: "epic", filters: map[string]any{"epic_id": "12"}, want: map[string]string{"epic_id": "12"}},
		{name: "epic any", filters: map[string]any{"epic_id": "ANY"}, want: map[string]string{"epic_id": "Any"}},
		{name: "health status", filters: map[string]any{"health_status": "at_risk"}, want: map[string]string{"health_status": "at_risk"}},
		{name: "iteration", filters: map[string]any{"iteration_id": 7}, want: map[string]string{"iteration_id": "7"}},
		{name: "iteration as text", filters: map[string]any{"iteration_id": "7"}, want: map[string]string{"iteration_id": "7"}},
		{name: "iteration none", filters: map[string]any{"iteration_id": "none"}, want: map[string]string{"iteration_id": "None"}},
		{
			name:    "iteration any beside another filter",
			filters: map[string]any{"iteration_id": "ANY", "weight": 2},
			want:    map[string]string{"iteration_id": "Any", "weight": "2"},
		},
		{name: "iteration title", filters: map[string]any{"iteration_title": "Sprint 1"}, want: map[string]string{"iteration_title": "Sprint 1"}},
		{name: "milestone state", filters: map[string]any{"milestone_id": "Upcoming"}, want: map[string]string{"milestone_id": "Upcoming"}},
		{name: "closed by", filters: map[string]any{"closed_by_id": 8}, want: map[string]string{"closed_by_id": "8"}},
		{
			name:    "every negated filter with an ID",
			filters: map[string]any{"not_iids": []int{4, 5}, "not_weight": 0, "not_iteration_id": 9, "not_milestone_id": "Started"},
			want:    map[string]string{"not[iids][]": "4,5", "not[weight]": "0", "not[iteration_id]": "9", "not[milestone_id]": "Started"},
		},
		{
			name:    "negated iteration title",
			filters: map[string]any{"not_iteration_title": "Sprint 2"},
			want:    map[string]string{"not[iteration_title]": "Sprint 2"},
		},
	}
	for _, action := range issueListActions() {
		for _, c := range cases {
			t.Run(action.name+"/"+c.name, func(t *testing.T) {
				client, query := listQueryFixture(t, action.path)
				if err := action.call(t.Context(), client, action.with(c.filters)); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				assertQuery(t, query, c.want)
			})
		}
	}
}

// TestList_PageTokenBesideAnIterationWord_IsTheWholeQuery holds the next link
// GitLab wrote to being the whole query of the call that carries it back: a
// word for the iteration goes on the request as an option of its own, so it
// must run before the one that applies the link, or it would filter a page of
// the listing the link continues. The project's list is the one of the three
// GitLab pages by keyset.
func TestList_PageTokenBesideAnIterationWord_IsTheWholeQuery(t *testing.T) {
	client, query := listQueryFixture(t, pathIssues)
	_, err := List(t.Context(), client, ListInput{
		ProjectID:   testProjectID,
		IterationID: "None",
		Pagination:  "keyset",
		PageToken:   "https://gitlab.example.com" + pathIssues + "?cursor=abc&iteration_id=Any",
	})
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	assertQuery(t, query, map[string]string{"cursor": "abc", "iteration_id": "Any"})
}

// TestIssueLists_NonArchived_IsSentOnlyWhenGiven holds non_archived to the two
// lists GitLab declares it on. GitLab leaves out the issues of archived
// projects when the key is missing, so false has to reach it.
func TestIssueLists_NonArchived_IsSentOnlyWhenGiven(t *testing.T) {
	cases := []struct {
		name    string
		filters map[string]any
		want    map[string]string
	}{
		{name: "left out", filters: map[string]any{}, want: map[string]string{}},
		{name: "false", filters: map[string]any{"non_archived": false}, want: map[string]string{"non_archived": "false"}},
		{name: "true", filters: map[string]any{"non_archived": true}, want: map[string]string{"non_archived": "true"}},
	}
	for _, action := range issueListActions() {
		if action.name == specList {
			continue
		}
		for _, c := range cases {
			t.Run(action.name+"/"+c.name, func(t *testing.T) {
				client, query := listQueryFixture(t, action.path)
				if err := action.call(t.Context(), client, action.with(c.filters)); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				assertQuery(t, query, c.want)
			})
		}
	}
}

// TestIssueLists_CurrentIteration_NeedsAGroupOrAProject holds Current, asked
// for or excluded, to the two lists that have cadences to read it against:
// GitLab finds the current iteration from the group or the project.
func TestIssueLists_CurrentIteration_NeedsAGroupOrAProject(t *testing.T) {
	filters := []struct{ field, param string }{
		{"iteration_id", "iteration_id"},
		{"not_iteration_id", "not[iteration_id]"},
	}
	for _, action := range issueListActions() {
		for _, filter := range filters {
			t.Run(action.name+"/"+filter.field, func(t *testing.T) {
				client, recorder := testutil.RecordQueries(t, "[]")
				err := action.call(t.Context(), client, action.with(map[string]any{filter.field: "current"}))
				if action.scope == nil {
					assertCurrentRefused(t, err, filter.field, recorder.Requests())
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got, _ := recorder.Param(filter.param); got != "Current" {
					t.Errorf("%s = %q, want Current", filter.param, got)
				}
			})
		}
	}
}

// assertCurrentRefused requires Current in field refused in words that name
// the field and a list that takes it, with none of requests sent.
func assertCurrentRefused(t *testing.T, err error, field string, requests int) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), actionIssueListGroup) || !strings.Contains(err.Error(), ": "+field+" Current") {
		t.Errorf("error = %v, want %s refused with the lists that take Current", err, field)
	}
	if requests != 0 {
		t.Errorf("a refused call sent %d requests", requests)
	}
}

// TestIssueLists_IterationRefused_OffersCurrentOnlyWhereItIsTaken holds what a
// value that is no iteration is told it could have been, for the filter and
// for the one that excludes: the lists of a group and of a project offer
// Current, and the global one, which refuses it, does not.
func TestIssueLists_IterationRefused_OffersCurrentOnlyWhereItIsTaken(t *testing.T) {
	cases := []struct {
		field, value   string
		scoped, global string
	}{
		{"iteration_id", "0", `must be 1 or higher, None, Any or Current, got "0"`, `must be 1 or higher, None or Any, got "0"`},
		{"iteration_id", "next", `must be 1 or higher, None, Any or Current, got "next"`, `must be 1 or higher, None or Any, got "next"`},
		{"not_iteration_id", "0", `must be 1 or higher or Current, got "0"`, `must be 1 or higher, got "0"`},
		{"not_iteration_id", "None", `must be 1 or higher or Current, got "None"`, `must be 1 or higher, got "None"`},
	}
	for _, action := range issueListActions() {
		for _, c := range cases {
			t.Run(action.name+"/"+c.field+" "+c.value, func(t *testing.T) {
				client, recorder := testutil.RecordQueries(t, "[]")
				err := action.call(t.Context(), client, action.with(map[string]any{c.field: c.value}))
				want := c.scoped
				if action.scope == nil {
					want = c.global
				}
				if err == nil || !strings.HasSuffix(err.Error(), ": "+c.field+" "+want) {
					t.Errorf("error = %v, want it to end in %q", err, c.field+" "+want)
				}
				if n := recorder.Requests(); n != 0 {
					t.Errorf("a refused call sent %d requests", n)
				}
			})
		}
	}
}

// TestIssueLists_PlanningFilters_RefusedBeforeAnyRequest holds the calls GitLab
// answers with 400, and the values it takes and does not apply, to being
// refused by the handler in words that name the filter, with nothing sent.
// client-go's constructors panic on a word GitLab does not list, so a value
// that reached them would end the call another way.
func TestIssueLists_PlanningFilters_RefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name    string
		filters map[string]any
		want    []string
	}{
		{name: "milestone by title and by state", filters: map[string]any{"milestone": "v1", "milestone_id": "Any"}, want: []string{"milestone and milestone_id"}},
		{name: "not milestone twice", filters: map[string]any{"not_milestone": "v1", "not_milestone_id": "Any"}, want: []string{"not_milestone and not_milestone_id"}},
		{name: "iteration by ID and by title", filters: map[string]any{"iteration_id": 3, "iteration_title": "S"}, want: []string{"iteration_id and iteration_title"}},
		{name: "not iteration twice", filters: map[string]any{"not_iteration_id": 3, "not_iteration_title": "S"}, want: []string{"not_iteration_id and not_iteration_title"}},
		{name: "weight below zero", filters: map[string]any{"weight": -1}, want: []string{"weight must be 0 or higher, None or Any", `"-1"`}},
		{name: "weight in words", filters: map[string]any{"weight": "heavy"}, want: []string{"weight must be 0 or higher, None or Any", `"heavy"`}},
		{name: "epic zero", filters: map[string]any{"epic_id": 0}, want: []string{"epic_id must be 1 or higher, None or Any", `"0"`}},
		{name: "iteration zero", filters: map[string]any{"iteration_id": 0}, want: []string{"iteration_id must be 1 or higher, None", `"0"`}},
		{name: "any iteration by ID and by title", filters: map[string]any{"iteration_id": "Any", "iteration_title": "S"}, want: []string{"iteration_id and iteration_title"}},
		{name: "not weight below zero", filters: map[string]any{"not_weight": -2}, want: []string{"not_weight must be 0 or higher", "-2"}},
	}
	for _, action := range issueListActions() {
		for _, c := range cases {
			t.Run(action.name+"/"+c.name, func(t *testing.T) {
				client, recorder := testutil.RecordQueries(t, "[]")
				err := action.call(t.Context(), client, action.with(c.filters))
				if err == nil {
					t.Fatal("error = nil, want the call refused")
				}
				for _, words := range c.want {
					if !strings.Contains(err.Error(), words) {
						t.Errorf("error = %q, want it to say %q", err, words)
					}
				}
				if n := recorder.Requests(); n != 0 {
					t.Errorf("a refused call sent %d requests", n)
				}
			})
		}
	}
}
