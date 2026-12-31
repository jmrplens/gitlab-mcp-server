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

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The project actions the scenario drives.
const (
	actionProjectGet    harness.ActionID = "project.get"
	actionProjectUpdate harness.ActionID = "project.update"
)

// registrationFeatures reports whether the instance has registration features,
// which give an unlicensed Enterprise Edition some paid features, repository
// mirroring, merged results pipelines and the scope of a board among them, for
// the usage data it sends, and whether that is known. Community Edition has
// none. An Enterprise Edition says so in its settings, to an administrator
// alone.
func registrationFeatures(e *harness.Env) (on, known bool) {
	if e.Runtime().Build == edition.BuildCommunity {
		return false, true
	}
	held, _, err := e.Client().GL().Settings.GetSettings(gl.WithContext(e.Ctx))
	if err != nil {
		return false, false
	}
	return held.UsagePingFeaturesEnabled, true
}

// TestProjectUpdate_PaidSettingsOnTheFreeTier_AreRefusedWithTheirTier gives
// project.update on every surface a setting of each paid tier, holds the
// refusal to naming both and to sending nothing, and holds the read of the
// project to leaving out the flags the instance does not send: the ones
// registration features bring only where there are none.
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
		flags := []string{"allow_pipeline_trigger_approve_deployment"}
		if on, known := registrationFeatures(e); known && !on {
			flags = append(flags, "mirror", "merge_trains_enabled", "merge_pipelines_enabled")
		}
		for _, flag := range flags {
			e.T.Run(flag, func(t *testing.T) {
				if value, sent := read[flag]; sent {
					t.Errorf("project.get answered %s=%s on an instance that does not send it", flag, value)
				}
			})
		}
	})
}
