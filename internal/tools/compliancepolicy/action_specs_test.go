// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliancepolicy

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestActionSpecs_TriggerType_PublishesWhatItsScopeTakes holds the policy
// store's trigger_type to the triggers GitLab has: every one of them for an
// organization policy and for both listings, which only filter, and the four
// that carry a group for a group policy, since GitLab refuses the others
// there.
func TestActionSpecs_TriggerType_PublishesWhatItsScopeTakes(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	group := []string{
		"project.before_settings_update", "project.after_create", "project.after_transfer", "ai_agent.before_tool_call",
	}
	every := []string{
		"project.before_settings_update", "project.after_create", "project.after_transfer", "ai_agent.before_tool_call",
		"deployment_requested", "environment_advanced", "deployment_promoted",
	}
	rules := []string{"custom", "setting_validation", "ai_tool_call_control"}
	actions := []string{"block", "require_approval", "set_setting", "log_audit_trail", "ask_user"}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"store_organization_list.trigger_type":   every,
		"store_organization_create.trigger_type": every,
		"store_organization_update.trigger_type": every,
		"store_group_list.trigger_type":          every,
		"store_group_create.trigger_type":        group,
		"store_group_update.trigger_type":        group,

		"store_organization_create.rules.type":   rules,
		"store_organization_update.rules.type":   rules,
		"store_group_create.rules.type":          rules,
		"store_group_update.rules.type":          rules,
		"store_organization_create.actions.type": actions,
		"store_organization_update.actions.type": actions,
		"store_group_create.actions.type":        actions,
		"store_group_update.actions.type":        actions,
	})
}
