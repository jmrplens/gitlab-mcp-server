// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mergerequests_test.go covers the merge request that adds a CI/CD
// configuration to a project, which GitLab opens from a route of its Enterprise
// Edition code, with or without a license.

package eebuild

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestMRCreateCIConfig_ProjectWithoutCI_OpensTheMergeRequest asks GitLab, on
// every surface, to open the merge request that adds its Getting-Started
// CI/CD configuration to a fresh project, whose default branch holds only a
// README, and holds the answer to a merge request from an add-ci-config
// branch into that branch. A project whose default branch already holds a
// configuration is refused with the hint that names the reason.
func TestMRCreateCIConfig_ProjectWithoutCI_OpensTheMergeRequest(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		bare := fixture.NewProject(e, fixture.WithNamePrefix("ciconfig"))

		opened := harness.Do[mergerequests.Output](s, actionMRCreateCIConfig, map[string]any{"project_id": bare.IDParam()})
		if opened.IID == 0 || opened.TargetBranch != bare.DefaultBranch || !strings.HasPrefix(opened.SourceBranch, "add-ci-config-") || opened.State != "opened" {
			e.T.Errorf("create_ci_config answered %+v, want an open merge request from add-ci-config-* into %s", opened, bare.DefaultBranch)
		}

		configured := fixture.NewProject(e, fixture.WithNamePrefix("ciconfigured"))
		fixture.CIFile(e, configured)
		refused := harness.ExpectToolError(s, actionMRCreateCIConfig, map[string]any{"project_id": configured.IDParam()}, "already holds a CI configuration")
		e.T.Logf("a project that already has a CI configuration is refused: %s", firstLine(refused))
	})
}
