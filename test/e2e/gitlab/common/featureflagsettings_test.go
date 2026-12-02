// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// featureflagsettings_test.go covers a project's feature flag settings on
// every surface: the minimum role read, changed, and read back changed.

package common

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/featureflags"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// featureFlagMinimumRoles are the values GitLab answers minimum_role with.
var featureFlagMinimumRoles = []string{"no_one_allowed", "developer", "maintainer", "owner"}

// TestFeatureFlagSettings_UpdateMinimumRole_ReadBack reads the feature flag
// settings of a project of each surface's own, sets the minimum role to one
// it does not hold, and reads the settings back holding it. GitLab mounts the
// settings route from 19.4 on, so an older instance skips the scenario rather
// than failing it at the first read.
func TestFeatureFlagSettings_UpdateMinimumRole_ReadBack(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.GitLabAtLeast(19, 4)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("flag-settings"))
		scope := map[string]any{"project_id": project.IDParam()}

		before := harness.Do[featureflags.SettingsOutput](s, actionFeatureFlagSettingsGet, scope)
		if !slices.Contains(featureFlagMinimumRoles, before.MinimumRole) {
			e.T.Fatalf("feature_flag_settings_get answered %+v, want a minimum role among %v", before, featureFlagMinimumRoles)
		}

		want := "maintainer"
		if before.MinimumRole == want {
			want = "developer"
		}
		updated := harness.Do[featureflags.SettingsOutput](s, actionFeatureFlagSettingsUpdate, withParams(scope, map[string]any{
			"minimum_role": want,
		}))
		if updated.MinimumRole != want {
			e.T.Errorf("feature_flag_settings_update answered %+v, want the minimum role %q", updated, want)
		}

		after := harness.Do[featureflags.SettingsOutput](s, actionFeatureFlagSettingsGet, scope)
		if after.MinimumRole != want {
			e.T.Errorf("feature_flag_settings_get after the update answered %+v, want the minimum role %q", after, want)
		}
	})
}
