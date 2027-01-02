// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// planning_filters_test.go holds the filters of the three statistics actions
// that client-go has no field for to what they put in the query, and the calls
// they refuse to sending nothing.
package issuestatistics

import (
	"context"
	"maps"
	"net/url"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// statisticsAction is one of the three statistics actions as a meta or dynamic
// route calls it, with the params that name its scope and its path.
type statisticsAction struct {
	name  string
	call  func(context.Context, *gitlabclient.Client, map[string]any) error
	scope map[string]any
	path  string
}

// statisticsActions returns the three statistics actions.
func statisticsActions() []statisticsAction {
	return []statisticsAction{
		{name: "statistics_get", call: statisticsWithParams(Get), path: pathGlobalStats},
		{name: "statistics_get_group", call: statisticsWithParams(GetGroup), scope: map[string]any{"group_id": "99"}, path: pathGroupStats},
		{name: "statistics_get_project", call: statisticsWithParams(GetProject), scope: map[string]any{"project_id": "42"}, path: pathProjectStats},
	}
}

// with returns the params of a call of the action filtered by filters.
func (a statisticsAction) with(filters map[string]any) map[string]any {
	params := maps.Clone(filters)
	maps.Copy(params, a.scope)
	return params
}

// TestStatistics_PlanningFilters_ReachTheQueryAsGitLabReadsThem holds each
// filter client-go does not model to the key and the spelling GitLab reads, on
// all three routes, and to being the only thing the query carries: a literal
// is sent in GitLab's own capitalization whatever the caller's, a weight of 0
// is a weight, and each not_ filter goes under not[...].
func TestStatistics_PlanningFilters_ReachTheQueryAsGitLabReadsThem(t *testing.T) {
	cases := []struct {
		name    string
		filters map[string]any
		want    url.Values
	}{
		{name: "weight", filters: map[string]any{"weight": 3}, want: url.Values{"weight": {"3"}}},
		{name: "weight zero", filters: map[string]any{"weight": 0}, want: url.Values{"weight": {"0"}}},
		{name: "weight none", filters: map[string]any{"weight": "none"}, want: url.Values{"weight": {"None"}}},
		{name: "epic", filters: map[string]any{"epic_id": "12"}, want: url.Values{"epic_id": {"12"}}},
		{name: "epic any", filters: map[string]any{"epic_id": "Any"}, want: url.Values{"epic_id": {"Any"}}},
		{name: "health status", filters: map[string]any{"health_status": "at_risk"}, want: url.Values{"health_status": {"at_risk"}}},
		{name: "iteration", filters: map[string]any{"iteration_id": 8}, want: url.Values{"iteration_id": {"8"}}},
		{name: "iteration none", filters: map[string]any{"iteration_id": "NONE"}, want: url.Values{"iteration_id": {"None"}}},
		{name: "iteration title", filters: map[string]any{"iteration_title": "Sprint 1"}, want: url.Values{"iteration_title": {"Sprint 1"}}},
		{name: "milestone wildcard", filters: map[string]any{"milestone_id": "Upcoming"}, want: url.Values{"milestone_id": {"Upcoming"}}},
		{
			name: "every negated filter with an ID",
			filters: map[string]any{
				"not_labels": []string{"bug", "wontfix"}, "not_milestone": "v1", "not_iids": []int{4, 5},
				"not_author_id": 6, "not_assignee_id": 7, "not_weight": 0, "not_iteration_id": 9,
			},
			want: url.Values{
				"not[labels][]": {"bug", "wontfix"}, "not[milestone]": {"v1"}, "not[iids][]": {"4", "5"},
				"not[author_id]": {"6"}, "not[assignee_id]": {"7"}, "not[weight]": {"0"}, "not[iteration_id]": {"9"},
			},
		},
		{
			name: "every negated filter with a name",
			filters: map[string]any{
				"not_milestone_id": "Started", "not_author_username": "ada",
				"not_assignee_username": []string{"bob"}, "not_iteration_title": "Sprint 2",
			},
			want: url.Values{
				"not[milestone_id]": {"Started"}, "not[author_username]": {"ada"},
				"not[assignee_username][]": {"bob"}, "not[iteration_title]": {"Sprint 2"},
			},
		},
	}
	for _, action := range statisticsActions() {
		for _, c := range cases {
			t.Run(action.name+"/"+c.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, statsRequest(t, action.path, c.want, commonStatsJSON))
				if err := action.call(t.Context(), client, action.with(c.filters)); err != nil {
					t.Fatalf(fmtUnexpErr, err)
				}
			})
		}
	}
}

