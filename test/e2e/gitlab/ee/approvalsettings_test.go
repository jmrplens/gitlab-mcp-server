// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// approvalsettings_test.go covers a project's approval settings API, the one
// the merge request approvals settings page reads, which a Premium license
// serves: a rule created through it, read back among the project's rules,
// updated and deleted.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The approval settings actions.
const (
	actionApprovalSettingGet        harness.ActionID = "project.approval_setting_get"
	actionApprovalSettingRuleCreate harness.ActionID = "project.approval_setting_rule_create"
	actionApprovalSettingRuleUpdate harness.ActionID = "project.approval_setting_rule_update"
	actionApprovalSettingRuleDelete harness.ActionID = "project.approval_setting_rule_delete"
)

// TestApprovalSettings_RuleLifecycle creates an approval rule through the
// approval settings API on a project of each surface's own, finds it among
// the settings, raises the approvals it requires and deletes it.
func TestApprovalSettings_RuleLifecycle(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("approvalsettings"))
		params := map[string]any{"project_id": project.IDParam()}
		name := e.Name("rule")

		created := harness.Do[projects.ApprovalSettingRuleOutput](s, actionApprovalSettingRuleCreate,
			withParams(params, map[string]any{"name": name, "approvals_required": 1}))
		if created.ID == 0 || created.Name != name || created.ApprovalsRequired != 1 {
			e.T.Fatalf("approval_setting_rule_create answered %+v, want rule %q requiring one approval", created, name)
		}
		rule := withParams(params, map[string]any{"approval_rule_id": created.ID})

		settings := harness.Do[projects.ApprovalSettingsOutput](s, actionApprovalSettingGet, params)
		if !approvalRuleListed(settings.Rules, created.ID) {
			e.T.Errorf("approval_setting_get lists the rules %+v, want rule %d among them", settings.Rules, created.ID)
		}

		updated := harness.Do[projects.ApprovalSettingRuleOutput](s, actionApprovalSettingRuleUpdate, withParams(rule, map[string]any{"approvals_required": 2}))
		if updated.ID != created.ID || updated.ApprovalsRequired != 2 {
			e.T.Errorf("approval_setting_rule_update answered %+v, want rule %d requiring two approvals", updated, created.ID)
		}

		deleted := harness.Do[toolutil.VoidOutput](s, actionApprovalSettingRuleDelete, rule)
		if deleted.Status != "success" {
			e.T.Errorf("approval_setting_rule_delete answered %+v, want success", deleted)
		}
		if remaining := harness.Do[projects.ApprovalSettingsOutput](s, actionApprovalSettingGet, params); approvalRuleListed(remaining.Rules, created.ID) {
			e.T.Errorf("approval_setting_get still lists rule %d after its delete", created.ID)
		}
	})
}

// approvalRuleListed reports whether a rule is among the settings' rules.
func approvalRuleListed(rules []projects.ApprovalSettingRuleOutput, id int64) bool {
	for _, rule := range rules {
		if rule.ID == id {
			return true
		}
	}
	return false
}
