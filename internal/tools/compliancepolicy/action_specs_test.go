// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliancepolicy

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// inputSchemas returns the input schema of every action by its name.
func inputSchemas(t *testing.T) map[string]map[string]any {
	t.Helper()
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	return schemas
}

// TestActionSpecs_PolicyStoreEnums_PublishWhatASupportedReleaseTakes holds
// the policy store's triggers, rule kinds and action kinds to what any
// supported GitLab takes: the deployment and environment triggers on a group
// policy, which GitLab 19.5 alone takes, and the calendar and environment
// rules, which releases before 19.7 take, are published with the rest.
func TestActionSpecs_PolicyStoreEnums_PublishWhatASupportedReleaseTakes(t *testing.T) {
	triggers := []string{
		"project.before_settings_update", "project.after_create", "project.after_transfer", "ai_agent.before_tool_call",
		"deployment_requested", "environment_advanced", "deployment_promoted",
	}
	rules := []string{"custom", "setting_validation", "ai_tool_call_control", "calendar", "environment"}
	actions := []string{"block", "require_approval", "set_setting", "log_audit_trail", "ask_user"}
	testutil.AssertInputEnums(t, inputSchemas(t), map[string][]string{
		"store_organization_list.trigger_type":   triggers,
		"store_organization_create.trigger_type": triggers,
		"store_organization_update.trigger_type": triggers,
		"store_group_list.trigger_type":          triggers,
		"store_group_create.trigger_type":        triggers,
		"store_group_update.trigger_type":        triggers,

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

// TestActionSpecs_PolicyWrites_SayWhichReleasesTakeAnOlderValue holds the
// description of each write's trigger and rule kind to naming the releases
// that take a value the newest GitLab refuses, since the enum offers it
// beside the others.
func TestActionSpecs_PolicyWrites_SayWhichReleasesTakeAnOlderValue(t *testing.T) {
	const (
		trigger = "A group policy takes the deployment and environment triggers, which carry no group, on GitLab 19.5 alone"
		rule    = "calendar and environment are taken before GitLab 19.7 alone"
	)
	schemas := inputSchemas(t)
	for _, name := range []string{"store_group_create", "store_group_update", "store_organization_create", "store_organization_update"} {
		t.Run(name, func(t *testing.T) {
			properties, _ := schemas[name]["properties"].(map[string]any)
			triggerType, _ := properties["trigger_type"].(map[string]any)
			if description, _ := triggerType["description"].(string); !strings.Contains(description, trigger) {
				t.Errorf("trigger_type is described as %q, want it to say %q", description, trigger)
			}
			rules, _ := properties["rules"].(map[string]any)
			items, _ := rules["items"].(map[string]any)
			entry, _ := items["properties"].(map[string]any)
			kind, _ := entry["type"].(map[string]any)
			if description, _ := kind["description"].(string); !strings.Contains(description, rule) {
				t.Errorf("rules.type is described as %q, want it to say %q", description, rule)
			}
		})
	}
}