// TestStatistics_AssigneeUsername_ReachesTheQueryAsAList holds
// assignee_username to the spelling Rack reads as a list. client-go writes the
// bare key once per name and Rack keeps the last of a repeated bare key, so a
// count for two assignees was the count of the second one alone.
func TestStatistics_AssigneeUsername_ReachesTheQueryAsAList(t *testing.T) {
	cases := []struct {
		name    string
		filters map[string]any
		want    url.Values
	}{
		{name: "left out", filters: map[string]any{}, want: url.Values{}},
		{name: "empty", filters: map[string]any{"assignee_username": []string{}}, want: url.Values{}},
		{name: "one", filters: map[string]any{"assignee_username": []string{"alice"}}, want: url.Values{"assignee_username[]": {"alice"}}},
		{name: "two", filters: map[string]any{"assignee_username": []string{"alice", "bob"}}, want: url.Values{"assignee_username[]": {"alice", "bob"}}},
	}
	for _, action := range statisticsActions() {
		for _, c := range cases {
			t.Run(action.name+"/"+c.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, statsRequest(t, action.path, c.want, commonStatsJSON))
				if err := action.call(t.Context(), client, action.with(c.filters)); err != nil {
					t.Fatalf(fmtUnexpErr, err)
				}
			})
		}
	}
}

// TestStatistics_CurrentIteration_NeedsAGroupOrAProject holds Current to the
// two routes that have cadences to read it against: GitLab finds the current
// iteration from the group or the project, and on the global route counts
// nothing without saying why.
func TestStatistics_CurrentIteration_NeedsAGroupOrAProject(t *testing.T) {
	fields := []struct{ field, key string }{
		{field: "iteration_id", key: "iteration_id"},
		{field: "not_iteration_id", key: "not[iteration_id]"},
	}
	for _, action := range statisticsActions() {
		for _, tc := range fields {
			t.Run(action.name+"/"+tc.field, func(t *testing.T) {
				client, recorder := testutil.RecordQueries(t, commonStatsJSON)
				err := action.call(t.Context(), client, action.with(map[string]any{tc.field: "current"}))
				if action.scope == nil {
					assertCurrentRefused(t, err, tc.field, recorder.Requests())
					return
				}
				if err != nil {
					t.Fatalf(fmtUnexpErr, err)
				}
				if got, _ := recorder.Param(tc.key); got != "Current" {
					t.Errorf("%s = %q, want Current", tc.key, got)
				}
			})
		}
	}
}

// assertCurrentRefused holds the refusal of Current on the global route to
// naming the filter and an action that takes it, with nothing sent.
func assertCurrentRefused(t *testing.T, err error, field string, requests int) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "issue.statistics_get_group") || !strings.Contains(err.Error(), field) {
		t.Errorf("error = %v, want %s refused with the actions that take Current", err, field)
	}
	if requests != 0 {
		t.Errorf("a refused call sent %d requests", requests)
	}
}

// TestStatistics_IterationRefused_OffersCurrentOnlyWhereItIsTaken holds what a
// value that is no iteration is told it could have been, for the filter and
// for the one that excludes: the statistics of a group and of a project offer
// Current, and the global ones, which refuse it, do not.
func TestStatistics_IterationRefused_OffersCurrentOnlyWhereItIsTaken(t *testing.T) {
	const instead = "; to count the issues in an iteration or in none, pass iteration_id Any or None"
	cases := []struct {
		field, value   string
		scoped, global string
	}{
		{"iteration_id", "Sprint 1", `must be 1 or higher, None, Any or Current, got "Sprint 1"`, `must be 1 or higher, None or Any, got "Sprint 1"`},
		{"not_iteration_id", "None", `must be 1 or higher or Current, got "None"` + instead, `must be 1 or higher, got "None"` + instead},
	}
	for _, action := range statisticsActions() {
		for _, c := range cases {
			t.Run(action.name+"/"+c.field, func(t *testing.T) {
				client, recorder := testutil.RecordQueries(t, commonStatsJSON)
				err := action.call(t.Context(), client, action.with(map[string]any{c.field: c.value}))
				want := c.scoped
				if action.scope == nil {
					want = c.global
				}
				if err == nil || err.Error() != c.field+" "+want {
					t.Errorf("error = %v, want %q", err, c.field+" "+want)
				}
				if n := recorder.Requests(); n != 0 {
					t.Errorf("a refused call sent %d requests", n)
				}
			})
		}
	}
}

