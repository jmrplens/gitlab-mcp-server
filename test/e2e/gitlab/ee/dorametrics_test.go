// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// dorametrics_test.go covers the two DORA metric reads, a project's and a
// group's, and the one refusal the project read makes on its own: an
// environment tier filter the endpoint does not take; and the deployment
// frequency of one named environment, with the window GitLab refuses.

package ee

import (
	"maps"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dorametrics"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// doraFixture is a group and a project to ask metrics of.
type doraFixture struct {
	group   fixture.Group
	project fixture.Project
}

// buildDORAFixture creates both. Neither has deployed anything, so every
// metric is empty, and what the test asserts is that each scope answers.
func buildDORAFixture(e *harness.Env) doraFixture {
	return doraFixture{
		group:   fixture.NewGroup(e, fixture.WithGroupNamePrefix("dora")),
		project: fixture.NewProject(e, fixture.WithNamePrefix("dora")),
	}
}

// TestDORAMetrics_ProjectAndGroup_AnswerOverTheLastMonth reads the
// deployment frequency of a project and the lead time of a group over the
// last month on every surface, and shows that an environment_tiers filter is
// refused with the hint to omit it.
//
// Replaces: TestMeta_DORAMetrics
func TestDORAMetrics_ProjectAndGroup_AnswerOverTheLastMonth(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))
	end := time.Now().UTC()
	start := end.AddDate(0, -1, 0)
	window := map[string]any{"start_date": start.Format(time.DateOnly), "end_date": end.Format(time.DateOnly)}

	harness.SurfacesWith(e, buildDORAFixture, func(e *harness.Env, surface harness.Surface, f doraFixture) {
		s := e.On(surface)

		project := harness.Do[dorametrics.Output](s, actionDORAMetricsProject, withParams(window, map[string]any{
			"project_id": f.project.IDParam(), "metric": "deployment_frequency", "interval": "daily",
		}))
		e.T.Logf("project %s deployment frequency: %d metric rows", f.project.Path, len(project.Metrics))

		refused := harness.ExpectToolError(s, actionDORAMetricsProject, withParams(window, map[string]any{
			"project_id": f.project.IDParam(), "metric": "deployment_frequency", "interval": "daily",
			"environment_tiers": []string{"production"},
		}), "environment_tiers")
		assertMentions(e, "the environment_tiers refusal", refused, "omit environment_tiers", "deployment environment tiers")

		group := harness.Do[dorametrics.Output](s, actionDORAMetricsGroup, withParams(window, map[string]any{
			"group_id": f.group.IDParam(), "metric": "lead_time_for_changes", "interval": "all",
		}))
		e.T.Logf("group %s lead time: %d metric rows", f.group.Path, len(group.Metrics))
	})
}

// frequencyFixture is a project with one environment that a deployment
// succeeded in.
type frequencyFixture struct {
	project     fixture.Project
	environment fixture.Environment
}

// buildFrequencyFixture deploys a commit into a fresh environment and marks
// the deployment successful, which stamps the finish time the deployment
// frequency counts by. The update goes straight to GitLab: what this scenario
// is about is the count, and the deployment actions have a scenario of their
// own.
func buildFrequencyFixture(e *harness.Env) frequencyFixture {
	project := fixture.NewProject(e, fixture.WithNamePrefix("dorafreq"))
	environment := fixture.NewEnvironment(e, project, "production")
	commit := fixture.CommitFile(e, project, project.DefaultBranch, "deployed.txt", "deployed content\n", "feat: the commit to deploy")
	deployment := fixture.NewDeployment(e, project, environment, commit.SHA)
	if _, _, err := e.Client().GL().Deployments.UpdateProjectDeployment(project.ID, deployment.ID, &gl.UpdateProjectDeploymentOptions{
		Status: new(gl.DeploymentStatusSuccess),
	}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("marking deployment %d of project %d successful: %v", deployment.ID, project.ID, err)
	}
	return frequencyFixture{project: project, environment: environment}
}

// TestDORAMetrics_DeploymentFrequency_CountsTheSuccessfulDeployment reads the
// deployment frequency of an environment one deployment succeeded in, over the
// last week, as one bucket and as daily buckets, on every surface, and shows
// that a window longer than three months is refused with the hint that names
// the limit.
func TestDORAMetrics_DeploymentFrequency_CountsTheSuccessfulDeployment(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -7).Format(time.DateOnly)

	harness.SurfacesWith(e, buildFrequencyFixture, func(e *harness.Env, surface harness.Surface, f frequencyFixture) {
		s := e.On(surface)
		params := map[string]any{"project_id": f.project.IDParam(), "environment": f.environment.Name, "from": from}

		whole := harness.Do[dorametrics.DeploymentFrequencyListOutput](s, actionDORADeploymentFrequency, withParams(params, map[string]any{
			"interval": "all",
		}))
		if len(whole.Frequencies) != 1 || whole.Frequencies[0].Value != 1 || whole.Frequencies[0].From == "" || whole.Frequencies[0].To == "" {
			e.T.Errorf("interval=all answered %+v, want one dated bucket counting the one deployment", whole.Frequencies)
		}

		daily := harness.Do[dorametrics.DeploymentFrequencyListOutput](s, actionDORADeploymentFrequency, withParams(params, map[string]any{
			"interval": "daily",
		}))
		var total int64
		for _, bucket := range daily.Frequencies {
			total += bucket.Value
		}
		if total != 1 {
			e.T.Errorf("interval=daily answered %+v, want buckets counting one deployment in all", daily.Frequencies)
		}

		refused := harness.ExpectToolError(s, actionDORADeploymentFrequency, withParams(params, map[string]any{
			"from": now.AddDate(0, -6, 0).Format(time.DateOnly), "to": now.Format(time.RFC3339),
		}), "three months")
		assertMentions(e, "the window refusal", refused, "91 days")
	})
}

// withParams returns one parameter map holding both, for a call that shares
// a window or a scope with its siblings and adds its own.
func withParams(shared, own map[string]any) map[string]any {
	merged := make(map[string]any, len(shared)+len(own))
	maps.Copy(merged, shared)
	maps.Copy(merged, own)
	return merged
}
