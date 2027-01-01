// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// issue_filters_test.go covers the filters of the issue lists a license pays
// for: weight, epic, iteration and health status. Each is asked for a pair of
// issues it splits, since a filter GitLab dropped answers with both.

package ee

import (
	"slices"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// plannedIssueWeight is the weight of the fixture's planned issue.
const plannedIssueWeight = int64(3)

// planningFixture is a project of a group with two issues: one with a weight,
// a health status, an epic and an iteration, and one with none of them.
type planningFixture struct {
	project        fixture.Project
	iteration      fixture.Iteration
	planned, loose fixture.Issue
}

// buildPlanningFixture creates the group with its iteration and epic, the
// project and both issues, and plans the first one.
func buildPlanningFixture(e *harness.Env) planningFixture {
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("planfilters"))
	project := fixture.NewProject(e, fixture.WithNamePrefix("planfilters"), fixture.InGroup(group))
	f := planningFixture{
		project:   project,
		iteration: fixture.NewIteration(e, group),
		planned:   fixture.NewIssue(e, project, "planned"),
		loose:     fixture.NewIssue(e, project, "loose"),
	}
	if _, _, err := e.Client().GL().WorkItems.UpdateWorkItem(project.Path, f.planned.IID, &gl.UpdateWorkItemOptions{
		Weight: new(plannedIssueWeight), HealthStatus: new("atRisk"),
	}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("giving issue #%d a weight and a health status: %v", f.planned.IID, err)
	}
	fixture.AssignIssueIteration(e, project, f.planned, f.iteration)
	fixture.AssignIssueToEpic(e, fixture.NewEpic(e, group, e.Name("planfilters")), project, f.planned)
	return f
}

// TestIssueList_PlanningFilters_SplitThePlannedIssueFromTheLooseOne lists the
// fixture's issues on every surface by each licensed filter.
func TestIssueList_PlanningFilters_SplitThePlannedIssueFromTheLooseOne(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))

	harness.SurfacesWith(e, buildPlanningFixture, func(e *harness.Env, surface harness.Surface, f planningFixture) {
		s := e.On(surface)
		planned, loose := []int64{f.planned.ID}, []int64{f.loose.ID}
		_, iterationID, err := toolutil.ParseGID(f.iteration.GID)
		if err != nil {
			e.T.Fatalf("reading the ID of iteration %s: %v", f.iteration.GID, err)
		}
		for _, c := range []struct {
			name   string
			params map[string]any
			want   []int64
		}{
			{name: "weight", params: map[string]any{"weight": plannedIssueWeight}, want: planned},
			{name: "no weight", params: map[string]any{"weight": "None"}, want: loose},
			{name: "another weight", params: map[string]any{"not_weight": plannedIssueWeight}, want: loose},
			{name: "any epic", params: map[string]any{"epic_id": "Any"}, want: planned},
			{name: "no epic", params: map[string]any{"epic_id": "None"}, want: loose},
			{name: "iteration", params: map[string]any{"iteration_id": iterationID}, want: planned},
			{name: "any iteration", params: map[string]any{"iteration_id": "Any"}, want: planned},
			{name: "no iteration", params: map[string]any{"iteration_id": "None"}, want: loose},
			{name: "current iteration", params: map[string]any{"iteration_id": "Current"}, want: planned},
			{name: "another current iteration", params: map[string]any{"not_iteration_id": "Current"}, want: loose},
			{name: "iteration title", params: map[string]any{"iteration_title": f.iteration.Title}, want: planned},
			{name: "another iteration title", params: map[string]any{"not_iteration_title": f.iteration.Title}, want: loose},
			{name: "health status", params: map[string]any{"health_status": "at_risk"}, want: planned},
			{name: "no health status", params: map[string]any{"health_status": "none"}, want: loose},
		} {
			e.Run(c.name, func(e *harness.Env) {
				listed := harness.Do[issues.ListOutput](s.In(e), actionIssueList,
					withParams(map[string]any{"project_id": f.project.IDParam()}, c.params))
				got := make([]int64, 0, len(listed.Issues))
				for _, issue := range listed.Issues {
					got = append(got, issue.ID)
				}
				if !slices.Equal(got, c.want) {
					e.T.Errorf("%v listed issues %v, want %v", c.params, got, c.want)
				}
			})
		}
	})
}