// TestStatistics_PlanningFilters_RefusedBeforeAnyRequest holds the calls GitLab
// answers with 400, and the values it takes and does not apply, to being
// refused by the handler in words that name the filter, with nothing sent.
func TestStatistics_PlanningFilters_RefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name    string
		filters map[string]any
		want    []string
	}{
		{name: "milestone by title and by wildcard", filters: map[string]any{"milestone": "v1", "milestone_id": "Any"}, want: []string{"milestone and milestone_id"}},
		{name: "iteration by ID and by title", filters: map[string]any{"iteration_id": 3, "iteration_title": "S"}, want: []string{"iteration_id and iteration_title"}},
		{name: "not milestone twice", filters: map[string]any{"not_milestone": "v1", "not_milestone_id": "Any"}, want: []string{"not_milestone and not_milestone_id"}},
		{name: "not author twice", filters: map[string]any{"not_author_id": 3, "not_author_username": "ada"}, want: []string{"not_author_id and not_author_username"}},
		{name: "not assignee twice", filters: map[string]any{"not_assignee_id": 3, "not_assignee_username": []string{"ada"}}, want: []string{"not_assignee_id and not_assignee_username"}},
		{name: "not iteration twice", filters: map[string]any{"not_iteration_id": 3, "not_iteration_title": "S"}, want: []string{"not_iteration_id and not_iteration_title"}},
		{name: "weight below zero", filters: map[string]any{"weight": -1}, want: []string{"weight must be 0 or higher, None or Any", `"-1"`}},
		{name: "weight in words", filters: map[string]any{"weight": "heavy"}, want: []string{"weight must be 0 or higher, None or Any", `"heavy"`}},
		{name: "epic zero", filters: map[string]any{"epic_id": 0}, want: []string{"epic_id must be 1 or higher, None or Any", `"0"`}},
		{name: "not weight below zero", filters: map[string]any{"not_weight": -2}, want: []string{"not_weight must be 0 or higher"}},
	}
	for _, action := range statisticsActions() {
		for _, c := range cases {
			t.Run(action.name+"/"+c.name, func(t *testing.T) {
				client, recorder := testutil.RecordQueries(t, commonStatsJSON)
				err := action.call(t.Context(), client, action.with(c.filters))
				if err == nil {
					t.Fatal(errExpectedErr)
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

// TestStatistics_In_NamesTheFieldsSearched holds in to all three routes:
// client-go models it on the global one only.
func TestStatistics_In_NamesTheFieldsSearched(t *testing.T) {
	for _, action := range statisticsActions() {
		t.Run(action.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, statsRequest(t, action.path, url.Values{"search": {"leak"}, "in": {"title"}}, commonStatsJSON))
			if err := action.call(t.Context(), client, action.with(map[string]any{"search": "leak", "in": "title"})); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestStatistics_In_WithoutSearch_IsRefusedForAGroupOrAProject holds in to
// having a search to narrow: GitLab takes it alone and counts every issue. The
// global action, whose in client-go models, has always sent it.
func TestStatistics_In_WithoutSearch_IsRefusedForAGroupOrAProject(t *testing.T) {
	for _, action := range statisticsActions() {
		t.Run(action.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, commonStatsJSON)
			err := action.call(t.Context(), client, action.with(map[string]any{"in": "title"}))
			if action.scope == nil {
				if in, _ := recorder.Param("in"); err != nil || in != "title" {
					t.Errorf("the global call sent in = %q and answered %v, want title sent", in, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "pass search with it") {
				t.Errorf("error = %v, want it to say to pass search with it", err)
			}
			if n := recorder.Requests(); n != 0 {
				t.Errorf("a refused call sent %d requests", n)
			}
		})
	}
}
