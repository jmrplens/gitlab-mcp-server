// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// runners_test.go covers what a session can say about the instance runner
// the Docker stack registers: list it at every scope, read it and its
// managers, and show what happens when a project tries to claim it, which
// an instance runner refuses, and to release it, which a runner never held
// answers as a not-found. It also lists the projects a runner is assigned
// to: none for the instance runner, and the one project a project runner
// was created for.

package common

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/runners"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// missingGroupID is a group nothing on an instance has, spelled as the
// group_id parameter takes it.
const missingGroupID = "0"

// TestRunners_DockerRunner_ListedReadAndNotClaimable finds the Docker
// runner in the instance listing on every surface, reads it and its
// managers, lists a project's and a group's runners, and shows a project
// can neither claim nor release an instance runner.
//
// Replaces: TestEE_MetaRunnerManagement
func TestRunners_DockerRunner_ListedReadAndNotClaimable(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.NeedRunner))
	runnerID := fixture.DockerRunnerID(e)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("runners"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("runners"))

		all := harness.Do[runners.ListOutput](s, actionRunnerListAll, nil)
		found := false
		for _, runner := range all.Runners {
			if runner.ID == runnerID {
				found = true
			}
		}
		if !found {
			e.T.Errorf("the instance listing of %d runner(s) does not hold the Docker runner %d", len(all.Runners), runnerID)
		}

		ofNoVersion := harness.Do[runners.ListOutput](s, actionRunnerListAll, map[string]any{"version_prefix": "0.0."})
		if len(ofNoVersion.Runners) != 0 {
			e.T.Errorf("the instance has %d runner(s) of version 0.0, want none", len(ofNoVersion.Runners))
		}

		ofProject := harness.Do[runners.ListOutput](s, actionRunnerListProject, map[string]any{"project_id": project.IDParam()})
		e.T.Logf("project %s sees %d runner(s)", project.Path, len(ofProject.Runners))
		ofGroup := harness.Do[runners.ListOutput](s, actionRunnerListGroup, map[string]any{"group_id": group.IDParam()})
		e.T.Logf("group %s sees %d runner(s)", group.Path, len(ofGroup.Runners))
		refused := harness.Refused(s, actionRunnerListGroup, map[string]any{"group_id": missingGroupID}, harness.FailureNotFound)
		e.T.Logf("the runners of a missing group are refused: %s", firstLine(refused))

		got := harness.Do[runners.DetailsOutput](s, actionRunnerGet, map[string]any{"runner_id": runnerID})
		if got.ID != runnerID {
			e.T.Errorf("get answered runner %d, want %d", got.ID, runnerID)
		}
		managers := harness.Do[runners.ManagerListOutput](s, actionRunnerListManagers, map[string]any{"runner_id": runnerID})
		e.T.Logf("runner %d has %d manager(s)", runnerID, len(managers.Managers))

		claim := map[string]any{"project_id": project.IDParam(), "runner_id": runnerID}
		refused = harness.ExpectToolError(s, actionRunnerEnableProject, claim, "runner")
		e.T.Logf("claiming the instance runner for a project is refused: %s", firstLine(refused))
		refused = harness.Refused(s, actionRunnerDisableProject, claim, harness.FailureNotFound)
		e.T.Logf("releasing a runner the project never held is refused: %s", firstLine(refused))

		ofInstanceRunner := harness.Do[runners.ProjectListOutput](s, actionRunnerProjects, map[string]any{"runner_id": runnerID})
		if len(ofInstanceRunner.Projects) != 0 {
			e.T.Errorf("the instance runner %d is assigned to %d project(s), want none: an instance runner serves every project without an assignment", runnerID, len(ofInstanceRunner.Projects))
		}
	})
}

// runnerOfProject is a project and the paused project runner created for it.
type runnerOfProject struct {
	project fixture.Project
	runner  fixture.Runner
}

// TestRunners_ProjectRunner_ListsTheProjectItIsAssignedTo creates a project
// runner for a fresh project on every surface and lists the projects the
// runner is assigned to, which is that project alone, as the full project
// row; a runner GitLab does not know is refused as not found.
func TestRunners_ProjectRunner_ListsTheProjectItIsAssignedTo(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) runnerOfProject {
		project := fixture.NewProject(e, fixture.WithNamePrefix("runner-projects"))
		return runnerOfProject{project: project, runner: fixture.NewProjectRunner(e, project)}
	}, func(e *harness.Env, surface harness.Surface, f runnerOfProject) {
		s := e.On(surface)

		got := harness.Do[runners.ProjectListOutput](s, actionRunnerProjects, map[string]any{"runner_id": f.runner.ID})
		if len(got.Projects) != 1 {
			e.T.Fatalf("runner %d is assigned to %d project(s), want the one it was created for, %s", f.runner.ID, len(got.Projects), f.project.Path)
		}
		if p := got.Projects[0]; p.ID != f.project.ID || p.PathWithNamespace != f.project.Path || p.WebURL == "" {
			e.T.Errorf("runner %d lists project %+v, want %d (%s) with its web URL", f.runner.ID, p, f.project.ID, f.project.Path)
		}

		refused := harness.Refused(s, actionRunnerProjects, map[string]any{"runner_id": missingRunnerID}, harness.FailureNotFound)
		e.T.Logf("the projects of a missing runner are refused: %s", firstLine(refused))
	})
}

// missingRunnerID is a runner ID no instance of the suite reaches: GitLab
// numbers runners from 1, and the Docker stack registers a handful.
const missingRunnerID = 2147483000
