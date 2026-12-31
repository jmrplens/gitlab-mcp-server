// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// issue_filters_test.go covers the filters the three issue lists share beside
// their labels and people: the state of an issue's milestone, who closed it,
// the issues left out by their internal ID and the archived projects. Each is
// asked for a pair of issues it splits, since a filter GitLab dropped answers
// with both.

package common

import (
	"slices"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// issueFilterFixture is a group with one project that holds two issues, one in
// a milestone and closed by the caller, the other open and in none.
type issueFilterFixture struct {
	group   fixture.Group
	project fixture.Project
	// planned is the issue in the milestone, and loose the other one. Both
	// carry search in their title.
	planned, loose fixture.Issue
	search         string
}

// buildIssueFilterFixture creates the group, the project, the milestone and
// both issues, and closes the one in the milestone.
func buildIssueFilterFixture(e *harness.Env) issueFilterFixture {
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("issuefilters"))
	project := fixture.NewProject(e, fixture.WithNamePrefix("issuefilters"), fixture.InGroup(group))
	search := e.Name("filtered")
	f := issueFilterFixture{
		group: group, project: project, search: search,
		planned: fixture.NewIssue(e, project, search+" planned"),
		loose:   fixture.NewIssue(e, project, search+" loose"),
	}
	milestone := fixture.NewMilestone(e, project, "issuefilters")
	if _, _, err := e.Client().GL().Issues.UpdateIssue(project.ID, f.planned.IID, &gl.UpdateIssueOptions{
		MilestoneID: new(milestone.ID), StateEvent: new("close"),
	}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("closing issue #%d in milestone %d: %v", f.planned.IID, milestone.ID, err)
	}
	return f
}

// issueFilterCase is a filter with the issues it leaves.
type issueFilterCase struct {
	name   string
	params map[string]any
	want   []int64
}

// assertIssueFilters asks list for each case and holds the issues it answers
// with to the ones the case wants.
func assertIssueFilters(e *harness.Env, s *harness.Session, cases []issueFilterCase, list func(*harness.Session, map[string]any) []issues.Output) {
	e.T.Helper()
	for _, c := range cases {
		e.Run(c.name, func(e *harness.Env) {
			got := issueIDsOf(list(s.In(e), c.params))
			slices.Sort(got)
			want := slices.Sorted(slices.Values(c.want))
			if !slices.Equal(got, want) {
				e.T.Errorf("%v listed issues %v, want %v", c.params, got, want)
			}
		})
	}
}

// planningCases are the cases every issue list answers alike for the fixture.
func (f issueFilterFixture) planningCases(userID int64) []issueFilterCase {
	both, planned, loose := []int64{f.planned.ID, f.loose.ID}, []int64{f.planned.ID}, []int64{f.loose.ID}
	return []issueFilterCase{
		{name: "no filter", params: nil, want: both},
		{name: "any milestone", params: map[string]any{"milestone_id": "Any"}, want: planned},
		{name: "no milestone", params: map[string]any{"milestone_id": "None"}, want: loose},
		{name: "not any milestone", params: map[string]any{"not_milestone_id": "Any"}, want: loose},
		{name: "closed by the caller", params: map[string]any{"closed_by_id": userID}, want: planned},
		{name: "not the planned issue", params: map[string]any{"not_iids": []int64{f.planned.IID}}, want: loose},
	}
}

// TestIssueLists_PlanningFilters_SplitTheFixtureIssues asks the project and
// the global list for each filter on every surface, and the group list on the
// two that serve it.
func TestIssueLists_PlanningFilters_SplitTheFixtureIssues(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildIssueFilterFixture, func(e *harness.Env, surface harness.Surface, f issueFilterFixture) {
		s := e.On(surface)
		cases := f.planningCases(e.Runtime().UserID)
		all := map[string]any{"state": "all"}

		e.Run("project", func(e *harness.Env) {
			assertIssueFilters(e, s.In(e), cases, func(s *harness.Session, params map[string]any) []issues.Output {
				return harness.Do[issues.ListOutput](s, actionIssueList,
					withParams(withParams(all, map[string]any{"project_id": f.project.IDParam()}), params)).Issues
			})
		})
		e.Run("global", func(e *harness.Env) {
			assertIssueFilters(e, s.In(e), cases, func(s *harness.Session, params map[string]any) []issues.Output {
				return harness.Do[issues.ListAllOutput](s, actionIssueListAll,
					withParams(withParams(all, map[string]any{"scope": "created_by_me", "search": f.search}), params)).Issues
			})
		})
		if surface == harness.SurfaceIndividual {
			return
		}
		e.Run("group", func(e *harness.Env) {
			assertIssueFilters(e, s.In(e), cases, func(s *harness.Session, params map[string]any) []issues.Output {
				return harness.Do[issues.ListGroupOutput](s, actionIssueListGroup,
					withParams(withParams(all, map[string]any{"group_id": f.group.IDParam()}), params)).Issues
			})
		})
	})
}

// TestIssueListAll_NonArchived_ChoosesTheArchivedProjects lists the issues of
// an archived project on every surface: the global list leaves them out unless
// non_archived is false.
func TestIssueListAll_NonArchived_ChoosesTheArchivedProjects(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) issueFilterFixture {
		f := buildIssueFilterFixture(e)
		if _, _, err := e.Client().GL().Projects.ArchiveProject(f.project.ID, gl.WithContext(e.Ctx)); err != nil {
			e.T.Fatalf("archiving project %d: %v", f.project.ID, err)
		}
		return f
	}, func(e *harness.Env, surface harness.Surface, f issueFilterFixture) {
		both := []int64{f.planned.ID, f.loose.ID}
		assertIssueFilters(e, e.On(surface), []issueFilterCase{
			{name: "left out by default", params: nil, want: nil},
			{name: "left out when asked", params: map[string]any{"non_archived": true}, want: nil},
			{name: "included", params: map[string]any{"non_archived": false}, want: both},
		}, func(s *harness.Session, params map[string]any) []issues.Output {
			return harness.Do[issues.ListAllOutput](s, actionIssueListAll,
				withParams(map[string]any{"state": "all", "scope": "created_by_me", "search": f.search}, params)).Issues
		})
	})
}
