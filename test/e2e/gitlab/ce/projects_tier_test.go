// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projects_tier_test.go covers the settings of a project GitLab takes without
// a license and does nothing with: below their tier the server refuses each
// by its name, and a project read there carries none of the flags GitLab
// sends only with the license.

package ce

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The project actions the scenario drives.
const (
	actionProjectGet    harness.ActionID = "project.get"
	actionProjectUpdate harness.ActionID = "project.update"
)

// TestProjectUpdate_PaidSettingsOnTheFreeTier_AreRefusedWithTheirTier gives
// project.update on every surface a setting of each paid tier, holds the
// refusal to naming both and to sending nothing, and holds the read of the
// project to leaving out the flags the instance does not send.
func TestProjectUpdate_PaidSettingsOnTheFreeTier_AreRefusedWithTheirTier(t *testing.T) {
	e := harness.New(t)
	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("projects-tier"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		refusal := harness.ExpectToolError(s, actionProjectUpdate, map[string]any{
			"project_id": project.IDParam(), "merge_trains_enabled": true, "requirements_access_level": "private",
		}, "nothing was sent")
		for _, want := range []string{`"merge_trains_enabled"`, `"requirements_access_level"`, wayOutOfTheTier(e)} {
			e.T.Run(want, func(t *testing.T) {
				if !strings.Contains(refusal, want) {
					t.Errorf("the refusal does not say %q: %s", want, refusal)
				}
			})
		}

		read := harness.Do[map[string]json.RawMessage](s, actionProjectGet, map[string]any{"project_id": project.IDParam()})
		for _, flag := range []string{"mirror", "merge_trains_enabled", "merge_pipelines_enabled", "allow_pipeline_trigger_approve_deployment"} {
			e.T.Run(flag, func(t *testing.T) {
				if value, sent := read[flag]; sent {
					t.Errorf("project.get answered %s=%s on an instance that does not send it", flag, value)
				}
			})
		}
	})
}
