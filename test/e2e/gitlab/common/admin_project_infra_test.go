// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_project_infra_test.go covers the admin actions of a project's
// infrastructure issue 1954 reached that any instance serves, once per
// surface: the Terraform state downloads and write, the state protection
// rules GitLab serves behind the protected_terraform_states flag, the secure
// file download, and the creation of error tracking settings GitLab serves
// behind the integrated_error_tracking flag. Both flags are off by default,
// so the scenarios that need one pin it for their length and put it back.

package common

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/errortracking"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securefiles"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/terraformstates"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The flags GitLab serves the protection rules (lib/api/terraform/
// state_protection_rules.rb) and the error tracking create (lib/api/
// error_tracking/project_settings.rb) behind, both off by default.
const (
	flagProtectedTerraformStates = "protected_terraform_states"
	flagIntegratedErrorTracking  = "integrated_error_tracking"
)

// TestAdminTerraformStateFiles_WriteAndDownload pushes a first state through
// the raw backend, writes its second version through the action, downloads
// the latest and the first by serial, and holds each to the serial it carries,
// on every surface.
func TestAdminTerraformStateFiles_WriteAndDownload(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("adm-tfdl"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		name := e.Name("tfdl")
		fixture.PushTerraformState(e, project, name, 1)

		written := harness.Do[terraformstates.WriteOutput](s, actionAdminTerraformStateWrite, map[string]any{
			"project_id": project.IDParam(), "name": name,
			"state": map[string]any{"version": 4, "terraform_version": "1.5.0", "serial": 2, "lineage": "e2e-written", "outputs": map[string]any{}, "resources": []any{}},
		})
		if !written.Success || written.Name != name {
			e.T.Fatalf("%s answered %+v, want success naming %s", actionAdminTerraformStateWrite, written, name)
		}

		latest := harness.Do[terraformstates.StateFileOutput](s, actionAdminTerraformStateDownload, map[string]any{"project_id": project.IDParam(), "name": name})
		if !strings.Contains(latest.Content, `"serial":2`) || !strings.Contains(latest.Content, "e2e-written") || latest.SizeBytes == 0 {
			e.T.Errorf("%s answered %q, want the document written as serial 2", actionAdminTerraformStateDownload, firstLine(latest.Content))
		}
		first := harness.Do[terraformstates.StateFileOutput](s, actionAdminTerraformStateVersionDl, map[string]any{"project_id": project.IDParam(), "name": name, "serial": 1})
		if !strings.Contains(first.Content, `"serial":1`) || first.Serial != 1 {
			e.T.Errorf("%s answered %+v, want the document the fixture pushed as serial 1", actionAdminTerraformStateVersionDl, first)
		}
	})
}

// TestAdminTerraformStateProtectionRules_Lifecycle pins
// protected_terraform_states on and, on every surface, creates a rule,
// finds it in the list, changes it and deletes it.
func TestAdminTerraformStateProtectionRules_Lifecycle(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	if !fixture.FeatureDefined(e, flagProtectedTerraformStates) {
		e.T.Logf("this GitLab does not define %s, so the protection rule API is not in this release", flagProtectedTerraformStates)
		return
	}
	fixture.PinFeature(e, flagProtectedTerraformStates, true)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("adm-tfrule"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		scope := map[string]any{"project_id": project.IDParam()}
		created := harness.Do[terraformstates.ProtectionRuleOutput](s, actionAdminTerraformRuleCreate, withParams(scope, map[string]any{
			"state_name": "production", "minimum_access_level_for_write": "maintainer",
		}))
		if created.ID == 0 || created.StateName != "production" || created.MinimumAccessLevelForWrite != "maintainer" || created.AllowedFrom != "anywhere" {
			e.T.Fatalf("%s answered %+v, want a maintainer rule on production from anywhere", actionAdminTerraformRuleCreate, created)
		}
		listed := harness.Do[terraformstates.ProtectionRuleListOutput](s, actionAdminTerraformRuleList, scope)
		if len(listed.Rules) != 1 || listed.Rules[0].ID != created.ID {
			e.T.Errorf("%s answered %+v, want the created rule %d", actionAdminTerraformRuleList, listed.Rules, created.ID)
		}
		named := withParams(scope, map[string]any{"rule_id": created.ID})
		updated := harness.Do[terraformstates.ProtectionRuleOutput](s, actionAdminTerraformRuleUpdate, withParams(named, map[string]any{"minimum_access_level_for_write": "owner"}))
		if updated.ID != created.ID || updated.MinimumAccessLevelForWrite != "owner" {
			e.T.Errorf("%s answered %+v, want rule %d raised to owner", actionAdminTerraformRuleUpdate, updated, created.ID)
		}
		deleted := harness.Do[terraformstates.ProtectionRuleDeleteOutput](s, actionAdminTerraformRuleDelete, named)
		if !deleted.Success {
			e.T.Errorf("%s answered %+v, want success", actionAdminTerraformRuleDelete, deleted)
		}
		if after := harness.Do[terraformstates.ProtectionRuleListOutput](s, actionAdminTerraformRuleList, scope); len(after.Rules) != 0 {
			e.T.Errorf("%s answered %d rule(s) after the delete, want none", actionAdminTerraformRuleList, len(after.Rules))
		}
	})
}

// TestAdminSecureFileDownload_ReturnsTheUploadedBytes uploads a secure file
// and downloads it on every surface, holding the bytes to the ones uploaded.
func TestAdminSecureFileDownload_ReturnsTheUploadedBytes(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("adm-securedl"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		content := base64.StdEncoding.EncodeToString([]byte("e2e secure file " + string(surface)))
		created := harness.Do[securefiles.SecureFileItem](s, actionAdminSecureFileCreate, map[string]any{
			"project_id": project.IDParam(), "name": e.Name("dl") + ".txt", "content_base64": content,
		})
		downloaded := harness.Do[securefiles.DownloadOutput](s, actionAdminSecureFileDownload, map[string]any{"project_id": project.IDParam(), "file_id": created.ID})
		if downloaded.ContentBase64 != content || downloaded.FileID != created.ID {
			e.T.Errorf("%s answered %+v, want the bytes uploaded as file %d", actionAdminSecureFileDownload, downloaded, created.ID)
		}
	})
}

// TestAdminErrorTrackingCreateSettings_MakesTheSettingsReadable pins
// integrated_error_tracking on and, on every surface, creates a fresh
// project's settings, which a fresh project lacks until then, and reads them
// back.
func TestAdminErrorTrackingCreateSettings_MakesTheSettingsReadable(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	if !fixture.FeatureDefined(e, flagIntegratedErrorTracking) {
		e.T.Logf("this GitLab does not define %s, so the create is not mounted in this release", flagIntegratedErrorTracking)
		return
	}
	fixture.PinFeature(e, flagIntegratedErrorTracking, true)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("adm-errcreate"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		created := harness.Do[errortracking.SettingsOutput](s, actionAdminErrorTrackingCreateConfig, map[string]any{
			"project_id": project.IDParam(), "active": true, "integrated": true,
		})
		if !created.Active || !created.Integrated {
			e.T.Fatalf("%s answered %+v, want active integrated settings", actionAdminErrorTrackingCreateConfig, created)
		}
		read := harness.Do[errortracking.SettingsOutput](s, actionAdminErrorTrackingGetSettings, map[string]any{"project_id": project.IDParam()})
		if !read.Active || !read.Integrated {
			e.T.Errorf("%s answered %+v after the create, want the created settings", actionAdminErrorTrackingGetSettings, read)
		}
	})
}
